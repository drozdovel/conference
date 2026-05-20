import { useCallback, useEffect, useState } from 'react'
import { Check, DoorOpen, X } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import type { LobbyRequest } from '@/lib/types'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Spinner } from '@/components/ui/spinner'
import { formatTime } from '@/lib/utils'
import { useLobbyChime } from '@/components/room/useLobbyChime'

const POLL_MS = 4000

interface Props {
  roomId: string
}

/** LobbyPanel shows the room's waiting guests and lets the host admit or deny
 *  each one. It polls so guests appear without a manual refresh. */
export function LobbyPanel({ roomId }: Props) {
  const [requests, setRequests] = useState<LobbyRequest[]>([])
  const [loaded, setLoaded] = useState(false)
  const [pending, setPending] = useState<Record<string, boolean>>({})
  useLobbyChime(requests, loaded)

  const load = useCallback(async () => {
    try {
      setRequests(await api.listLobby(roomId))
    } catch {
      /* transient — the next poll retries */
    } finally {
      setLoaded(true)
    }
  }, [roomId])

  useEffect(() => {
    void load()
    const timer = setInterval(() => void load(), POLL_MS)
    return () => clearInterval(timer)
  }, [load])

  async function decide(request: LobbyRequest, admit: boolean) {
    if (pending[request.id]) return
    setPending((p) => ({ ...p, [request.id]: true }))
    try {
      if (admit) {
        await api.admitLobby(roomId, request.id)
        toast.success(`${request.displayName} впущен(а)`)
      } else {
        await api.denyLobby(roomId, request.id)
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

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <DoorOpen className="h-4 w-4" />
          Зал ожидания
          {requests.length > 0 ? (
            <span className="rounded-full bg-primary/15 px-2 py-0.5 text-xs font-medium text-primary">
              {requests.length}
            </span>
          ) : null}
        </CardTitle>
      </CardHeader>
      <CardContent>
        {!loaded ? (
          <p className="text-sm text-muted-foreground">Загрузка…</p>
        ) : requests.length === 0 ? (
          <p className="text-sm text-muted-foreground">В зале ожидания сейчас никого нет.</p>
        ) : (
          <ul className="flex flex-col divide-y divide-border">
            {requests.map((request) => {
              const busy = Boolean(pending[request.id])
              return (
                <li key={request.id} className="flex items-center gap-3 py-2.5 first:pt-0">
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-sm">{request.displayName}</p>
                    <p className="text-xs text-muted-foreground">
                      Ожидает с {formatTime(request.createdAt)}
                    </p>
                  </div>
                  <Button
                    size="sm"
                    disabled={busy}
                    onClick={() => decide(request, true)}
                    title="Впустить"
                  >
                    {busy ? <Spinner /> : <Check className="h-3.5 w-3.5" />}
                    Впустить
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={busy}
                    onClick={() => decide(request, false)}
                    className="text-destructive hover:text-destructive"
                    title="Отклонить"
                  >
                    <X className="h-3.5 w-3.5" />
                  </Button>
                </li>
              )
            })}
          </ul>
        )}
      </CardContent>
    </Card>
  )
}
