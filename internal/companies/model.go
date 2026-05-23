// Package companies owns company (tenant) records. A company groups users and
// rooms; every authenticated request is scoped to exactly one company.
package companies

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound is returned when a company lookup matches no row.
var ErrNotFound = errors.New("company not found")

// ErrValidation indicates a caller-supplied payload was rejected.
var ErrValidation = errors.New("validation failed")

// Company is a tenant: it owns users and rooms.
//
// SummaryPrompt is the system prompt used by the post-meeting AI summary
// worker. An empty value falls back to the package default — see
// DefaultSummaryPrompt — so a fresh company gets a sensible summary out of the
// box and an admin only stores a value when they want to override it.
type Company struct {
	ID            uuid.UUID `json:"id"`
	Name          string    `json:"name"`
	SummaryPrompt string    `json:"summaryPrompt"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// DefaultSummaryPrompt is the system prompt used when a company has not set
// one of its own. It is in Russian to match the rest of the product UI.
const DefaultSummaryPrompt = `Ты ассистент, который пишет короткое резюме встречи на русском языке по её расшифровке.

Структурируй ответ как Markdown без лишних вступлений:

## Краткое содержание
2–4 предложения с сутью встречи.

## Ключевые темы
Маркированный список основных тем и обсуждённых вопросов.

## Решения
Что решили, к чему пришли. Если решений не было — напиши «Решений не зафиксировано».

## Действия
Список задач в формате «— ответственный: задача (срок, если назван)». Если задач нет — напиши «Задачи не назначены».

Будь конкретным, не выдумывай факты — опирайся только на расшифровку.`
