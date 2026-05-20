import { useCallback, useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { ArrowLeft } from 'lucide-react'
import { toast } from 'sonner'
import { api, ApiError } from '@/lib/api'
import type { Room } from '@/lib/types'
import { Badge } from '@/components/ui/badge'
import { PageSpinner } from '@/components/ui/spinner'
import { RoomSettingsForm } from '@/components/room-detail/RoomSettingsForm'
import { LobbyPanel } from '@/components/room-detail/LobbyPanel'
import { SessionsTable } from '@/components/room-detail/SessionsTable'

/** RoomDetailPage is a room's management page: its settings, its waiting-room
 *  queue and its meeting history. */
export function RoomDetailPage() {
  const { roomId = '' } = useParams()
  const navigate = useNavigate()
  const [room, setRoom] = useState<Room | null>(null)
  const [loading, setLoading] = useState(true)
  const [notFound, setNotFound] = useState(false)

  useEffect(() => {
    let cancelled = false
    setLoading(true)
    api
      .getRoom(roomId)
      .then((r) => {
        if (!cancelled) setRoom(r)
      })
      .catch((err) => {
        if (cancelled) return
        if (err instanceof ApiError && err.status === 404) {
          setNotFound(true)
        } else {
          toast.error(err instanceof Error ? err.message : 'Failed to load room')
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [roomId])

  const onArchived = useCallback(
    (updated: Room) => {
      setRoom(updated)
      if (updated.status === 'archived') {
        toast.success('Room archived')
        navigate('/rooms')
      }
    },
    [navigate],
  )

  if (loading) return <PageSpinner label="Loading room…" />

  if (notFound || !room) {
    return (
      <div className="mx-auto max-w-3xl px-8 py-10">
        <BackLink />
        <p className="py-20 text-center text-sm text-muted-foreground">
          This room does not exist.
        </p>
      </div>
    )
  }

  return (
    <div className="mx-auto max-w-3xl px-8 py-10">
      <BackLink />

      <header className="mb-8 mt-4 flex items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">{room.name}</h1>
          <p className="mt-1 font-mono text-sm text-muted-foreground">/r/{room.slug}</p>
        </div>
        <Badge variant={room.status === 'active' ? 'default' : 'secondary'}>{room.status}</Badge>
      </header>

      <div className="flex flex-col gap-10">
        <RoomSettingsForm room={room} onUpdated={setRoom} onArchived={onArchived} />
        {room.waitingRoom ? <LobbyPanel roomId={room.id} /> : null}
        <SessionsTable roomId={room.id} />
      </div>
    </div>
  )
}

function BackLink() {
  return (
    <Link
      to="/rooms"
      className="inline-flex items-center gap-1.5 text-sm text-muted-foreground transition-colors hover:text-foreground"
    >
      <ArrowLeft className="h-4 w-4" />
      Rooms
    </Link>
  )
}
