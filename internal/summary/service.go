package summary

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/botassist/conference/internal/companies"
	"github.com/botassist/conference/internal/rooms"
	"github.com/botassist/conference/internal/session"
	"github.com/botassist/conference/internal/transcription"
	"github.com/google/uuid"
)

const (
	jobTimeout          = 10 * time.Minute
	processingLease     = 3 * time.Minute
	processingHeartbeat = time.Minute
	workerIdleInterval  = 5 * time.Second
)

// transcriptReader is the slice of the transcription service the summary
// worker uses. Kept narrow so the package depends on a behaviour, not on the
// concrete service.
type transcriptReader interface {
	ByRoomSession(ctx context.Context, roomSessionID uuid.UUID) (transcription.Transcript, error)
}

// roomReader is the slice of the rooms service the summary worker uses to
// locate a session's owning company.
type roomReader interface {
	GetByIDUnscoped(ctx context.Context, id uuid.UUID) (rooms.Room, error)
}

// companyReader is the slice of the companies service the worker uses to read
// the company-specific summary prompt.
type companyReader interface {
	GetByID(ctx context.Context, id uuid.UUID) (companies.Company, error)
}

// sessionReader is the slice of the session service the worker uses to resolve
// a room session's room.
type sessionReader interface {
	ByID(ctx context.Context, id uuid.UUID) (session.Session, error)
}

// Service orchestrates post-meeting summarization. It claims jobs off the
// meeting_summaries queue, loads the company prompt + transcript, calls the
// OpenAI-spec chat client and stores the rendered Markdown.
type Service struct {
	repo          *Repository
	companies     companyReader
	rooms         roomReader
	sessions      sessionReader
	transcription transcriptReader
	client        *Client
	log           *slog.Logger
}

// NewService builds a summary Service.
func NewService(
	repo *Repository,
	companiesSvc companyReader,
	roomsSvc roomReader,
	sessionsSvc sessionReader,
	transcriptionSvc transcriptReader,
	client *Client,
	log *slog.Logger,
) *Service {
	return &Service{
		repo:          repo,
		companies:     companiesSvc,
		rooms:         roomsSvc,
		sessions:      sessionsSvc,
		transcription: transcriptionSvc,
		client:        client,
		log:           log,
	}
}

// Enabled reports whether the summary provider is configured.
func (s *Service) Enabled() bool { return s.client != nil }

// ByRoomSession returns a meeting session's summary, or ErrNotFound.
func (s *Service) ByRoomSession(ctx context.Context, roomSessionID uuid.UUID) (Summary, error) {
	return s.repo.ByRoomSession(ctx, roomSessionID)
}

// SummarizeRoomSession enqueues summarization for a finished meeting. It is a
// no-op when summarization is not configured.
func (s *Service) SummarizeRoomSession(ctx context.Context, roomSessionID uuid.UUID) error {
	if !s.Enabled() {
		return nil
	}
	prompt, err := s.promptFor(ctx, roomSessionID)
	if err != nil {
		return err
	}
	if _, err := s.repo.Enqueue(ctx, roomSessionID, s.client.Model(), prompt); err != nil {
		return err
	}
	return nil
}

// promptFor returns the system prompt the worker should send for one session,
// falling back to companies.DefaultSummaryPrompt when the owning company has
// not set one.
func (s *Service) promptFor(ctx context.Context, roomSessionID uuid.UUID) (string, error) {
	sess, err := s.sessions.ByID(ctx, roomSessionID)
	if err != nil {
		return "", fmt.Errorf("load session: %w", err)
	}
	room, err := s.rooms.GetByIDUnscoped(ctx, sess.RoomID)
	if err != nil {
		return "", fmt.Errorf("load room: %w", err)
	}
	if room.CompanyID == nil || *room.CompanyID == uuid.Nil {
		return companies.DefaultSummaryPrompt, nil
	}
	company, err := s.companies.GetByID(ctx, *room.CompanyID)
	if err != nil {
		return "", fmt.Errorf("load company: %w", err)
	}
	return company.ResolveSummaryPrompt(), nil
}

// RunWorker claims and processes queued summary jobs until ctx is cancelled.
// Multiple API replicas can run this loop safely: ClaimNext uses
// FOR UPDATE SKIP LOCKED and processing jobs are leased through updated_at.
func (s *Service) RunWorker(ctx context.Context) {
	if !s.Enabled() {
		return
	}
	for {
		worked, err := s.processNext(ctx)
		if err != nil {
			s.log.Error("summary worker", "err", err)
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
	job, err := s.repo.ClaimNext(ctx, staleBefore)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	jobCtx, cancel := context.WithTimeout(context.Background(), jobTimeout)
	defer cancel()
	stopHeartbeat := s.startHeartbeat(jobCtx, job.ID)
	err = s.run(jobCtx, job)
	stopHeartbeat()
	if err != nil {
		s.log.Error("summary job failed", "err", err, "roomSession", job.RoomSessionID)
	}
	return true, nil
}

func (s *Service) startHeartbeat(ctx context.Context, summaryID uuid.UUID) func() {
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
				if err := s.repo.TouchProcessing(context.Background(), summaryID); err != nil {
					s.log.Warn("summary heartbeat failed", "err", err, "summary", summaryID)
				}
			}
		}
	}()
	return func() { close(done) }
}

// run loads the transcript, asks the AI for a summary and stores the result.
func (s *Service) run(ctx context.Context, job Summary) error {
	transcript, err := s.transcription.ByRoomSession(ctx, job.RoomSessionID)
	if err != nil {
		msg := fmt.Sprintf("transcript unavailable: %v", err)
		_ = s.repo.SetStatus(context.Background(), job.ID, StatusFailed, truncate(msg, 500))
		return fmt.Errorf("load transcript: %w", err)
	}
	if transcript.Status != transcription.StatusComplete {
		// Should not happen — the transcription worker only enqueues us on
		// completion — but defend against an out-of-band enqueue.
		_ = s.repo.SetStatus(context.Background(), job.ID, StatusFailed, "transcript is not complete")
		return fmt.Errorf("transcript not complete: %s", transcript.Status)
	}

	text := renderTranscript(transcript, s.client.MaxInputChars())
	if strings.TrimSpace(text) == "" {
		// An empty transcript (no speech) has nothing to summarize. Mark the
		// job complete with empty content so the UI can show "no summary"
		// rather than spinning forever.
		if err := s.repo.SetContent(ctx, job.ID, ""); err != nil {
			return fmt.Errorf("store empty summary: %w", err)
		}
		s.log.Info("summary skipped — empty transcript", "roomSession", job.RoomSessionID)
		return nil
	}

	content, err := s.client.Summarize(ctx, job.Prompt, text)
	if err != nil {
		_ = s.repo.SetStatus(context.Background(), job.ID, StatusFailed, truncate(err.Error(), 500))
		return err
	}
	if err := s.repo.SetContent(ctx, job.ID, content); err != nil {
		return fmt.Errorf("store summary: %w", err)
	}
	s.log.Info("summary complete",
		"roomSession", job.RoomSessionID, "chars", len(content))
	return nil
}

// renderTranscript flattens a transcript's segments into a single
// speaker-prefixed string suitable as a chat-completion user message,
// truncated to maxChars characters so a long meeting cannot blow the context
// window.
func renderTranscript(t transcription.Transcript, maxChars int) string {
	var b strings.Builder
	for _, seg := range t.Segments {
		text := strings.TrimSpace(seg.Text)
		if text == "" {
			continue
		}
		name := strings.TrimSpace(seg.ParticipantName)
		if name == "" {
			name = strings.TrimSpace(seg.ParticipantIdentity)
		}
		if name == "" {
			name = "?"
		}
		b.WriteString(name)
		b.WriteString(": ")
		b.WriteString(text)
		b.WriteString("\n")
	}
	out := strings.TrimSpace(b.String())
	if maxChars > 0 && len(out) > maxChars {
		out = out[:maxChars] + "\n…[обрезано]"
	}
	return out
}
