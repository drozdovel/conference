// Types mirror the JSON shapes returned by the Go backend.

// --- companies, users & auth ---

export type UserRole = 'admin' | 'member'

/** Company is a tenant: it groups its users and rooms. */
export interface Company {
  id: string
  name: string
  /** summaryPrompt is the system prompt used for AI meeting summaries. An
   *  empty string falls back to the server's default prompt. */
  summaryPrompt: string
  createdAt: string
  updatedAt: string
}

/** User is an account belonging to exactly one company. */
export interface User {
  id: string
  companyId: string
  email: string
  name: string
  role: UserRole
  createdAt: string
  updatedAt: string
}

/** AuthResponse is returned by register and login: a session plus the account. */
export interface AuthResponse {
  token: string
  expiresAt: string
  user: User
  company: Company
}

/** Account is the signed-in user together with their company. */
export interface Account {
  user: User
  company: Company
}

export interface RegisterInput {
  companyName: string
  name: string
  email: string
  password: string
}

export interface LoginInput {
  email: string
  password: string
}

export interface CreateUserInput {
  name: string
  email: string
  password: string
  role: UserRole
}

// --- API tokens ---

/** ApiToken is a long-lived, user-scoped credential for programmatic access
 *  (Claude Code / the MCP server). It acts as the user it belongs to. The
 *  secret never appears here — only its prefix, for identification. */
export interface ApiToken {
  id: string
  companyId: string
  userId: string
  name: string
  prefix: string
  role: UserRole
  lastUsedAt?: string
  expiresAt?: string
  revokedAt?: string
  createdAt: string
}

/** MintedToken is returned once, when a token is created: the stored token plus
 *  its plaintext secret. The secret is never persisted and never shown again. */
export interface MintedToken {
  token: ApiToken
  secret: string
}

/** CreateTokenInput mints an API token. The token acts as the calling user and
 *  inherits their role. expiresInDays of 0 means it never expires. */
export interface CreateTokenInput {
  name: string
  expiresInDays: number
}

// --- rooms ---

export type RoomStatus = 'active' | 'archived'

export interface Room {
  id: string
  slug: string
  name: string
  description: string
  status: RoomStatus
  /** password is plaintext so the host can view and share it; it is only ever
   *  returned on the authenticated room endpoints, never the public one. */
  requiresPassword: boolean
  waitingRoom: boolean
  /** privateSessions restricts the room and its session history to ownerId and
   *  memberIds — even another admin cannot see it when this is on. */
  privateSessions: boolean
  /** ownerId is the user who created the room. */
  ownerId?: string
  /** memberIds is the private-session access list. Present only on a
   *  single-room read, not in the rooms list. */
  memberIds?: string[]
  scheduledAt?: string
  maxParticipants: number
  createdAt: string
  updatedAt: string
}

export interface PublicRoom {
  slug: string
  name: string
  description: string
  requiresPassword: boolean
  waitingRoom: boolean
}

export interface JoinResponse {
  token: string
  wsUrl: string
  roomName: string
  roomTitle: string
  identity: string
  displayName: string
  chatToken: string
  isHost: boolean
  /** roomId and hostToken are present only for a host. hostToken is a
   *  room-scoped credential that authorizes the /host control API — it lets
   *  a password-host (who has no company session) run host controls. */
  roomId?: string
  hostToken?: string
}

/** JoinResult is the outcome of a public join attempt: the guest is either
 *  admitted straight away or parked in the waiting room. */
export type JoinResult =
  | { status: 'admitted'; join: JoinResponse }
  | { status: 'waiting'; requestId: string }

/** LobbyRequest is one pending waiting-room guest shown to the host. */
export interface LobbyRequest {
  id: string
  displayName: string
  createdAt: string
}

/** LobbyPoll is the state of a guest's waiting-room request while they poll.
 *  Once status is 'admitted', join carries a fresh LiveKit token. */
export interface LobbyPoll {
  status: 'pending' | 'admitted' | 'denied'
  join?: JoinResponse
}

export interface Participant {
  identity: string
  name: string
  sid: string
  isHost: boolean
  joinedAt: number
  hasAudio: boolean
  audioMuted: boolean
  hasVideo: boolean
}

export type FileKind =
  | 'composite_video'
  | 'composite_audio'
  | 'participant_audio'
  | 'participant_video'
  | 'screen_share'
export type FileStatus = 'starting' | 'active' | 'complete' | 'failed' | 'aborted'
export type SessionStatus = 'active' | 'completed' | 'failed'

export interface RecordingFile {
  id: string
  sessionId: string
  egressId: string
  kind: FileKind
  participantIdentity?: string
  participantName?: string
  trackSid?: string
  status: FileStatus
  s3Key?: string
  sizeBytes: number
  durationMs: number
  startedAt?: string
  endedAt?: string
  createdAt: string
}

export interface RecordingSession {
  id: string
  roomId: string
  mediaRoom: string
  status: SessionStatus
  startedBy: string
  error?: string
  startedAt: string
  endedAt?: string
  files: RecordingFile[]
}

export interface CreateRoomInput {
  name: string
  description: string
  password: string
  waitingRoom: boolean
  privateSessions: boolean
  memberIds: string[]
  maxParticipants: number
}

/** UpdateRoomInput is a partial room update; an omitted field is left
 *  unchanged. A non-empty memberIds replaces the access list. */
export interface UpdateRoomInput {
  slug?: string
  name?: string
  description?: string
  password?: string
  waitingRoom?: boolean
  privateSessions?: boolean
  memberIds?: string[]
  maxParticipants?: number
}

// --- meeting sessions, chat & transcripts ---

export type MeetingStatus = 'live' | 'ended'

/** MeetingSession is one occupied lifetime of a room. name and tags are an
 *  optional label set by a host or admin to mark and later find the meeting. */
export interface MeetingSession {
  id: string
  roomId: string
  mediaRoom: string
  name: string
  tags: string[]
  status: MeetingStatus
  startedAt: string
  endedAt?: string
}

/** UpdateSessionInput is a partial update of a session's label; an omitted
 *  field is left unchanged. */
export interface UpdateSessionInput {
  name?: string
  tags?: string[]
}

/** SessionSummary is a MeetingSession enriched with counts for the list view.
 *  roomName / roomSlug are present on the company-wide listing. */
export interface SessionSummary extends MeetingSession {
  roomName?: string
  roomSlug?: string
  messageCount: number
  recordingCount: number
  transcriptStatus: string
}

/** SessionPage is one page of a session search. */
export interface SessionPage {
  items: SessionSummary[]
  total: number
  limit: number
  offset: number
}

/** SessionFilters narrows and paginates a session listing. The duration bounds
 *  are in seconds; search matches a session's name, tags, chat and transcript. */
export interface SessionFilters {
  from?: string
  to?: string
  status?: MeetingStatus
  search?: string
  minDuration?: number
  maxDuration?: number
  limit?: number
  offset?: number
}

/** ChatMessage is one in-room chat message attributed to its sender. */
export interface ChatMessage {
  id: string
  roomSessionId: string
  identity: string
  name: string
  body: string
  createdAt: string
}

export type TranscriptStatus = 'pending' | 'processing' | 'complete' | 'failed'

/** TranscriptSegment is one utterance on the shared meeting timeline. */
export interface TranscriptSegment {
  id: string
  transcriptId: string
  identity: string
  name: string
  startMs: number
  endMs: number
  text: string
}

/** Transcript is the merged, speaker-attributed transcript of a meeting. */
export interface Transcript {
  id: string
  roomSessionId: string
  status: TranscriptStatus
  model: string
  error?: string
  createdAt: string
  updatedAt: string
  segments: TranscriptSegment[]
}

export type CompositeJobStatus = 'pending' | 'processing' | 'complete' | 'failed'

/** CompositeJobKind names which artifact one job produces. A meeting has one
 * of each: the audio mix finishes in minutes (and unblocks the transcript +
 * summary), the video composite runs separately for hours. */
export type CompositeJobKind = 'audio' | 'video'

/** CompositeJobStage is the in-flight step inside StatusProcessing — what
 * the worker is doing right now. The UI joins it with `message` (free-text
 * detail like "ffmpeg t=12:34 / 58:30") and `progressPct` to show concrete
 * progress instead of an indeterminate spinner. */
export type CompositeJobStage =
  | ''
  | 'queued'
  | 'waiting_for_captures'
  | 'downloading'
  | 'rendering'
  | 'uploading'
  | 'done'
  | 'failed'

/** CompositeJob is one render task for a finished meeting (one row per
 * kind in composite_jobs). */
export interface CompositeJob {
  id: string
  roomSessionId: string
  kind: CompositeJobKind
  status: CompositeJobStatus
  stage?: CompositeJobStage
  message?: string
  progressPct: number
  error?: string
  createdAt: string
  updatedAt: string
}

export type SummaryStatus = 'pending' | 'processing' | 'complete' | 'failed'

/** MeetingSummary is the AI-generated Markdown summary of one meeting. */
export interface MeetingSummary {
  id: string
  roomSessionId: string
  status: SummaryStatus
  model: string
  prompt: string
  content: string
  error?: string
  createdAt: string
  updatedAt: string
}

/** SessionDetail is one meeting session with everything it produced. */
export interface SessionDetail {
  session: MeetingSession
  recordings: RecordingSession[]
  chat: ChatMessage[]
  transcript?: Transcript
  summary?: MeetingSummary
  /** compositeJobs are the per-kind render jobs (audio + video). The audio
   * job is the fast unblocker for transcript + summary; the video job is
   * independent and may still be processing long after the audio is done. */
  compositeJobs?: CompositeJob[]
}
