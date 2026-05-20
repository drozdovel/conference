import { useEffect, useState } from 'react'
import { DoorClosed } from 'lucide-react'
import { api } from '@/lib/api'
import type { JoinResponse } from '@/lib/types'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Spinner } from '@/components/ui/spinner'

const POLL_MS = 4000
/** Stop polling after this long so an unattended lobby does not spin forever. */
const MAX_WAIT_MS = 5 * 60 * 1000

interface Props {
  slug: string
  requestId: string
  roomName: string
  /** Called with a fresh join token once the host admits the guest. */
  onAdmitted: (join: JoinResponse) => void
  /** Returns the guest to the pre-join screen. */
  onDismiss: () => void
}

type Phase = 'waiting' | 'denied' | 'timeout'

/** LobbyWaiting parks a guest while the host decides, polling the lobby until
 *  admitted, denied, or the wait cap is reached. */
export function LobbyWaiting({ slug, requestId, roomName, onAdmitted, onDismiss }: Props) {
  const [phase, setPhase] = useState<Phase>('waiting')

  useEffect(() => {
    let cancelled = false
    let timer: ReturnType<typeof setTimeout>
    const startedAt = Date.now()

    const tick = async () => {
      try {
        const poll = await api.lobbyPoll(slug, requestId)
        if (cancelled) return
        if (poll.status === 'admitted' && poll.join) {
          onAdmitted(poll.join)
          return
        }
        if (poll.status === 'denied') {
          setPhase('denied')
          return
        }
      } catch {
        /* transient network error — keep polling until the cap */
      }
      if (cancelled) return
      if (Date.now() - startedAt > MAX_WAIT_MS) {
        setPhase('timeout')
        return
      }
      timer = setTimeout(() => void tick(), POLL_MS)
    }

    timer = setTimeout(() => void tick(), POLL_MS)
    return () => {
      cancelled = true
      clearTimeout(timer)
    }
  }, [slug, requestId, onAdmitted])

  return (
    <div className="flex min-h-screen items-center justify-center px-6 py-10">
      <Card className="w-full max-w-md">
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <DoorClosed className="h-5 w-5" />
            {phase === 'waiting' ? 'Ожидание входа' : 'Доступ не предоставлен'}
          </CardTitle>
          <CardDescription>{roomName}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {phase === 'waiting' ? (
            <div className="flex items-center gap-3 text-sm text-muted-foreground">
              <Spinner />
              <span>Ведущий получил уведомление — вы войдёте, как только он вас впустит.</span>
            </div>
          ) : (
            <p className="text-sm text-muted-foreground">
              {phase === 'denied'
                ? 'Ведущий не впустил вас на эту встречу.'
                : 'Вас никто не впустил. Возможно, ведущий ещё не присоединился к встрече.'}
            </p>
          )}
          {phase !== 'waiting' ? (
            <Button variant="outline" onClick={onDismiss}>
              Попробовать снова
            </Button>
          ) : null}
        </CardContent>
      </Card>
    </div>
  )
}
