import { useCallback, useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import {
  ExternalLink,
  Link2,
  Lock,
  Plus,
  RotateCcw,
  Shield,
  Trash2,
  Users,
} from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import type { Room, User } from '@/lib/types'
import { cn, formatDateTime } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { PageSpinner } from '@/components/ui/spinner'
import { CreateRoomDialog } from '@/components/admin/CreateRoomDialog'

export function RoomsListPage() {
  const navigate = useNavigate()
  const [rooms, setRooms] = useState<Room[]>([])
  const [users, setUsers] = useState<User[]>([])
  const [loading, setLoading] = useState(true)
  const [createOpen, setCreateOpen] = useState(false)

  const load = useCallback(async () => {
    try {
      setRooms(await api.listRooms())
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось загрузить комнаты')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  // The company roster names each room's owner on its card.
  useEffect(() => {
    api
      .listUsers()
      .then(setUsers)
      .catch(() => setUsers([]))
  }, [])

  const ownerName = useCallback(
    (room: Room) => users.find((u) => u.id === room.ownerId)?.name,
    [users],
  )

  // Every room has a single entry link; open it in a new tab so the rooms
  // list stays put behind it. On the pre-join screen the room's password
  // decides host vs. guest.
  function openRoom(room: Room) {
    window.open(`/r/${room.slug}`, '_blank', 'noopener')
  }

  async function copyLink(room: Room) {
    const url = `${window.location.origin}/r/${room.slug}`
    try {
      await navigator.clipboard.writeText(url)
      toast.success('Ссылка скопирована')
    } catch {
      toast.message('Ссылка на комнату', { description: url })
    }
  }

  async function archive(room: Room) {
    if (!confirm(`Архивировать «${room.name}»? Гости больше не смогут присоединиться.`)) return
    try {
      const updated = await api.archiveRoom(room.id)
      setRooms((prev) => prev.map((r) => (r.id === updated.id ? updated : r)))
      toast.success('Комната архивирована')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось архивировать комнату')
    }
  }

  async function reactivate(room: Room) {
    try {
      const updated = await api.reactivateRoom(room.id)
      setRooms((prev) => prev.map((r) => (r.id === updated.id ? updated : r)))
      toast.success('Комната восстановлена')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось восстановить комнату')
    }
  }

  const activeRooms = rooms.filter((r) => r.status === 'active')
  const archivedRooms = rooms.filter((r) => r.status === 'archived')

  return (
    <div className="mx-auto max-w-5xl px-8 py-10">
      <header className="mb-8 flex items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Комнаты</h1>
          <p className="text-sm text-muted-foreground">
            Создавайте конференции и постоянные комнаты, затем делитесь ими или присоединяйтесь.
          </p>
        </div>
        <Button onClick={() => setCreateOpen(true)}>
          <Plus className="h-4 w-4" />
          Новая комната
        </Button>
      </header>

      {loading ? (
        <PageSpinner label="Загрузка комнат…" />
      ) : rooms.length === 0 ? (
        <EmptyState onCreate={() => setCreateOpen(true)} />
      ) : (
        <div className="flex flex-col gap-8">
          <RoomGrid
            rooms={activeRooms}
            ownerName={ownerName}
            onOpen={(room) => navigate(`/rooms/${room.id}`)}
            onEnter={openRoom}
            onCopy={copyLink}
            onArchive={archive}
            onReactivate={reactivate}
          />
          {archivedRooms.length > 0 ? (
            <section>
              <h2 className="mb-3 text-sm font-medium text-muted-foreground">В архиве</h2>
              <RoomGrid
                rooms={archivedRooms}
                ownerName={ownerName}
                onOpen={(room) => navigate(`/rooms/${room.id}`)}
                onEnter={openRoom}
                onCopy={copyLink}
                onArchive={archive}
                onReactivate={reactivate}
              />
            </section>
          ) : null}
        </div>
      )}

      <CreateRoomDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={(room) => setRooms((prev) => [room, ...prev])}
      />
    </div>
  )
}

interface RoomGridProps {
  rooms: Room[]
  ownerName: (room: Room) => string | undefined
  onOpen: (room: Room) => void
  onEnter: (room: Room) => void
  onCopy: (room: Room) => void
  onArchive: (room: Room) => void
  onReactivate: (room: Room) => void
}

function RoomGrid({ rooms, ownerName, onOpen, onEnter, onCopy, onArchive, onReactivate }: RoomGridProps) {
  if (rooms.length === 0) return null
  return (
    <div className="grid gap-4 sm:grid-cols-2">
      {rooms.map((room) => (
        <RoomCard
          key={room.id}
          room={room}
          ownerName={ownerName(room)}
          onOpen={onOpen}
          onEnter={onEnter}
          onCopy={onCopy}
          onArchive={onArchive}
          onReactivate={onReactivate}
        />
      ))}
    </div>
  )
}

function RoomCard({
  room,
  ownerName,
  onOpen,
  onEnter,
  onCopy,
  onArchive,
  onReactivate,
}: {
  room: Room
  ownerName?: string
  onOpen: (room: Room) => void
  onEnter: (room: Room) => void
  onCopy: (room: Room) => void
  onArchive: (room: Room) => void
  onReactivate: (room: Room) => void
}) {
  const archived = room.status === 'archived'

  // Footer buttons live inside the clickable card, so they stop propagation
  // to avoid also navigating to the detail page.
  function action(fn: () => void) {
    return (e: React.MouseEvent) => {
      e.stopPropagation()
      fn()
    }
  }

  return (
    <Card
      onClick={() => onOpen(room)}
      className={cn(
        'cursor-pointer transition-colors hover:border-muted-foreground/40',
        archived && 'opacity-60',
      )}
    >
      <CardHeader>
        <CardTitle className="truncate">{room.name}</CardTitle>
        <p className="line-clamp-2 min-h-[2.5rem] text-sm text-muted-foreground">
          {room.description || 'Без описания.'}
        </p>
      </CardHeader>
      <CardContent className="text-xs text-muted-foreground">
        <p>
          Создана {formatDateTime(room.createdAt)}
          {ownerName ? ` · ${ownerName}` : ''}
        </p>
        <p className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1">
          <span>
            <span className="font-mono text-foreground">/r/{room.slug}</span>
          </span>
          <span className="inline-flex items-center gap-1">
            <Users className="h-3 w-3" /> {room.maxParticipants}
          </span>
          {room.requiresPassword ? (
            <span className="inline-flex items-center gap-1">
              <Lock className="h-3 w-3" /> пароль
            </span>
          ) : null}
          {room.waitingRoom ? <span>зал ожидания</span> : null}
          {room.privateSessions ? (
            <span className="inline-flex items-center gap-1">
              <Shield className="h-3 w-3" /> приватная
            </span>
          ) : null}
        </p>
      </CardContent>
      <CardFooter className="flex-wrap">
        <Button size="sm" onClick={action(() => onEnter(room))} disabled={archived}>
          <ExternalLink className="h-3.5 w-3.5" />
          Открыть
        </Button>
        <Button
          size="sm"
          variant="outline"
          onClick={action(() => onCopy(room))}
          disabled={archived}
        >
          <Link2 className="h-3.5 w-3.5" />
          Скопировать ссылку
        </Button>
        {archived ? (
          <Button
            size="sm"
            variant="ghost"
            className="ml-auto"
            onClick={action(() => onReactivate(room))}
            title="Восстановить комнату"
          >
            <RotateCcw className="h-3.5 w-3.5" />
          </Button>
        ) : (
          <Button
            size="sm"
            variant="ghost"
            className="ml-auto text-destructive hover:text-destructive"
            onClick={action(() => onArchive(room))}
            title="Архивировать комнату"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        )}
      </CardFooter>
    </Card>
  )
}

function EmptyState({ onCreate }: { onCreate: () => void }) {
  return (
    <div className="flex flex-col items-center gap-4 rounded-xl border border-dashed border-border py-20 text-center">
      <p className="text-muted-foreground">Пока нет комнат. Создайте первую.</p>
      <Button onClick={onCreate}>
        <Plus className="h-4 w-4" />
        Новая комната
      </Button>
    </div>
  )
}
