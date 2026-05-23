import { UNAUTHORIZED_EVENT, clearSessionToken, getSessionToken } from './auth'
import type {
  Account,
  ApiToken,
  AuthResponse,
  ChatMessage,
  Company,
  CreateRoomInput,
  CreateTokenInput,
  CreateUserInput,
  JoinResult,
  LobbyPoll,
  LobbyRequest,
  LoginInput,
  MeetingSession,
  MintedToken,
  Participant,
  PublicRoom,
  RecordingSession,
  RegisterInput,
  Room,
  SessionDetail,
  SessionFilters,
  SessionPage,
  UpdateRoomInput,
  UpdateSessionInput,
  User,
} from './types'

/** ApiError carries the HTTP status alongside the server's error message. */
export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
    this.name = 'ApiError'
  }
}

interface RequestOptions {
  method?: string
  body?: unknown
  /** auth attaches the session Bearer token; set it for every /admin route. */
  auth?: boolean
  /** token attaches an explicit Bearer token, used for the /host control API
   *  which is authorized by a room-scoped host token rather than a session. */
  token?: string
}

async function request<T>(path: string, opts: RequestOptions = {}): Promise<T> {
  const headers: Record<string, string> = {}
  if (opts.body !== undefined) {
    headers['Content-Type'] = 'application/json'
  }
  if (opts.token) {
    headers['Authorization'] = `Bearer ${opts.token}`
  } else if (opts.auth) {
    const token = getSessionToken()
    if (token) {
      headers['Authorization'] = `Bearer ${token}`
    }
  }

  const res = await fetch(`/api/v1${path}`, {
    method: opts.method ?? 'GET',
    headers,
    body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined,
  })

  // An expired or rejected token: drop it and let the session layer re-auth.
  if (res.status === 401 && opts.auth) {
    clearSessionToken()
    window.dispatchEvent(new Event(UNAUTHORIZED_EVENT))
  }
  if (res.status === 204) {
    return undefined as T
  }

  const text = await res.text()
  const data = text ? JSON.parse(text) : undefined
  if (!res.ok) {
    const message = (data as { error?: string } | undefined)?.error ?? `Не удалось выполнить запрос (${res.status})`
    throw new ApiError(res.status, message)
  }
  return data as T
}

interface RecordingURL {
  url: string
  expiresAt: string
}

interface ChatMessageInput {
  identity: string
  name: string
  body: string
}

/** sessionQuery serialises session filters into a URL query string, omitting
 *  every unset field. */
function sessionQuery(filters: SessionFilters): string {
  const params = new URLSearchParams()
  if (filters.from) params.set('from', filters.from)
  if (filters.to) params.set('to', filters.to)
  if (filters.status) params.set('status', filters.status)
  if (filters.search) params.set('search', filters.search)
  if (filters.minDuration !== undefined) params.set('minDuration', String(filters.minDuration))
  if (filters.maxDuration !== undefined) params.set('maxDuration', String(filters.maxDuration))
  if (filters.limit !== undefined) params.set('limit', String(filters.limit))
  if (filters.offset !== undefined) params.set('offset', String(filters.offset))
  const query = params.toString()
  return query ? `?${query}` : ''
}

export const api = {
  // --- auth ---
  register: (body: RegisterInput) =>
    request<AuthResponse>('/auth/register', { method: 'POST', body }),
  login: (body: LoginInput) => request<AuthResponse>('/auth/login', { method: 'POST', body }),
  me: () => request<Account>('/auth/me', { auth: true }),

  // --- public ---
  publicRoom: (slug: string) => request<PublicRoom>(`/rooms/${slug}`),
  join: (slug: string, name: string, password?: string) =>
    request<JoinResult>(`/rooms/${slug}/join`, {
      method: 'POST',
      body: { name, password: password ?? '' },
    }),
  lobbyPoll: (slug: string, requestId: string) =>
    request<LobbyPoll>(`/rooms/${slug}/lobby/${requestId}`),

  // --- public: in-room chat ---
  listMessages: (slug: string) => request<ChatMessage[]>(`/rooms/${slug}/messages`),
  postMessage: (slug: string, body: ChatMessageInput, chatToken: string) =>
    request<ChatMessage>(`/rooms/${slug}/messages`, { method: 'POST', body, token: chatToken }),

  // --- company & team ---
  getCompany: () => request<Company>('/admin/company', { auth: true }),
  updateCompany: (body: { name?: string; summaryPrompt?: string }) =>
    request<Company>('/admin/company', { method: 'PATCH', body, auth: true }),
  listUsers: () => request<User[]>('/admin/users', { auth: true }),
  createUser: (body: CreateUserInput) =>
    request<User>('/admin/users', { method: 'POST', body, auth: true }),

  // --- API tokens ---
  listApiTokens: () => request<ApiToken[]>('/admin/api-tokens', { auth: true }),
  createApiToken: (body: CreateTokenInput) =>
    request<MintedToken>('/admin/api-tokens', { method: 'POST', body, auth: true }),
  revokeApiToken: (id: string) =>
    request<ApiToken>(`/admin/api-tokens/${id}`, { method: 'DELETE', auth: true }),

  // --- rooms ---
  listRooms: () => request<Room[]>('/admin/rooms', { auth: true }),
  getRoom: (id: string) => request<Room>(`/admin/rooms/${id}`, { auth: true }),
  createRoom: (body: CreateRoomInput) =>
    request<Room>('/admin/rooms', { method: 'POST', body, auth: true }),
  updateRoom: (id: string, body: UpdateRoomInput) =>
    request<Room>(`/admin/rooms/${id}`, { method: 'PATCH', body, auth: true }),
  archiveRoom: (id: string) =>
    request<Room>(`/admin/rooms/${id}`, { method: 'DELETE', auth: true }),
  reactivateRoom: (id: string) =>
    request<Room>(`/admin/rooms/${id}/reactivate`, { method: 'POST', auth: true }),

  // --- waiting room ---
  listLobby: (id: string) =>
    request<LobbyRequest[]>(`/admin/rooms/${id}/lobby`, { auth: true }),
  admitLobby: (id: string, requestId: string) =>
    request<LobbyRequest>(`/admin/rooms/${id}/lobby/${requestId}/admit`, {
      method: 'POST',
      auth: true,
    }),
  denyLobby: (id: string, requestId: string) =>
    request<LobbyRequest>(`/admin/rooms/${id}/lobby/${requestId}/deny`, {
      method: 'POST',
      auth: true,
    }),

  // --- room control ---
  listParticipants: (id: string) =>
    request<Participant[]>(`/admin/rooms/${id}/participants`, { auth: true }),
  muteParticipant: (id: string, identity: string) =>
    request<{ message: string }>(`/admin/rooms/${id}/participants/${identity}/mute`, {
      method: 'POST',
      auth: true,
    }),
  removeParticipant: (id: string, identity: string) =>
    request<{ message: string }>(`/admin/rooms/${id}/participants/${identity}/remove`, {
      method: 'POST',
      auth: true,
    }),

  // --- recording ---
  startRecording: (id: string) =>
    request<RecordingSession>(`/admin/rooms/${id}/recording/start`, {
      method: 'POST',
      auth: true,
    }),
  stopRecording: (id: string) =>
    request<RecordingSession>(`/admin/rooms/${id}/recording/stop`, {
      method: 'POST',
      auth: true,
    }),
  activeRecording: (id: string) =>
    request<RecordingSession | undefined>(`/admin/rooms/${id}/recording/active`, { auth: true }),
  listRecordings: (id: string) =>
    request<RecordingSession[]>(`/admin/rooms/${id}/recordings`, { auth: true }),
  recordingUrl: (fileId: string) =>
    request<RecordingURL>(`/admin/recordings/${fileId}/url`, { auth: true }),

  // --- meeting sessions ---
  listSessions: (id: string, filters: SessionFilters = {}) =>
    request<SessionPage>(`/admin/rooms/${id}/sessions${sessionQuery(filters)}`, { auth: true }),
  getSession: (sessionId: string) =>
    request<SessionDetail>(`/admin/sessions/${sessionId}`, { auth: true }),
  updateSession: (sessionId: string, body: UpdateSessionInput) =>
    request<MeetingSession>(`/admin/sessions/${sessionId}`, {
      method: 'PATCH',
      body,
      auth: true,
    }),
  deleteSession: (sessionId: string) =>
    request<void>(`/admin/sessions/${sessionId}`, { method: 'DELETE', auth: true }),
  transcribeSession: (sessionId: string) =>
    request<{ message: string }>(`/admin/sessions/${sessionId}/transcribe`, {
      method: 'POST',
      auth: true,
    }),
  summarizeSession: (sessionId: string) =>
    request<{ message: string }>(`/admin/sessions/${sessionId}/summarize`, {
      method: 'POST',
      auth: true,
    }),

  // --- room-host control ---
  // Authorized by a room-scoped host token (not a session): the room is
  // carried inside the token, so these routes take no room id.
  host: {
    listLobby: (token: string) => request<LobbyRequest[]>('/host/lobby', { token }),
    admitLobby: (token: string, requestId: string) =>
      request<LobbyRequest>(`/host/lobby/${requestId}/admit`, { method: 'POST', token }),
    denyLobby: (token: string, requestId: string) =>
      request<LobbyRequest>(`/host/lobby/${requestId}/deny`, { method: 'POST', token }),
    muteParticipant: (token: string, identity: string) =>
      request<{ message: string }>(
        `/host/participants/${encodeURIComponent(identity)}/mute`,
        { method: 'POST', token },
      ),
    removeParticipant: (token: string, identity: string) =>
      request<{ message: string }>(
        `/host/participants/${encodeURIComponent(identity)}/remove`,
        { method: 'POST', token },
      ),
    activeRecording: (token: string) =>
      request<RecordingSession | undefined>('/host/recording/active', { token }),
    stopRecording: (token: string) =>
      request<RecordingSession>('/host/recording/stop', { method: 'POST', token }),
    getSession: (token: string) => request<MeetingSession>('/host/session', { token }),
    updateSession: (token: string, body: UpdateSessionInput) =>
      request<MeetingSession>('/host/session', { method: 'PATCH', body, token }),
  },
}
