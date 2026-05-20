import { useEffect, useRef } from 'react'
import type { LobbyRequest } from '@/lib/types'
import { playChime } from '@/lib/chime'

/** useLobbyChime sounds a notification whenever a new guest appears in the
 *  waiting-room list.
 *
 *  The first list received once `ready` is true becomes a silent baseline, so
 *  guests already queued when the host opens the panel do not chime — only
 *  genuinely new arrivals do. `ready` guards against the initial empty render
 *  being mistaken for that baseline. */
export function useLobbyChime(requests: LobbyRequest[], ready: boolean): void {
  // null until the baseline is captured; afterwards, the set of ids seen so far.
  const seen = useRef<Set<string> | null>(null)

  useEffect(() => {
    if (!ready) return
    const ids = new Set(requests.map((r) => r.id))
    if (seen.current === null) {
      seen.current = ids
      return
    }
    const hasNew = requests.some((r) => !seen.current?.has(r.id))
    seen.current = ids
    if (hasNew) playChime()
  }, [requests, ready])
}
