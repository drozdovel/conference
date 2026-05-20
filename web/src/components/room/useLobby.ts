import { useCallback, useEffect, useState } from 'react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import type { LobbyRequest } from '@/lib/types'
import { useLobbyChime } from '@/components/room/useLobbyChime'

const POLL_MS = 5000

/** Lobby is the waiting-room state shared by the host panel and the control bar. */
export interface Lobby {
  /** Guests currently waiting for the host to admit them. */
  requests: LobbyRequest[]
  /** False until the first poll resolves — the chime's silent-baseline guard. */
  loaded: boolean
  /** Per-request in-flight guard so an admit/deny button cannot double-submit. */
  pending: Record<string, boolean>
  /** Admit (admit=true) or deny one waiting guest. */
  decide: (request: LobbyRequest, admit: boolean) => Promise<void>
}

/**
 * useLobby polls the waiting room for a host so the arrival chime and the
 * waiting-guest count keep working whether or not the host panel is open. Like
 * useRoomChat it MUST be mounted at the Stage level, not inside the panel — a
 * closed panel that unmounts the polling is exactly the bug this fixes.
 *
 * For a guest (no hostToken) it is inert: it polls nothing and stays empty.
 */
export function useLobby(hostToken: string | undefined): Lobby {
  const [requests, setRequests] = useState<LobbyRequest[]>([])
  const [loaded, setLoaded] = useState(false)
  const [pending, setPending] = useState<Record<string, boolean>>({})
  useLobbyChime(requests, loaded)

  const refresh = useCallback(async () => {
    if (!hostToken) return
    try {
      setRequests(await api.host.listLobby(hostToken))
    } catch {
      /* transient — the next poll retries */
    } finally {
      setLoaded(true)
    }
  }, [hostToken])

  useEffect(() => {
    if (!hostToken) return
    void refresh()
    const timer = setInterval(() => void refresh(), POLL_MS)
    return () => clearInterval(timer)
  }, [hostToken, refresh])

  async function decide(request: LobbyRequest, admit: boolean) {
    if (!hostToken || pending[request.id]) return
    setPending((p) => ({ ...p, [request.id]: true }))
    try {
      if (admit) {
        await api.host.admitLobby(hostToken, request.id)
        toast.success(`${request.displayName} впущен(а)`)
      } else {
        await api.host.denyLobby(hostToken, request.id)
        toast.success(`${request.displayName} отклонён(а)`)
      }
      setRequests((prev) => prev.filter((r) => r.id !== request.id))
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось выполнить действие')
    } finally {
      setPending((p) => {
        const next = { ...p }
        delete next[request.id]
        return next
      })
    }
  }

  return { requests, loaded, pending, decide }
}
