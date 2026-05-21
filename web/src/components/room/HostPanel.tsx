import { useCallback, useEffect, useState } from 'react'
import { useParticipants } from '@livekit/components-react'
import type { Participant } from 'livekit-client'
import { Check, Circle, MicOff, UserX, X } from 'lucide-react'
import { toast } from 'sonner'
import { api, ApiError } from '@/lib/api'
import type { RecordingSession } from '@/lib/types'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import type { Lobby } from '@/components/room/useLobby'
import { useParticipantFlags } from '@/components/room/useParticipantFlags'

const POLL_MS = 5000

interface Props {
  /** hostToken is the room-scoped credential for the /host control API. */
  hostToken: string
  /** lobby is the always-mounted waiting-room state — see useLobby. */
  lobby: Lobby
  open: boolean
  onClose: () => void
}

function participantIsHost(p: Participant): boolean {
  if (!p.metadata) return false
  try {
    return (JSON.parse(p.metadata) as { role?: string }).role === 'host'
  } catch {
    return false
  }
}

export function HostPanel({ hostToken, lobby, open, onClose }: Props) {
  const participants = useParticipants()

  if (!open) return null

  return (
    <aside className="absolute inset-0 z-40 flex w-full flex-col border-l border-border bg-card sm:static sm:z-auto sm:w-80 sm:shrink-0">
      <div className="flex items-center justify-between border-b border-border px-4 py-3">
        <h2 className="text-sm font-semibold">Управление ведущего</h2>
        <Button variant="ghost" size="icon" onClick={onClose} title="Закрыть">
          <X className="h-4 w-4" />
        </Button>
      </div>

      <RecordingControl hostToken={hostToken} />
      <LobbySection lobby={lobby} />

      <div className="flex-1 overflow-y-auto">
        <p className="px-4 pb-1 pt-3 text-xs font-medium uppercase tracking-wide text-muted-foreground">
          Участники ({participants.length})
        </p>
        <ul className="flex flex-col">
          {participants.map((p) => (
            <ParticipantRow key={p.sid} hostToken={hostToken} participant={p} />
          ))}
        </ul>
      </div>
    </aside>
  )
}

function ParticipantRow({ hostToken, participant }: { hostToken: string; participant: Participant }) {
  const [busy, setBusy] = useState(false)
  const { micEnabled } = useParticipantFlags(participant)
  const name = participant.name || participant.identity
  const isHost = participantIsHost(participant)

  async function act(kind: 'mute' | 'remove') {
    if (busy) return
    setBusy(true)
    try {
      if (kind === 'mute') {
        await api.host.muteParticipant(hostToken, participant.identity)
        toast.success(`Микрофон ${name} выключен`)
      } else {
        await api.host.removeParticipant(hostToken, participant.identity)
        toast.success(`${name} удалён`)
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось выполнить действие')
    } finally {
      setBusy(false)
    }
  }

  return (
    <li className="flex items-center gap-2 px-4 py-2 hover:bg-secondary/50">
      <div className="min-w-0 flex-1">
        <p className="flex items-center gap-1.5 text-sm">
          {micEnabled ? null : <MicOff className="h-3.5 w-3.5 shrink-0 text-destructive" />}
          <span className="truncate">
            {name}
            {participant.isLocal ? ' (вы)' : ''}
          </span>
        </p>
        {isHost ? (
          <Badge variant="outline" className="mt-0.5">
            ведущий
          </Badge>
        ) : null}
      </div>
      {participant.isLocal ? null : (
        <>
          <Button
            variant="ghost"
            size="icon"
            disabled={busy || !micEnabled}
            onClick={() => act('mute')}
            title={micEnabled ? 'Выключить микрофон участника' : 'Микрофон уже выключен'}
          >
            <MicOff className="h-4 w-4" />
          </Button>
          <Button
            variant="ghost"
            size="icon"
            disabled={busy}
            onClick={() => act('remove')}
            title="Удалить участника"
            className="text-destructive hover:text-destructive"
          >
            <UserX className="h-4 w-4" />
          </Button>
        </>
      )}
    </li>
  )
}

/** RecordingControl shows the live recording state. Recording auto-starts with
 *  the call, so the host only ever needs to stop it — there is no start
 *  button. */
function RecordingControl({ hostToken }: { hostToken: string }) {
  const [active, setActive] = useState<RecordingSession | null>(null)
  const [disabled, setDisabled] = useState(false)
  const [busy, setBusy] = useState(false)

  const refresh = useCallback(async () => {
    try {
      const session = await api.host.activeRecording(hostToken)
      setActive(session ?? null)
    } catch (err) {
      if (err instanceof ApiError && err.status === 501) {
        setDisabled(true)
      }
    }
  }, [hostToken])

  useEffect(() => {
    void refresh()
    const timer = setInterval(() => void refresh(), POLL_MS)
    return () => clearInterval(timer)
  }, [refresh])

  async function stop() {
    if (busy) return
    setBusy(true)
    try {
      await api.host.stopRecording(hostToken)
      toast.success('Запись остановлена')
      setActive(null)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось остановить запись')
      void refresh()
    } finally {
      setBusy(false)
    }
  }

  if (disabled) {
    return (
      <div className="border-b border-border px-4 py-3">
        <p className="text-xs text-muted-foreground">
          Запись не настроена на сервере.
        </p>
      </div>
    )
  }

  return (
    <div className="flex items-center justify-between gap-3 border-b border-border px-4 py-3">
      <div className="flex items-center gap-2 text-sm">
        <Circle
          className={`h-2.5 w-2.5 ${active ? 'animate-pulse fill-destructive text-destructive' : 'text-muted-foreground'}`}
        />
        {active ? 'Идёт запись…' : 'Запись не ведётся'}
      </div>
      {active ? (
        <Button variant="destructive" size="sm" disabled={busy} onClick={stop}>
          {busy ? <Spinner /> : null}
          Остановить
        </Button>
      ) : null}
    </div>
  )
}

/** LobbySection lists the guests waiting in the lobby and lets the host admit
 *  or deny them. The polling, arrival chime and admit/deny calls all live in
 *  the always-mounted useLobby hook — this is only its renderer, and it stays
 *  hidden until someone is actually waiting. */
function LobbySection({ lobby }: { lobby: Lobby }) {
  const { requests, pending, decide } = lobby

  if (requests.length === 0) return null

  return (
    <div className="border-b border-border">
      <p className="px-4 pb-1 pt-3 text-xs font-medium uppercase tracking-wide text-muted-foreground">
        Зал ожидания ({requests.length})
      </p>
      <ul className="flex flex-col pb-2">
        {requests.map((request) => {
          const busy = Boolean(pending[request.id])
          return (
            <li key={request.id} className="flex items-center gap-2 px-4 py-2">
              <p className="min-w-0 flex-1 truncate text-sm">{request.displayName}</p>
              <Button
                variant="ghost"
                size="icon"
                disabled={busy}
                onClick={() => decide(request, true)}
                title="Впустить"
              >
                {busy ? <Spinner /> : <Check className="h-4 w-4" />}
              </Button>
              <Button
                variant="ghost"
                size="icon"
                disabled={busy}
                onClick={() => decide(request, false)}
                title="Отклонить"
                className="text-destructive hover:text-destructive"
              >
                <X className="h-4 w-4" />
              </Button>
            </li>
          )
        })}
      </ul>
    </div>
  )
}
