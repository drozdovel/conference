package transcription

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/session"
	"github.com/botassist/conference/internal/storage"
	"github.com/google/uuid"
)

const (
	// Overall budget for one transcription job.
	jobTimeout = 30 * time.Minute
	// Worker lease: processing jobs whose updated_at is older than this are
	// considered abandoned and can be claimed by another API replica.
	processingLease     = 3 * time.Minute
	processingHeartbeat = time.Minute
	workerIdleInterval  = 5 * time.Second

	// Audio chunks may still be uploading when a meeting ends; collectTracks
	// waits until the chunk count stops growing, or this budget runs out.
	chunkSettleTimeout  = 2 * time.Minute
	chunkSettleInterval = 5 * time.Second

	// "composite" mode waits this long for the composite-video file to
	// land — either the legacy live composite egress or the offline ffmpeg
	// render. Long enough for a multi-hour meeting to finish rendering on
	// modest hardware before transcription abandons it.
	compositeReadyTimeout  = 30 * time.Minute
	compositeReadyInterval = 5 * time.Second
	// compositeGapMS: in composite mode, a pause longer than this between a
	// speaker's words starts a new transcript segment.
	compositeGapMS = 1500
)

// Service orchestrates post-meeting transcription. In "tracks" mode each
// participant's browser-recorded audio is transcribed separately and merged;
// in "composite" mode the single composite-video audio is sent to a diarizing
// provider (ElevenLabs Scribe) which returns one speaker-attributed transcript.
type Service struct {
	repo             *Repository
	recordings       *recording.Repository
	sessions         *session.Service
	s3               *storage.S3
	s3Prefix         string
	client           *Client
	scribe           *ScribeClient
	composite        bool
	keepAudio        bool
	compositePending CompositePendingFunc
	onComplete       OnCompleteFunc
	log              *slog.Logger
}

// OnCompleteFunc is invoked when a transcript reaches StatusComplete. It is
// used to enqueue downstream post-transcription work (currently AI
// summarization) without baking that dependency into the transcription
// package. Best-effort: a returned error is logged, never surfaced as a job
// failure — the transcript itself succeeded.
type OnCompleteFunc func(ctx context.Context, roomSessionID uuid.UUID) error

// CompositePendingFunc reports whether an offline composite render is still
// in flight for a meeting. The transcription "composite" mode uses it so it
// doesn't give up before the ffmpeg worker has produced its output — that
// output only lands in recording_files at success, so polling there alone
// would return immediately on an empty list.
type CompositePendingFunc func(ctx context.Context, roomSessionID uuid.UUID) (bool, error)

// NewService builds a transcription Service. It is inert (Enabled reports
// false) unless a storage backend and the provider for the active mode are
// configured. keepAudio retains the per-participant audio chunks after
// transcription instead of purging them.
func NewService(repo *Repository, recordings *recording.Repository, sessions *session.Service, s3 *storage.S3, s3Prefix string, client *Client, scribe *ScribeClient, composite, keepAudio bool, log *slog.Logger) *Service {
	return &Service{
		repo:       repo,
		recordings: recordings,
		sessions:   sessions,
		s3:         s3,
		s3Prefix:   s3Prefix,
		client:     client,
		scribe:     scribe,
		composite:  composite,
		keepAudio:  keepAudio,
		log:        log,
	}
}

// SetCompositePendingCheck wires the offline-composite "is render pending"
// probe into the composite-mode wait loop. Called once from main after both
// services are constructed; nil-safe — without it, the wait falls back to
// only looking at recording_files (the legacy live-composite signal).
func (s *Service) SetCompositePendingCheck(fn CompositePendingFunc) {
	s.compositePending = fn
}

// SetOnComplete registers a callback fired whenever a transcript reaches
// StatusComplete. Used by main to chain in the summary worker; nil-safe.
func (s *Service) SetOnComplete(fn OnCompleteFunc) { s.onComplete = fn }

// markComplete sets a transcript's status to complete and fires the
// post-transcription hook (currently the summary enqueue). The hook is
// best-effort: a failure is logged, never surfaced as a transcription failure.
func (s *Service) markComplete(ctx context.Context, transcript Transcript) error {
	if err := s.repo.SetStatus(ctx, transcript.ID, StatusComplete, ""); err != nil {
		return err
	}
	if s.onComplete != nil {
		if err := s.onComplete(context.Background(), transcript.RoomSessionID); err != nil {
			s.log.Warn("post-transcription hook failed",
				"err", err, "roomSession", transcript.RoomSessionID)
		}
	}
	return nil
}

// Enabled reports whether transcription can run: storage plus the provider for
// the active mode.
func (s *Service) Enabled() bool {
	if s.s3 == nil {
		return false
	}
	if s.composite {
		return s.scribe != nil
	}
	return s.client != nil
}

// ByRoomSession returns a meeting session's transcript, or ErrNotFound.
func (s *Service) ByRoomSession(ctx context.Context, roomSessionID uuid.UUID) (Transcript, error) {
	return s.repo.ByRoomSession(ctx, roomSessionID)
}

// TranscribeRoomSession enqueues transcription for a finished meeting. It is a
// no-op when transcription is not configured; configured jobs are claimed by
// RunWorker from any API replica through PostgreSQL row locking.
func (s *Service) TranscribeRoomSession(ctx context.Context, roomSessionID uuid.UUID) error {
	if !s.Enabled() {
		return nil
	}
	if _, err := s.repo.Enqueue(ctx, roomSessionID, s.client.Model()); err != nil {
		return err
	}
	return nil
}

// RunWorker claims and processes queued transcription jobs until ctx is
// cancelled. Multiple API replicas can run this loop safely: ClaimNext uses
// FOR UPDATE SKIP LOCKED and processing jobs are leased through updated_at.
func (s *Service) RunWorker(ctx context.Context) {
	if !s.Enabled() {
		return
	}
	for {
		worked, err := s.processNext(ctx)
		if err != nil {
			s.log.Error("transcription worker", "err", err)
		}
		if worked {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(workerIdleInterval):
		}
	}
}

func (s *Service) processNext(ctx context.Context) (bool, error) {
	staleBefore := time.Now().Add(-processingLease)
	transcript, err := s.repo.ClaimNext(ctx, staleBefore)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	jobCtx, cancel := context.WithTimeout(context.Background(), jobTimeout)
	defer cancel()
	stopHeartbeat := s.startHeartbeat(jobCtx, transcript.ID)
	err = s.run(jobCtx, transcript)
	stopHeartbeat()
	if err != nil {
		s.log.Error("transcription job failed", "err", err, "roomSession", transcript.RoomSessionID)
	}
	return true, nil
}

func (s *Service) startHeartbeat(ctx context.Context, transcriptID uuid.UUID) func() {
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(processingHeartbeat)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				if err := s.repo.TouchProcessing(context.Background(), transcriptID); err != nil {
					s.log.Warn("transcription heartbeat failed", "err", err, "transcript", transcriptID)
				}
			}
		}
	}()
	return func() { close(done) }
}

// run dispatches a claimed job to the pipeline for the active mode.
func (s *Service) run(ctx context.Context, transcript Transcript) error {
	if s.composite {
		return s.runComposite(ctx, transcript)
	}
	return s.runTracks(ctx, transcript)
}

// runTracks transcribes each participant's browser-recorded audio separately
// and merges the per-track transcripts onto one timeline.
func (s *Service) runTracks(ctx context.Context, transcript Transcript) error {
	parts, err := s.sessions.MeetingParticipants(ctx, transcript.RoomSessionID)
	if err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, truncate(err.Error(), 500))
		return fmt.Errorf("list participants: %w", err)
	}

	tracks, err := s.collectTracks(ctx, transcript.RoomSessionID, parts)
	if err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, truncate(err.Error(), 500))
		return err
	}
	if len(tracks) == 0 {
		s.log.Info("transcription skipped — no participant audio",
			"roomSession", transcript.RoomSessionID)
		if err := s.markComplete(ctx, transcript); err != nil {
			return fmt.Errorf("finalize empty transcript: %w", err)
		}
		return nil
	}

	segments, transcribed, err := s.transcribeTracks(ctx, tracks)
	if err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, truncate(err.Error(), 500))
		return err
	}

	if err := s.repo.ReplaceSegments(ctx, transcript.ID, segments); err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, "could not store transcript")
		return fmt.Errorf("store segments: %w", err)
	}
	if err := s.markComplete(ctx, transcript); err != nil {
		return fmt.Errorf("finalize transcript: %w", err)
	}
	s.log.Info("transcription complete", "roomSession", transcript.RoomSessionID,
		"tracks", len(tracks), "segments", len(segments))

	// The audio chunks exist only as transcription input; purge them once the
	// transcript is stored. keepAudio retains them for debugging the pipeline.
	if !s.keepAudio {
		s.purgeChunks(ctx, transcript.RoomSessionID, transcribed)
	} else {
		s.log.Info("per-participant audio retained (keepAudio)",
			"roomSession", transcript.RoomSessionID, "tracks", len(transcribed))
	}
	return nil
}

// runComposite transcribes the meeting's composite-video audio in a single
// request through the diarizing provider, which returns one speaker-attributed
// transcript.
func (s *Service) runComposite(ctx context.Context, transcript Transcript) error {
	key, err := s.waitForComposite(ctx, transcript.RoomSessionID)
	if err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, truncate(err.Error(), 500))
		return err
	}
	if key == "" {
		s.log.Info("transcription skipped — no composite video",
			"roomSession", transcript.RoomSessionID)
		if err := s.markComplete(ctx, transcript); err != nil {
			return fmt.Errorf("finalize empty transcript: %w", err)
		}
		return nil
	}

	video, err := s.s3.Download(ctx, key)
	if err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, "could not load recording")
		return fmt.Errorf("download composite: %w", err)
	}
	audio, err := extractAudio(ctx, video)
	if err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, "could not read recording audio")
		return fmt.Errorf("extract composite audio: %w", err)
	}
	result, err := s.scribe.Transcribe(ctx, "composite.mp3", audio)
	if err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, truncate(err.Error(), 500))
		return err
	}

	segments := scribeSegments(result)
	if err := s.repo.ReplaceSegments(ctx, transcript.ID, segments); err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, "could not store transcript")
		return fmt.Errorf("store segments: %w", err)
	}
	if err := s.markComplete(ctx, transcript); err != nil {
		return fmt.Errorf("finalize transcript: %w", err)
	}
	s.log.Info("transcription complete (composite)",
		"roomSession", transcript.RoomSessionID, "segments", len(segments))
	return nil
}

// waitForComposite waits for the meeting's composite-video file to land —
// from the live composite egress (recording_files row in starting/active) or
// the offline ffmpeg render (composite_jobs row in pending/processing). It
// returns the S3 key once the file is complete, or "" when no composite is
// going to arrive.
func (s *Service) waitForComposite(ctx context.Context, roomSessionID uuid.UUID) (string, error) {
	deadline := time.Now().Add(compositeReadyTimeout)
	for {
		sessions, err := s.recordings.SessionsByRoomSession(ctx, roomSessionID)
		if err != nil {
			return "", fmt.Errorf("list recording sessions: %w", err)
		}
		pending := false
		for _, rs := range sessions {
			files, err := s.recordings.FilesBySession(ctx, rs.ID)
			if err != nil {
				return "", fmt.Errorf("list recording files: %w", err)
			}
			for _, f := range files {
				if f.Kind != recording.KindCompositeVideo {
					continue
				}
				switch f.Status {
				case recording.FileComplete:
					if f.S3Key != "" {
						return f.S3Key, nil
					}
				case recording.FileStarting, recording.FileActive:
					pending = true
				}
			}
		}

		// The offline path doesn't insert the composite_video row until
		// after ffmpeg succeeds, so its in-flight state lives on the
		// composite_jobs queue, not in recording_files. Ask the queue.
		if !pending && s.compositePending != nil {
			offline, err := s.compositePending(ctx, roomSessionID)
			if err != nil {
				s.log.Warn("check composite job", "err", err, "roomSession", roomSessionID)
			}
			pending = offline
		}

		if !pending || time.Now().After(deadline) {
			return "", nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(compositeReadyInterval):
		}
	}
}

// scribeSegments turns a diarized word timeline into transcript segments. Words
// are grouped by speaker, and a speaker's run is broken at sentence boundaries
// (and long pauses) into readable lines. Speakers get sequential display names
// — diarization labels voices, it cannot recover who is who.
func scribeSegments(result ScribeResult) []Segment {
	speakerNames := map[string]string{}
	displayName := func(speaker string) string {
		if name, ok := speakerNames[speaker]; ok {
			return name
		}
		name := fmt.Sprintf("Спикер %d", len(speakerNames)+1)
		speakerNames[speaker] = name
		return name
	}

	var segments []Segment
	var run []ScribeWord
	flush := func() {
		if len(run) == 0 {
			return
		}
		texts := make([]string, len(run))
		for i, w := range run {
			texts[i] = w.Text
		}
		segments = append(segments, Segment{
			ParticipantIdentity: run[0].Speaker,
			ParticipantName:     displayName(run[0].Speaker),
			StartMS:             clampMS(run[0].Start),
			EndMS:               clampMS(run[len(run)-1].End),
			Text:                strings.Join(texts, " "),
		})
		run = nil
	}

	for _, w := range result.Words {
		if len(run) > 0 {
			prev := run[len(run)-1]
			gap := int64((w.Start - prev.End) * 1000)
			if w.Speaker != prev.Speaker || sentenceEnd(prev.Text) || gap > compositeGapMS {
				flush()
			}
		}
		run = append(run, w)
	}
	flush()
	return segments
}

// sentenceEnd reports whether a word ends a sentence — a split point for
// breaking a speaker's run into readable, sentence-sized segments.
func sentenceEnd(word string) bool {
	return strings.HasSuffix(word, ".") || strings.HasSuffix(word, "!") ||
		strings.HasSuffix(word, "?") || strings.HasSuffix(word, "…")
}

// track is one participant's audio for a meeting: the ordered S3 keys of their
// uploaded chunks plus the offset of their join from the meeting's start.
type track struct {
	identity  string
	name      string
	chunkKeys []string
	offsetMS  int64
}

// collectTracks gathers each participant's uploaded audio chunks. Chunks may
// still be arriving right after a meeting ends, so it waits until the total
// chunk count stops growing (or the settle budget runs out) before returning.
func (s *Service) collectTracks(ctx context.Context, roomSessionID uuid.UUID, parts []session.Participant) ([]track, error) {
	type withChunks struct {
		p    session.Participant
		keys []string
	}

	deadline := time.Now().Add(chunkSettleTimeout)
	prevTotal := -1
	for {
		var found []withChunks
		total := 0
		for _, p := range parts {
			dir := storage.AudioChunkDir(s.s3Prefix, roomSessionID.String(), p.Identity)
			keys, err := s.s3.List(ctx, dir)
			if err != nil {
				return nil, fmt.Errorf("list audio chunks: %w", err)
			}
			if len(keys) == 0 {
				continue
			}
			found = append(found, withChunks{p: p, keys: keys})
			total += len(keys)
		}

		if total == prevTotal || time.Now().After(deadline) {
			// Anchor every track to the earliest joiner, so each speaker's
			// audio is offset onto one shared meeting timeline.
			if len(found) == 0 {
				return nil, nil
			}
			origin := found[0].p.JoinedAt
			for _, f := range found {
				if f.p.JoinedAt.Before(origin) {
					origin = f.p.JoinedAt
				}
			}
			tracks := make([]track, 0, len(found))
			for _, f := range found {
				offset := f.p.JoinedAt.Sub(origin).Milliseconds()
				if offset < 0 {
					offset = 0
				}
				tracks = append(tracks, track{
					identity:  f.p.Identity,
					name:      trackName(f.p),
					chunkKeys: f.keys,
					offsetMS:  offset,
				})
			}
			return tracks, nil
		}
		prevTotal = total
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(chunkSettleInterval):
		}
	}
}

// trackName is the participant's display name, or their identity when the
// registry never recorded a name.
func trackName(p session.Participant) string {
	if p.Name != "" {
		return p.Name
	}
	return p.Identity
}

// transcribeTracks transcribes every track in parallel and returns the merged
// transcript: each track contributes Whisper's natural phrase segments, all
// interleaved across speakers on the shared timeline by start time.
func (s *Service) transcribeTracks(ctx context.Context, tracks []track) ([]Segment, []track, error) {
	var (
		mu       sync.Mutex
		segments []Segment
		ok       []track
		firstErr error
		wg       sync.WaitGroup
	)
	for _, t := range tracks {
		wg.Add(1)
		go func(t track) {
			defer wg.Done()
			segs, err := s.transcribeTrack(ctx, t)

			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				s.log.Error("transcribe participant audio", "err", err, "identity", t.identity)
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			segments = append(segments, segs...)
			ok = append(ok, t)
		}(t)
	}
	wg.Wait()

	// Surface an error only when no track could be transcribed; a partial
	// result (some participants succeeded) is still worth keeping.
	if len(ok) == 0 && firstErr != nil {
		return nil, nil, firstErr
	}
	sort.SliceStable(segments, func(i, j int) bool {
		if segments[i].StartMS != segments[j].StartMS {
			return segments[i].StartMS < segments[j].StartMS
		}
		return segments[i].EndMS < segments[j].EndMS
	})
	return segments, ok, nil
}

func (s *Service) transcribeTrack(ctx context.Context, t track) ([]Segment, error) {
	audio, err := s.downloadChunks(ctx, t.chunkKeys)
	if err != nil {
		return nil, err
	}

	// Strip silence so Whisper does not abandon a 30-second decoding window on
	// a silent lead-in, then transcribe whatever speech remains (see audio.go).
	filename := "audio.webm"
	var regions []speechRegion
	trimmed, trimRegions, err := stripSilence(ctx, audio)
	switch {
	case errors.Is(err, errNoSpeech):
		s.log.Info("transcription skipped — track has no speech", "identity", t.identity)
		return nil, nil
	case err != nil:
		s.log.Warn("silence strip failed; transcribing original audio",
			"err", err, "identity", t.identity)
	default:
		audio, regions, filename = trimmed, trimRegions, "audio.wav"
	}

	result, err := s.client.Transcribe(ctx, filename, audio)
	if err != nil {
		return nil, err
	}
	if result.Dropped > 0 {
		s.log.Info("dropped hallucinated transcription segments",
			"dropped", result.Dropped, "identity", t.identity)
	}
	return trackSegments(result, regions, t), nil
}

// downloadChunks fetches a track's chunks and concatenates them. The chunks of
// a browser MediaRecorder stream are continuation fragments — joined in order
// they form one valid media file.
func (s *Service) downloadChunks(ctx context.Context, keys []string) ([]byte, error) {
	var buf []byte
	for _, key := range keys {
		data, err := s.s3.Download(ctx, key)
		if err != nil {
			return nil, fmt.Errorf("download chunk %q: %w", key, err)
		}
		buf = append(buf, data...)
	}
	return buf, nil
}

// purgeChunks drops the audio chunks of tracks that were transcribed — they
// served only as transcription input. Best-effort: the transcript is already
// stored, so a failed cleanup is logged, not surfaced.
func (s *Service) purgeChunks(ctx context.Context, roomSessionID uuid.UUID, tracks []track) {
	for _, t := range tracks {
		dir := storage.AudioChunkDir(s.s3Prefix, roomSessionID.String(), t.identity)
		if err := s.s3.DeletePrefix(ctx, dir); err != nil {
			s.log.Warn("purge transcribed audio chunks", "err", err, "identity", t.identity)
		}
	}
}

// trackSegments places a provider result onto the meeting timeline: each
// phrase's timestamps are mapped from the silence-stripped clock back onto the
// original recording, then shifted by the track's offset so every speaker
// shares one clock. Whisper's own phrase segmentation is the unit — readable
// lines, not one blob per turn — and the segments interleave with other
// tracks' segments by start time once transcribeTracks sorts them.
func trackSegments(result Result, regions []speechRegion, t track) []Segment {
	out := make([]Segment, 0, len(result.Utterances))
	for _, u := range result.Utterances {
		text := strings.TrimSpace(u.Text)
		if text == "" {
			continue
		}
		start := remapTime(regions, u.Start)
		end := remapTime(regions, u.End)
		if end < start {
			end = start
		}
		out = append(out, Segment{
			ParticipantIdentity: t.identity,
			ParticipantName:     t.name,
			StartMS:             t.offsetMS + clampMS(start),
			EndMS:               t.offsetMS + clampMS(end),
			Text:                text,
		})
	}
	return out
}

func clampMS(seconds float64) int64 {
	if seconds <= 0 {
		return 0
	}
	return int64(seconds * 1000)
}
