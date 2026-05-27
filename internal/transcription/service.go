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

	// "tracks" mode waits this long for every participant_audio egress to
	// finalize after the meeting ends. Track egresses finalize on
	// room_finished, usually within seconds; the budget is generous so a slow
	// S3 finalize on a long meeting doesn't strand the job.
	participantAudioReadyTimeout  = 5 * time.Minute
	participantAudioReadyInterval = 5 * time.Second

	// "composite" mode waits this long for the composite-video file to
	// land — either the legacy live composite egress or the offline ffmpeg
	// render. Long enough for a multi-hour meeting to finish rendering on
	// modest hardware before transcription abandons it.
	compositeReadyTimeout  = 30 * time.Minute
	compositeReadyInterval = 5 * time.Second
	// compositeGapMS: in composite mode, a pause longer than this between a
	// speaker's words starts a new transcript segment.
	compositeGapMS = 1500
	// maxReliableUtteranceSpanSeconds: in tracks mode, Whisper sometimes
	// returns a segment whose start is anchored near an earlier decoding window
	// while its end lands on a later phrase after a long silence. Such a segment
	// sorts too early and appears to overlap unrelated speakers. If the mapped
	// segment spans longer than this and crosses a long speech-region gap, we
	// trust the ending speech region for the start timestamp.
	maxReliableUtteranceSpanSeconds = 12.0
	// longRegionGapSeconds is the minimum original silent gap between two
	// detected speech regions that makes a cross-region segment suspicious.
	longRegionGapSeconds = 5.0
)

// Service orchestrates post-meeting transcription. In "tracks" mode each
// participant's server-side egress audio (one OGG/Opus track per microphone)
// is transcribed separately and merged onto one timeline; in "composite" mode
// the single composite-video audio is sent to a diarizing provider (ElevenLabs
// Scribe) which returns one speaker-attributed transcript.
type Service struct {
	repo             *Repository
	recordings       *recording.Repository
	sessions         *session.Service
	s3               *storage.S3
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
// configured. keepAudio retains the per-participant audio files in S3 and in
// recording_files after transcription instead of purging them.
func NewService(repo *Repository, recordings *recording.Repository, sessions *session.Service, s3 *storage.S3, client *Client, scribe *ScribeClient, composite, keepAudio bool, log *slog.Logger) *Service {
	return &Service{
		repo:       repo,
		recordings: recordings,
		sessions:   sessions,
		s3:         s3,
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

// runTracks transcribes each participant's server-side egress audio (one
// OGG/Opus track per microphone) separately and merges the per-track
// transcripts onto one timeline. The audio lives in recording_files
// (kind=participant_audio) and is captured by LiveKit egress regardless of the
// browser — it survives a mobile flake or a tab close.
func (s *Service) runTracks(ctx context.Context, transcript Transcript) error {
	files, err := s.waitForParticipantAudio(ctx, transcript.RoomSessionID)
	if err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, truncate(err.Error(), 500))
		return err
	}
	if len(files) == 0 {
		s.log.Info("transcription skipped — no participant audio",
			"roomSession", transcript.RoomSessionID)
		if err := s.markComplete(ctx, transcript); err != nil {
			return fmt.Errorf("finalize empty transcript: %w", err)
		}
		return nil
	}

	// meeting_participants is the trusted name source — it's populated from
	// the join token in onParticipantJoined, where p.Name reliably carries
	// the typed display name. recording_files.participant_name comes from
	// track_published webhook events whose Participant.Name field LiveKit
	// does not always relay for guests, so we resolve names by identity
	// here instead of trusting the per-track snapshot.
	nameByIdentity, err := s.sessions.ParticipantNames(ctx, transcript.RoomSessionID)
	if err != nil {
		s.log.Warn("transcription: load participant names",
			"err", err, "roomSession", transcript.RoomSessionID)
		nameByIdentity = nil
	}
	tracks := buildTracksFromFiles(files, nameByIdentity)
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

	// The egress OGGs exist only as transcription input; purge them once the
	// transcript is stored. keepAudio retains them for debugging the pipeline.
	// The composite worker leaves participant_audio alone — this is the only
	// place that owns its lifecycle.
	if !s.keepAudio {
		s.purgeAudioFiles(ctx, transcribed)
	} else {
		s.log.Info("per-participant audio retained (keepAudio)",
			"roomSession", transcript.RoomSessionID, "tracks", len(transcribed))
	}
	return nil
}

// runComposite transcribes the meeting's composite audio mix in a single
// request through the diarizing provider, which returns one speaker-attributed
// transcript. The audio composite (composite.mp3) finishes in minutes — the
// long video render is on its own queue and not blocking transcription.
func (s *Service) runComposite(ctx context.Context, transcript Transcript) error {
	key, err := s.waitForCompositeAudio(ctx, transcript.RoomSessionID)
	if err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, truncate(err.Error(), 500))
		return err
	}
	if key == "" {
		s.log.Info("transcription skipped — no composite audio",
			"roomSession", transcript.RoomSessionID)
		if err := s.markComplete(ctx, transcript); err != nil {
			return fmt.Errorf("finalize empty transcript: %w", err)
		}
		return nil
	}

	audio, err := s.s3.Download(ctx, key)
	if err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, "could not load recording")
		return fmt.Errorf("download composite audio: %w", err)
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

// waitForCompositeAudio waits for the meeting's composite audio mix
// (composite.mp3) to land. The audio job is the fast sibling of the video
// composite — finishes in minutes, lives on its own composite_jobs row.
// The wait returns the S3 key once the row is complete, or "" when no
// composite is going to arrive.
func (s *Service) waitForCompositeAudio(ctx context.Context, roomSessionID uuid.UUID) (string, error) {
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
				if f.Kind != recording.KindCompositeAudio {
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

		// The offline path doesn't insert the composite_audio row until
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

// track is one continuous audio capture for one participant — one row of
// recording_files (kind=participant_audio). Reconnects produce additional
// files, each with its own offset on the meeting timeline.
type track struct {
	identity string
	name     string
	fileID   uuid.UUID
	s3Key    string
	offsetMS int64
}

// waitForParticipantAudio waits until every participant_audio egress for the
// meeting has reached a terminal state, then returns the rows whose recordings
// finalized successfully. It returns whatever is ready when the deadline hits,
// so a single stuck egress doesn't strand the whole meeting.
func (s *Service) waitForParticipantAudio(ctx context.Context, roomSessionID uuid.UUID) ([]recording.File, error) {
	deadline := time.Now().Add(participantAudioReadyTimeout)
	for {
		files, err := s.recordings.ParticipantAudioByRoomSession(ctx, roomSessionID)
		if err != nil {
			return nil, fmt.Errorf("list participant audio: %w", err)
		}
		ready, pending := splitAudioByStatus(files)
		if !pending {
			return ready, nil
		}
		if time.Now().After(deadline) {
			s.log.Warn("transcription: participant audio wait timed out — transcribing what is ready",
				"roomSession", roomSessionID, "ready", len(ready))
			return ready, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(participantAudioReadyInterval):
		}
	}
}

// splitAudioByStatus partitions audio files into the complete ones safe to
// transcribe and a "pending" flag set when any egress is still in flight.
func splitAudioByStatus(files []recording.File) (ready []recording.File, pending bool) {
	for _, f := range files {
		switch f.Status {
		case recording.FileComplete:
			if f.S3Key != "" {
				ready = append(ready, f)
			}
		case recording.FileStarting, recording.FileActive:
			pending = true
		}
	}
	return ready, pending
}

// buildTracksFromFiles maps recording_files rows into per-egress tracks anchored
// on one shared meeting timeline. The earliest started_at across the captures
// is the meeting origin (t=0); each capture's offsetMS = its own started_at −
// origin. A reconnect produces another file with a later started_at and lands
// correctly on the timeline as its own track. nameByIdentity is the trusted
// identity → display-name map from meeting_participants — passed in so
// trackName can prefer it over the per-track snapshot.
func buildTracksFromFiles(files []recording.File, nameByIdentity map[string]string) []track {
	if len(files) == 0 {
		return nil
	}
	origin := fileStart(files[0])
	for _, f := range files[1:] {
		if t := fileStart(f); t.Before(origin) {
			origin = t
		}
	}
	tracks := make([]track, 0, len(files))
	for _, f := range files {
		var offset int64
		if t := fileStart(f); t.After(origin) {
			offset = t.Sub(origin).Milliseconds()
		}
		tracks = append(tracks, track{
			identity: f.ParticipantIdentity,
			name:     trackName(f, nameByIdentity),
			fileID:   f.ID,
			s3Key:    f.S3Key,
			offsetMS: offset,
		})
	}
	return tracks
}

// fileStart returns the wall-clock start of one capture, falling back to
// created_at when the egress webhook never delivered a started_at.
func fileStart(f recording.File) time.Time {
	if f.StartedAt != nil && !f.StartedAt.IsZero() {
		return *f.StartedAt
	}
	return f.CreatedAt
}

// trackName resolves the display name to show next to a track's segments.
// Preference order: meeting_participants table (the trusted snapshot taken
// at participant_joined, where p.Name is reliable), then the per-track
// recording_files.participant_name (best-effort from track_published, which
// LiveKit does not always populate for guests), then the URL-safe identity,
// and finally a generic placeholder.
func trackName(f recording.File, nameByIdentity map[string]string) string {
	if f.ParticipantIdentity != "" {
		if n, ok := nameByIdentity[f.ParticipantIdentity]; ok && n != "" {
			return n
		}
	}
	if f.ParticipantName != "" {
		return f.ParticipantName
	}
	if f.ParticipantIdentity != "" {
		return f.ParticipantIdentity
	}
	return "Participant"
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
	audio, err := s.s3.Download(ctx, t.s3Key)
	if err != nil {
		return nil, fmt.Errorf("download audio %q: %w", t.s3Key, err)
	}

	// Strip silence so Whisper does not abandon a 30-second decoding window on
	// a silent lead-in, and split the result into chunks ≤ maxChunkBytes so a
	// long meeting does not blow past the provider's per-request upload limit
	// (see audio.go). LiveKit egress writes Opus into an OGG container — the
	// extension matters only as a hint to the provider's mime sniffer.
	chunks, err := prepareChunks(ctx, audio)
	switch {
	case errors.Is(err, errNoSpeech):
		s.log.Info("transcription skipped — track has no speech", "identity", t.identity)
		return nil, nil
	case err != nil:
		s.log.Warn("audio prep failed; transcribing original audio as a single request",
			"err", err, "identity", t.identity)
		chunks = []audioChunk{{filename: "audio.ogg", audio: audio}}
	}

	var (
		segments  []Segment
		succeeded int
		firstErr  error
	)
	for i, c := range chunks {
		result, err := s.client.Transcribe(ctx, c.filename, c.audio)
		if err != nil {
			s.log.Warn("transcribe audio chunk failed",
				"err", err, "identity", t.identity,
				"chunk", i+1, "of", len(chunks), "bytes", len(c.audio))
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		succeeded++
		if result.Dropped > 0 {
			s.log.Info("dropped hallucinated transcription segments",
				"dropped", result.Dropped, "identity", t.identity,
				"chunk", i+1, "of", len(chunks))
		}
		segments = append(segments, trackSegments(result, c.regions, t)...)
	}
	if succeeded == 0 && firstErr != nil {
		return nil, firstErr
	}
	return segments, nil
}

// purgeAudioFiles drops the per-participant audio captures of every track that
// was transcribed — both the S3 object and the recording_files row.
// Best-effort: the transcript is already stored, so a failed cleanup is
// logged, not surfaced.
func (s *Service) purgeAudioFiles(ctx context.Context, tracks []track) {
	for _, t := range tracks {
		if t.s3Key != "" {
			if err := s.s3.Delete(ctx, t.s3Key); err != nil {
				s.log.Warn("purge transcribed audio object",
					"err", err, "key", t.s3Key, "identity", t.identity)
				continue
			}
		}
		if err := s.recordings.DeleteParticipantAudioFile(ctx, t.fileID); err != nil {
			s.log.Warn("purge transcribed audio row",
				"err", err, "file", t.fileID, "identity", t.identity)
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
		start, end := utteranceTimeline(regions, u)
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

func utteranceTimeline(regions []speechRegion, u Utterance) (float64, float64) {
	start := remapTimestamp(regions, u.Start)
	end := remapTimestamp(regions, u.End)
	if shouldAnchorToEndingRegion(regions, start, end) {
		start.seconds = regions[end.region].origStart
	}
	return start.seconds, end.seconds
}

type mappedTimestamp struct {
	seconds float64
	region  int
}

func remapTimestamp(regions []speechRegion, t float64) mappedTimestamp {
	if len(regions) == 0 {
		return mappedTimestamp{seconds: t, region: -1}
	}
	for i, r := range regions {
		if t <= r.compactStart+r.dur {
			offset := t - r.compactStart
			if offset < 0 {
				offset = 0
			}
			return mappedTimestamp{seconds: r.origStart + offset, region: i}
		}
	}
	last := len(regions) - 1
	return mappedTimestamp{seconds: regions[last].origStart + regions[last].dur, region: last}
}

func shouldAnchorToEndingRegion(regions []speechRegion, start, end mappedTimestamp) bool {
	if start.region < 0 || end.region < 0 || start.region == end.region {
		return false
	}
	if end.region <= start.region {
		return false
	}
	if end.seconds-start.seconds <= maxReliableUtteranceSpanSeconds {
		return false
	}
	return maxOriginalGap(regions, start.region, end.region) >= longRegionGapSeconds
}

func maxOriginalGap(regions []speechRegion, from, to int) float64 {
	var longest float64
	for i := from; i < to; i++ {
		gap := regions[i+1].origStart - (regions[i].origStart + regions[i].dur)
		if gap > longest {
			longest = gap
		}
	}
	return longest
}

func clampMS(seconds float64) int64 {
	if seconds <= 0 {
		return 0
	}
	return int64(seconds * 1000)
}
