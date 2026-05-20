// Session token storage. The backend returns a short-lived JWT on register or
// login; we keep it in localStorage and send it as a Bearer token.

const TOKEN_KEY = 'conference.session.token'

/** UNAUTHORIZED_EVENT fires when a request is rejected with HTTP 401, so the
 *  session layer can drop a now-invalid account. */
export const UNAUTHORIZED_EVENT = 'conference:unauthorized'

export function getSessionToken(): string | null {
  return localStorage.getItem(TOKEN_KEY)
}

export function setSessionToken(token: string): void {
  localStorage.setItem(TOKEN_KEY, token)
}

export function clearSessionToken(): void {
  localStorage.removeItem(TOKEN_KEY)
}

export function hasSessionToken(): boolean {
  return getSessionToken() !== null
}
