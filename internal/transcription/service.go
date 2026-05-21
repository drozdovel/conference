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

	// segmentGapMS: a pause longer than this between two words of the same
	// speaker starts a new transcript segment.
	segmentGapMS = 1200
)

// Service orchestrates post-meeting transcription. Each participant's browser
// uploads its own microphone audio in chunks; this service concatenates a
// meeting's chunks per participant, transcribes them in parallel and merges
// every word onto a single speaker-attributed timeline.
type Service struct {
	repo      *Repository
	sessions  *session.Service
	s3        *storage.S3
	s3Prefix  string
	client    *Client
	keepAudio bool
	log       *slog.Logger
}

// NewService builds a transcription Service. It is inert (Enabled reports
// false) unless both a storage backend and a transcription provider are
// configured. keepAudio retains the per-participant audio chunks after
// transcription instead of purging them.
func NewService(repo *Repository, sessions *session.Service, s3 *storage.S3, s3Prefix string, client *Client, keepAudio bool, log *slog.Logger) *Service {
	return &Service{
		repo:      repo,
		sessions:  sessions,
		s3:        s3,
		s3Prefix:  s3Prefix,
		client:    client,
		keepAudio: keepAudio,
		log:       log,
	}
}

// Enabled reports whether transcription can run.
func (s *Service) Enabled() bool {
	return s.client != nil && s.s3 != nil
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

func (s *Service) run(ctx context.Context, transcript Transcript) error {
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
		if err := s.repo.SetStatus(ctx, transcript.ID, StatusComplete, ""); err != nil {
			return fmt.Errorf("finalize empty transcript: %w", err)
		}
		return nil
	}

	words, transcribed, err := s.transcribeTracks(ctx, tracks)
	if err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, truncate(err.Error(), 500))
		return err
	}

	segments := mergeWords(words)
	if err := s.repo.ReplaceSegments(ctx, transcript.ID, segments); err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, "could not store transcript")
		return fmt.Errorf("store segments: %w", err)
	}
	if err := s.repo.SetStatus(ctx, transcript.ID, StatusComplete, ""); err != nil {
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

func (s *Service) transcribeTracks(ctx context.Context, tracks []track) ([]timedWord, []track, error) {
	var (
		mu       sync.Mutex
		words    []timedWord
		ok       []track
		firstErr error
		wg       sync.WaitGroup
	)
	for _, t := range tracks {
		wg.Add(1)
		go func(t track) {
			defer wg.Done()
			tw, err := s.transcribeTrack(ctx, t)

			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				s.log.Error("transcribe participant audio", "err", err, "identity", t.identity)
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			words = append(words, tw...)
			ok = append(ok, t)
		}(t)
	}
	wg.Wait()

	// Surface an error only when no track could be transcribed; a partial
	// result (some participants succeeded) is still worth keeping.
	if len(ok) == 0 && firstErr != nil {
		return nil, nil, firstErr
	}
	return words, ok, nil
}

func (s *Service) transcribeTrack(ctx context.Context, t track) ([]timedWord, error) {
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
	return trackWords(result, regions, t), nil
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

// timedWord is one word placed on the shared meeting timeline.
type timedWord struct {
	identity string
	name     string
	startMS  int64
	endMS    int64
	text     string
}

// trackWords places a provider result onto the meeting timeline: each word's
// timestamps are mapped from the silence-stripped clock back onto the original
// recording, then shifted by the track's offset so every speaker shares one
// clock. Falls back to utterance-level spans when the provider returns no words.
func trackWords(result Result, regions []speechRegion, t track) []timedWord {
	place := func(start, end float64, text string) timedWord {
		s := remapTime(regions, start)
		e := remapTime(regions, end)
		if e < s {
			e = s
		}
		return timedWord{
			identity: t.identity,
			name:     t.name,
			startMS:  t.offsetMS + clampMS(s),
			endMS:    t.offsetMS + clampMS(e),
			text:     text,
		}
	}

	if len(result.Words) > 0 {
		out := make([]timedWord, 0, len(result.Words))
		for _, w := range result.Words {
			out = append(out, place(w.Start, w.End, w.Text))
		}
		return out
	}
	out := make([]timedWord, 0, len(result.Utterances))
	for _, u := range result.Utterances {
		out = append(out, place(u.Start, u.End, u.Text))
	}
	return out
}

// mergeWords builds the merged transcript. It groups each speaker's words into
// segments first — so a brief interjection from another track never splits a
// speaker's own phrase mid-sentence — then interleaves those segments on the
// shared timeline by start time. Within one speaker, a pause longer than
// segmentGapMS still starts a new segment.
func mergeWords(words []timedWord) []Segment {
	bySpeaker := make(map[string][]timedWord)
	var order []string
	for _, w := range words {
		if _, seen := bySpeaker[w.identity]; !seen {
			order = append(order, w.identity)
		}
		bySpeaker[w.identity] = append(bySpeaker[w.identity], w)
	}

	var segments []Segment
	for _, identity := range order {
		speakerWords := bySpeaker[identity]
		sort.SliceStable(speakerWords, func(i, j int) bool {
			if speakerWords[i].startMS != speakerWords[j].startMS {
				return speakerWords[i].startMS < speakerWords[j].startMS
			}
			return speakerWords[i].endMS < speakerWords[j].endMS
		})

		var group []timedWord
		for _, w := range speakerWords {
			if len(group) > 0 && w.startMS-group[len(group)-1].endMS > segmentGapMS {
				if seg, ok := segmentOf(group); ok {
					segments = append(segments, seg)
				}
				group = nil
			}
			group = append(group, w)
		}
		if seg, ok := segmentOf(group); ok {
			segments = append(segments, seg)
		}
	}

	sort.SliceStable(segments, func(i, j int) bool {
		if segments[i].StartMS != segments[j].StartMS {
			return segments[i].StartMS < segments[j].StartMS
		}
		return segments[i].EndMS < segments[j].EndMS
	})
	return segments
}

// segmentOf joins one speaker's run of words into a transcript segment. It
// returns ok=false when the run holds no usable text.
func segmentOf(group []timedWord) (Segment, bool) {
	if len(group) == 0 {
		return Segment{}, false
	}
	texts := make([]string, 0, len(group))
	end := group[0].endMS
	for _, w := range group {
		if t := strings.TrimSpace(w.text); t != "" {
			texts = append(texts, t)
		}
		if w.endMS > end {
			end = w.endMS
		}
	}
	if len(texts) == 0 {
		return Segment{}, false
	}
	return Segment{
		ParticipantIdentity: group[0].identity,
		ParticipantName:     group[0].name,
		StartMS:             group[0].startMS,
		EndMS:               end,
		Text:                strings.Join(texts, " "),
	}, true
}

func clampMS(seconds float64) int64 {
	if seconds <= 0 {
		return 0
	}
	return int64(seconds * 1000)
}
