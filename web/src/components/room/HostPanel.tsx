import { useCallback, useEffect, useState } from 'react'
import { useParticipants } from '@livekit/components-react'
import type { Participant } from 'livekit-client'
import { Check, Circle, MicOff, UserX, X } from 'lucide-react'
import { toast } from 'sonner'
import { api, ApiError } from '@/lib/api'
import type { LobbyRequest, RecordingSession } from '@/lib/types'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'

const POLL_MS = 5000

interface Props {
  roomId: string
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

export function HostPanel({ roomId, open, onClose }: Props) {
  const participants = useParticipants()

  if (!open) return null

  return (
    <aside className="flex w-80 shrink-0 flex-col border-l border-border bg-card">
      <div className="flex items-center justify-between border-b border-border px-4 py-3">
        <h2 className="text-sm font-semibold">Host controls</h2>
        <Button variant="ghost" size="icon" onClick={onClose} title="Close">
          <X className="h-4 w-4" />
        </Button>
      </div>

      <RecordingControl roomId={roomId} />
      <LobbySection roomId={roomId} />

      <div className="flex-1 overflow-y-auto">
        <p className="px-4 pb-1 pt-3 text-xs font-medium uppercase tracking-wide text-muted-foreground">
          Participants ({participants.length})
        </p>
        <ul className="flex flex-col">
          {participants.map((p) => (
            <ParticipantRow key={p.sid} roomId={roomId} participant={p} />
          ))}
        </ul>
      </div>
    </aside>
  )
}

function ParticipantRow({ roomId, participant }: { roomId: string; participant: Participant }) {
  const [busy, setBusy] = useState(false)
  const name = participant.name || participant.identity
  const isHost = participantIsHost(participant)

  async function act(kind: 'mute' | 'remove') {
    if (busy) return
    setBusy(true)
    try {
      if (kind === 'mute') {
        await api.muteParticipant(roomId, participant.identity)
        toast.success(`Muted ${name}`)
      } else {
        await api.removeParticipant(roomId, participant.identity)
        toast.success(`Removed ${name}`)
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Action failed')
    } finally {
      setBusy(false)
    }
  }

  return (
    <li className="flex items-center gap-2 px-4 py-2 hover:bg-secondary/50">
      <div className="min-w-0 flex-1">
        <p className="truncate text-sm">
          {name}
          {participant.isLocal ? ' (you)' : ''}
        </p>
        {isHost ? (
          <Badge variant="outline" className="mt-0.5">
            host
          </Badge>
        ) : null}
      </div>
      {participant.isLocal ? null : (
        <>
          <Button
            variant="ghost"
            size="icon"
            disabled={busy}
            onClick={() => act('mute')}
            title="Mute participant"
          >
            <MicOff className="h-4 w-4" />
          </Button>
          <Button
            variant="ghost"
            size="icon"
            disabled={busy}
            onClick={() => act('remove')}
            title="Remove participant"
            className="text-destructive hover:text-destructive"
          >
            <UserX className="h-4 w-4" />
          </Button>
        </>
      )}
    </li>
  )
}

function RecordingControl({ roomId }: { roomId: string }) {
  const [active, setActive] = useState<RecordingSession | null>(null)
  const [disabled, setDisabled] = useState(false)
  const [busy, setBusy] = useState(false)

  const refresh = useCallback(async () => {
    try {
      const session = await api.activeRecording(roomId)
      setActive(session ?? null)
    } catch (err) {
      if (err instanceof ApiError && err.status === 501) {
        setDisabled(true)
      }
    }
  }, [roomId])

  useEffect(() => {
    void refresh()
    const timer = setInterval(() => void refresh(), POLL_MS)
    return () => clearInterval(timer)
  }, [refresh])

  async function toggle() {
    if (busy) return
    setBusy(true)
    try {
      if (active) {
        await api.stopRecording(roomId)
        toast.success('Recording stopped')
        setActive(null)
      } else {
        const session = await api.startRecording(roomId)
        toast.success('Recording started')
        setActive(session)
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Recording action failed')
      void refresh()
    } finally {
      setBusy(false)
    }
  }

  if (disabled) {
    return (
      <div className="border-b border-border px-4 py-3">
        <p className="text-xs text-muted-foreground">
          Recording is not configured on the server.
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
        {active ? 'Recording' : 'Not recording'}
      </div>
      <Button
        variant={active ? 'destructive' : 'default'}
        size="sm"
        disabled={busy}
        onClick={toggle}
      >
        {busy ? <Spinner /> : null}
        {active ? 'Stop' : 'Start'}
      </Button>
    </div>
  )
}

/** LobbySection lets the host admit or deny waiting guests without leaving the
 *  call. It stays hidden until someone is actually waiting. */
function LobbySection({ roomId }: { roomId: string }) {
  const [requests, setRequests] = useState<LobbyRequest[]>([])
  const [pending, setPending] = useState<Record<string, boolean>>({})

  const refresh = useCallback(async () => {
    try {
      setRequests(await api.listLobby(roomId))
    } catch {
      /* transient — the next poll retries */
    }
  }, [roomId])

  useEffect(() => {
    void refresh()
    const timer = setInterval(() => void refresh(), POLL_MS)
    return () => clearInterval(timer)
  }, [refresh])

  async function decide(request: LobbyRequest, admit: boolean) {
    if (pending[request.id]) return
    setPending((p) => ({ ...p, [request.id]: true }))
    try {
      if (admit) {
        await api.admitLobby(roomId, request.id)
        toast.success(`Admitted ${request.displayName}`)
      } else {
        await api.denyLobby(roomId, request.id)
        toast.success(`Denied ${request.displayName}`)
      }
      setRequests((prev) => prev.filter((r) => r.id !== request.id))
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Action failed')
    } finally {
      setPending((p) => {
        const next = { ...p }
        delete next[request.id]
        return next
      })
    }
  }

  if (requests.length === 0) return null

  return (
    <div className="border-b border-border">
      <p className="px-4 pb-1 pt-3 text-xs font-medium uppercase tracking-wide text-muted-foreground">
        Waiting room ({requests.length})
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
                title="Admit"
              >
                {busy ? <Spinner /> : <Check className="h-4 w-4" />}
              </Button>
              <Button
                variant="ghost"
                size="icon"
                disabled={busy}
                onClick={() => decide(request, false)}
                title="Deny"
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
