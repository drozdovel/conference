import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react'
import { api } from './api'
import {
  UNAUTHORIZED_EVENT,
  clearSessionToken,
  hasSessionToken,
  setSessionToken,
} from './auth'
import type { Account, AuthResponse, Company } from './types'

type SessionStatus = 'loading' | 'authed' | 'anon'

interface SessionValue {
  status: SessionStatus
  account: Account | null
  isAdmin: boolean
  signIn: (auth: AuthResponse) => void
  signOut: () => void
  setCompany: (company: Company) => void
}

const SessionContext = createContext<SessionValue | null>(null)

/** SessionProvider resolves the current account from a stored token and exposes
 *  it — together with sign-in/out — to the whole app. */
export function SessionProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<SessionStatus>(
    hasSessionToken() ? 'loading' : 'anon',
  )
  const [account, setAccount] = useState<Account | null>(null)

  // On boot, exchange a stored token for the live account.
  useEffect(() => {
    if (!hasSessionToken()) {
      return
    }
    let active = true
    api
      .me()
      .then((acc) => {
        if (!active) return
        setAccount(acc)
        setStatus('authed')
      })
      .catch(() => {
        if (!active) return
        clearSessionToken()
        setAccount(null)
        setStatus('anon')
      })
    return () => {
      active = false
    }
  }, [])

  const signOut = useCallback(() => {
    clearSessionToken()
    setAccount(null)
    setStatus('anon')
  }, [])

  // A 401 anywhere in the app means the token is no longer valid — drop it.
  useEffect(() => {
    window.addEventListener(UNAUTHORIZED_EVENT, signOut)
    return () => window.removeEventListener(UNAUTHORIZED_EVENT, signOut)
  }, [signOut])

  const signIn = useCallback((auth: AuthResponse) => {
    setSessionToken(auth.token)
    setAccount({ user: auth.user, company: auth.company })
    setStatus('authed')
  }, [])

  const setCompany = useCallback((company: Company) => {
    setAccount((prev) => (prev ? { ...prev, company } : prev))
  }, [])

  const value = useMemo<SessionValue>(
    () => ({
      status,
      account,
      isAdmin: account?.user.role === 'admin',
      signIn,
      signOut,
      setCompany,
    }),
    [status, account, signIn, signOut, setCompany],
  )

  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>
}

/** useSession returns the active session. Throws if used outside the provider. */
export function useSession(): SessionValue {
  const ctx = useContext(SessionContext)
  if (!ctx) {
    throw new Error('useSession must be used within a SessionProvider')
  }
  return ctx
}

/** useAccount is useSession narrowed to a guaranteed account, for use inside
 *  authenticated routes where RequireAuth has already gated access. */
export function useAccount(): SessionValue & { account: Account } {
  const session = useSession()
  if (!session.account) {
    throw new Error('useAccount must be used within an authenticated route')
  }
  return { ...session, account: session.account }
}
