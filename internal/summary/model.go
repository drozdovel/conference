// Package summary turns a completed meeting transcript into a short
// Markdown summary using an OpenAI-spec /chat/completions endpoint.
//
// The provider is abstract: any service that speaks the OpenAI chat API works
// (OpenAI, an aggregator/router, a self-hosted vLLM), so the concrete vendor is
// selected purely through configuration.
package summary

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound is returned when a summary lookup matches no row.
var ErrNotFound = errors.New("summary not found")

// Status is the lifecycle state of a meeting summary job.
type Status string

const (
	StatusPending    Status = "pending"
	StatusProcessing Status = "processing"
	StatusComplete   Status = "complete"
	StatusFailed     Status = "failed"
)

// Summary is the AI-generated summary of one meeting session. Prompt and Model
// capture the inputs the rendered content was produced with, so a stored
// summary stays interpretable even if the company prompt is later edited.
type Summary struct {
	ID            uuid.UUID `json:"id"`
	RoomSessionID uuid.UUID `json:"roomSessionId"`
	Status        Status    `json:"status"`
	Model         string    `json:"model"`
	Prompt        string    `json:"prompt"`
	Content       string    `json:"content"`
	Error         string    `json:"error,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}
