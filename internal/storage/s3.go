// Package storage presigns S3 URLs for recording playback / download.
//
// Recordings are written to S3 directly by the LiveKit egress workers; the
// backend never streams media. It only mints short-lived presigned GET URLs so
// the private bucket is never exposed.
package storage

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/botassist/conference/internal/config"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// S3 presigns object URLs for a single bucket.
type S3 struct {
	client *minio.Client
	bucket string
}

// NewS3 builds an S3 presigner. Returns nil without error when S3 is not
// configured, so recording endpoints can degrade to HTTP 501.
func NewS3(cfg config.S3Config) (*S3, error) {
	if cfg.Bucket == "" || cfg.AccessKey == "" || cfg.SecretKey == "" {
		return nil, nil
	}

	host, secure, err := splitEndpoint(cfg.Endpoint)
	if err != nil {
		return nil, err
	}

	lookup := minio.BucketLookupDNS
	if cfg.ForcePathStyle {
		lookup = minio.BucketLookupPath
	}

	client, err := minio.New(host, &minio.Options{
		Creds:        credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure:       secure,
		Region:       cfg.Region,
		BucketLookup: lookup,
	})
	if err != nil {
		return nil, fmt.Errorf("init s3 client: %w", err)
	}
	return &S3{client: client, bucket: cfg.Bucket}, nil
}

// PresignDownload returns a presigned GET URL valid for ttl. The URL carries a
// Content-Disposition response-header override so following it downloads the
// object as filename instead of rendering it inline. A media element that uses
// the same URL as a source still plays it normally — Content-Disposition is
// honoured only for navigations, not for sub-resource loads.
func (s *S3) PresignDownload(ctx context.Context, key, filename string, ttl time.Duration) (string, error) {
	if key == "" {
		return "", fmt.Errorf("empty object key")
	}
	params := url.Values{}
	if filename != "" {
		params.Set("response-content-disposition",
			fmt.Sprintf("attachment; filename=%q", filename))
	}
	u, err := s.client.PresignedGetObject(ctx, s.bucket, key, ttl, params)
	if err != nil {
		return "", fmt.Errorf("presign get %q: %w", key, err)
	}
	return u.String(), nil
}

// Open returns a seekable object for authenticated streaming and range requests.
func (s *S3) Open(ctx context.Context, key string) (*minio.Object, time.Time, int64, error) {
	object, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, time.Time{}, 0, err
	}
	info, err := object.Stat()
	if err != nil {
		object.Close()
		return nil, time.Time{}, 0, err
	}
	return object, info.LastModified, info.Size, nil
}

// Download fetches an object's full contents into memory. Unlike playback —
// which the browser does straight from a presigned URL — post-meeting
// transcription needs the audio bytes on the backend itself.
func (s *S3) Download(ctx context.Context, key string) ([]byte, error) {
	if key == "" {
		return nil, fmt.Errorf("empty object key")
	}
	obj, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("get object %q: %w", key, err)
	}
	defer obj.Close()

	data, err := io.ReadAll(obj)
	if err != nil {
		return nil, fmt.Errorf("read object %q: %w", key, err)
	}
	return data, nil
}

// Delete removes an object from the bucket. Used to drop per-participant audio
// once it has been transcribed — only the composite video is kept long-term.
func (s *S3) Delete(ctx context.Context, key string) error {
	if key == "" {
		return fmt.Errorf("empty object key")
	}
	if err := s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("remove object %q: %w", key, err)
	}
	return nil
}

// Upload stores an object — currently the rendered composite MP4.
func (s *S3) Upload(ctx context.Context, key, contentType string, data []byte) error {
	if key == "" {
		return fmt.Errorf("empty object key")
	}
	_, err := s.client.PutObject(ctx, s.bucket, key, bytes.NewReader(data), int64(len(data)),
		minio.PutObjectOptions{ContentType: contentType})
	if err != nil {
		return fmt.Errorf("upload object %q: %w", key, err)
	}
	return nil
}

// List returns every object key under a prefix, sorted ascending — so chunk
// keys, which are zero-padded sequence numbers, come back in recording order.
func (s *S3) List(ctx context.Context, prefix string) ([]string, error) {
	var keys []string
	for obj := range s.client.ListObjects(ctx, s.bucket,
		minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if obj.Err != nil {
			return nil, fmt.Errorf("list %q: %w", prefix, obj.Err)
		}
		keys = append(keys, obj.Key)
	}
	sort.Strings(keys)
	return keys, nil
}

// DeletePrefix removes every object under a prefix. Used to drop a meeting's
// audio chunks once they have been transcribed.
func (s *S3) DeletePrefix(ctx context.Context, prefix string) error {
	keys, err := s.List(ctx, prefix)
	if err != nil {
		return err
	}
	for _, key := range keys {
		if err := s.Delete(ctx, key); err != nil {
			return err
		}
	}
	return nil
}

// splitEndpoint turns "https://s3.amazonaws.com" into ("s3.amazonaws.com", true).
func splitEndpoint(endpoint string) (host string, secure bool, err error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return "s3.amazonaws.com", true, nil
	}
	if !strings.Contains(endpoint, "://") {
		return endpoint, true, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", false, fmt.Errorf("parse s3 endpoint: %w", err)
	}
	return u.Host, u.Scheme != "http", nil
}
