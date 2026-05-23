package api

import (
	"time"

	"github.com/botassist/conference/internal/companies"
	"github.com/botassist/conference/internal/users"
	"github.com/google/uuid"
)

// --- auth ---

// registerRequest creates a new company together with its first (admin) user.
type registerRequest struct {
	CompanyName string `json:"companyName"`
	Name        string `json:"name"`
	Email       string `json:"email"`
	Password    string `json:"password"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// authResponse is returned by register and login: a session token plus the
// signed-in account.
type authResponse struct {
	Token     string            `json:"token"`
	ExpiresAt time.Time         `json:"expiresAt"`
	User      users.User        `json:"user"`
	Company   companies.Company `json:"company"`
}

// accountResponse is the current user and company for a live session.
type accountResponse struct {
	User    users.User        `json:"user"`
	Company companies.Company `json:"company"`
}

// --- company & team ---

// updateCompanyRequest carries a partial update to the caller's company.
// A nil field is left unchanged; SummaryPrompt may be an empty string to clear
// the override (the worker then falls back to the package default).
type updateCompanyRequest struct {
	Name          *string `json:"name"`
	SummaryPrompt *string `json:"summaryPrompt"`
}

// createUserRequest adds a user to the caller's company.
type createUserRequest struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
	Role     string `json:"role"` // "admin" | "member"
}

// updateUserRequest applies a partial update to a team member; a nil field is
// left unchanged.
type updateUserRequest struct {
	Name *string `json:"name"`
	Role *string `json:"role"` // "admin" | "member"
}

// --- api tokens ---

// createTokenRequest mints a long-lived API token for programmatic access
// (Claude Code / the MCP server). The plaintext secret is returned once. The
// token acts as the calling user and inherits their role — there is no role
// field to choose.
type createTokenRequest struct {
	Name          string `json:"name"`
	ExpiresInDays int    `json:"expiresInDays"` // 0 = never expires
}

// --- rooms ---

// createRoomRequest creates a room. Password and WaitingRoom are coupled (one
// without the other is rejected); MemberIDs is the private-session access list.
type createRoomRequest struct {
	Name            string      `json:"name"`
	Description     string      `json:"description"`
	Password        string      `json:"password"`
	WaitingRoom     bool        `json:"waitingRoom"`
	PrivateSessions bool        `json:"privateSessions"`
	MemberIDs       []uuid.UUID `json:"memberIds"`
	ScheduledAt     *time.Time  `json:"scheduledAt"`
	MaxParticipants int         `json:"maxParticipants"`
}

// updateRoomRequest applies a partial room update; a nil field is left
// unchanged. A non-nil MemberIDs (even an empty array) replaces the access list.
type updateRoomRequest struct {
	Slug            *string      `json:"slug"`
	Name            *string      `json:"name"`
	Description     *string      `json:"description"`
	Password        *string      `json:"password"`
	WaitingRoom     *bool        `json:"waitingRoom"`
	PrivateSessions *bool        `json:"privateSessions"`
	MemberIDs       *[]uuid.UUID `json:"memberIds"`
	ScheduledAt     *time.Time   `json:"scheduledAt"`
	MaxParticipants *int         `json:"maxParticipants"`
}

// --- join ---

// joinRequest is a public join attempt. Password is only required when the
// room has one set.
type joinRequest struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

// publicRoomResponse is the non-sensitive room info shown on the pre-join page.
// RequiresPassword signals the pre-join screen to collect a password; the
// password itself is never sent to unauthenticated callers.
type publicRoomResponse struct {
	Slug             string `json:"slug"`
	Name             string `json:"name"`
	Description      string `json:"description"`
	RequiresPassword bool   `json:"requiresPassword"`
	WaitingRoom      bool   `json:"waitingRoom"`
}

// joinResponse carries everything the browser needs to connect to LiveKit.
// A host additionally receives RoomID and HostToken — a room-scoped credential
// for the host-control API, since a password-host has no company session.
type joinResponse struct {
	Token       string `json:"token"`
	WSURL       string `json:"wsUrl"`
	RoomName    string `json:"roomName"`
	RoomTitle   string `json:"roomTitle"`
	Identity    string `json:"identity"`
	DisplayName string `json:"displayName"`
	ChatToken   string `json:"chatToken"`
	IsHost      bool   `json:"isHost"`
	RoomID      string `json:"roomId,omitempty"`
	HostToken   string `json:"hostToken,omitempty"`
	// RecordAudio tells the browser to record and upload the participant's
	// microphone. It is off in "composite" transcription mode, where the
	// meeting's composite-video audio is transcribed instead.
	RecordAudio bool `json:"recordAudio"`
}

// joinResultResponse is the outcome of a public join attempt: a guest is
// either admitted straight away (Join carries the LiveKit payload) or sent to
// the waiting room (RequestID identifies the pending request to poll).
type joinResultResponse struct {
	Status    string        `json:"status"` // "admitted" | "waiting"
	Join      *joinResponse `json:"join,omitempty"`
	RequestID string        `json:"requestId,omitempty"`
}

// --- lobby ---

// lobbyPollResponse is returned while a guest polls their waiting-room request.
// Once Status is "admitted", Join carries a freshly minted LiveKit token.
type lobbyPollResponse struct {
	Status string        `json:"status"` // "pending" | "admitted" | "denied"
	Join   *joinResponse `json:"join,omitempty"`
}

// lobbyRequestResponse is one pending guest shown to the host.
type lobbyRequestResponse struct {
	ID          string    `json:"id"`
	DisplayName string    `json:"displayName"`
	CreatedAt   time.Time `json:"createdAt"`
}

// --- room control ---

// participantResponse is a flattened view of a live LiveKit participant.
type participantResponse struct {
	Identity   string `json:"identity"`
	Name       string `json:"name"`
	SID        string `json:"sid"`
	IsHost     bool   `json:"isHost"`
	JoinedAt   int64  `json:"joinedAt"`
	HasAudio   bool   `json:"hasAudio"`
	AudioMuted bool   `json:"audioMuted"`
	HasVideo   bool   `json:"hasVideo"`
}

type messageResponse struct {
	Message string `json:"message"`
}

type recordingURLResponse struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// --- in-room chat ---

// chatMessageRequest is a chat message posted by an in-room participant.
type chatMessageRequest struct {
	Identity string `json:"identity"`
	Name     string `json:"name"`
	Body     string `json:"body"`
}

// --- sessions ---

// updateSessionRequest applies a partial update to a meeting session's label —
// its name and tags. A nil field is left unchanged; a non-nil empty Tags slice
// clears the tags.
type updateSessionRequest struct {
	Name *string   `json:"name"`
	Tags *[]string `json:"tags"`
}
