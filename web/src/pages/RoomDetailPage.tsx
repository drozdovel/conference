import { useCallback, useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { ArrowLeft } from 'lucide-react'
import { toast } from 'sonner'
import { api, ApiError } from '@/lib/api'
import type { Room, User } from '@/lib/types'
import { ROOM_STATUS_LABELS } from '@/lib/labels'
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
  const [users, setUsers] = useState<User[]>([])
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
          toast.error(err instanceof Error ? err.message : 'Не удалось загрузить комнату')
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [roomId])

  // The company roster backs the owner label and the private-session selector.
  useEffect(() => {
    let cancelled = false
    api
      .listUsers()
      .then((list) => {
        if (!cancelled) setUsers(list)
      })
      .catch(() => {
        if (!cancelled) setUsers([])
      })
    return () => {
      cancelled = true
    }
  }, [])

  const onArchived = useCallback(
    (updated: Room) => {
      setRoom(updated)
      if (updated.status === 'archived') {
        toast.success('Комната архивирована')
        navigate('/rooms')
      }
    },
    [navigate],
  )

  if (loading) return <PageSpinner label="Загрузка комнаты…" />

  if (notFound || !room) {
    return (
      <div className="px-8 py-10">
        <BackLink />
        <p className="py-20 text-center text-sm text-muted-foreground">
          Такой комнаты не существует.
        </p>
      </div>
    )
  }

  const owner = users.find((u) => u.id === room.ownerId)

  return (
    <div className="px-8 py-10">
      <BackLink />

      <header className="mb-8 mt-4 flex items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">{room.name}</h1>
          <p className="mt-1 font-mono text-sm text-muted-foreground">/r/{room.slug}</p>
          {owner ? (
            <p className="mt-0.5 text-sm text-muted-foreground">Создал: {owner.name}</p>
          ) : null}
        </div>
        <div className="flex shrink-0 flex-wrap items-center justify-end gap-2">
          {room.privateSessions ? <Badge variant="outline">Приватная</Badge> : null}
          <Badge variant={room.status === 'active' ? 'default' : 'secondary'}>
            {ROOM_STATUS_LABELS[room.status]}
          </Badge>
        </div>
      </header>

      <div className="flex flex-col gap-10">
        <RoomSettingsForm room={room} users={users} onUpdated={setRoom} onArchived={onArchived} />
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
      Комнаты
    </Link>
  )
}
