import { useCallback, useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import {
  CalendarClock,
  Infinity as InfinityIcon,
  Link2,
  Lock,
  LogIn,
  Plus,
  RotateCcw,
  Trash2,
  Users,
} from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import type { Room } from '@/lib/types'
import { cn, formatDateTime } from '@/lib/utils'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { PageSpinner } from '@/components/ui/spinner'
import { CreateRoomDialog } from '@/components/admin/CreateRoomDialog'

export function RoomsListPage() {
  const navigate = useNavigate()
  const [rooms, setRooms] = useState<Room[]>([])
  const [loading, setLoading] = useState(true)
  const [createOpen, setCreateOpen] = useState(false)

  const load = useCallback(async () => {
    try {
      setRooms(await api.listRooms())
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to load rooms')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  function joinAsHost(room: Room) {
    navigate(`/r/${room.slug}?host=${room.id}`)
  }

  async function copyGuestLink(room: Room) {
    const url = `${window.location.origin}/r/${room.slug}`
    try {
      await navigator.clipboard.writeText(url)
      toast.success('Guest link copied')
    } catch {
      toast.message('Guest link', { description: url })
    }
  }

  async function archive(room: Room) {
    if (!confirm(`Archive "${room.name}"? Guests will no longer be able to join.`)) return
    try {
      const updated = await api.archiveRoom(room.id)
      setRooms((prev) => prev.map((r) => (r.id === updated.id ? updated : r)))
      toast.success('Room archived')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to archive room')
    }
  }

  async function reactivate(room: Room) {
    try {
      const updated = await api.reactivateRoom(room.id)
      setRooms((prev) => prev.map((r) => (r.id === updated.id ? updated : r)))
      toast.success('Room reactivated')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to reactivate room')
    }
  }

  const activeRooms = rooms.filter((r) => r.status === 'active')
  const archivedRooms = rooms.filter((r) => r.status === 'archived')

  return (
    <div className="mx-auto max-w-5xl px-8 py-10">
      <header className="mb-8 flex items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Rooms</h1>
          <p className="text-sm text-muted-foreground">
            Create conferences and permanent rooms, then share or join them.
          </p>
        </div>
        <Button onClick={() => setCreateOpen(true)}>
          <Plus className="h-4 w-4" />
          New room
        </Button>
      </header>

      {loading ? (
        <PageSpinner label="Loading rooms…" />
      ) : rooms.length === 0 ? (
        <EmptyState onCreate={() => setCreateOpen(true)} />
      ) : (
        <div className="flex flex-col gap-8">
          <RoomGrid
            rooms={activeRooms}
            onOpen={(room) => navigate(`/rooms/${room.id}`)}
            onJoin={joinAsHost}
            onCopy={copyGuestLink}
            onArchive={archive}
            onReactivate={reactivate}
          />
          {archivedRooms.length > 0 ? (
            <section>
              <h2 className="mb-3 text-sm font-medium text-muted-foreground">Archived</h2>
              <RoomGrid
                rooms={archivedRooms}
                onOpen={(room) => navigate(`/rooms/${room.id}`)}
                onJoin={joinAsHost}
                onCopy={copyGuestLink}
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
  onOpen: (room: Room) => void
  onJoin: (room: Room) => void
  onCopy: (room: Room) => void
  onArchive: (room: Room) => void
  onReactivate: (room: Room) => void
}

function RoomGrid({ rooms, onOpen, onJoin, onCopy, onArchive, onReactivate }: RoomGridProps) {
  if (rooms.length === 0) return null
  return (
    <div className="grid gap-4 sm:grid-cols-2">
      {rooms.map((room) => (
        <RoomCard
          key={room.id}
          room={room}
          onOpen={onOpen}
          onJoin={onJoin}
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
  onOpen,
  onJoin,
  onCopy,
  onArchive,
  onReactivate,
}: {
  room: Room
  onOpen: (room: Room) => void
  onJoin: (room: Room) => void
  onCopy: (room: Room) => void
  onArchive: (room: Room) => void
  onReactivate: (room: Room) => void
}) {
  const archived = room.status === 'archived'
  const TypeIcon = room.type === 'permanent' ? InfinityIcon : CalendarClock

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
        <div className="flex items-start justify-between gap-3">
          <CardTitle className="truncate">{room.name}</CardTitle>
          <Badge variant={room.type === 'permanent' ? 'default' : 'secondary'}>
            <TypeIcon className="h-3 w-3" />
            {room.type}
          </Badge>
        </div>
        <p className="line-clamp-2 min-h-[2.5rem] text-sm text-muted-foreground">
          {room.description || 'No description.'}
        </p>
      </CardHeader>
      <CardContent className="text-xs text-muted-foreground">
        <p>Created {formatDateTime(room.createdAt)}</p>
        <p className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1">
          <span>
            <span className="font-mono text-foreground">/r/{room.slug}</span>
          </span>
          <span className="inline-flex items-center gap-1">
            <Users className="h-3 w-3" /> {room.maxParticipants}
          </span>
          {room.password ? (
            <span className="inline-flex items-center gap-1">
              <Lock className="h-3 w-3" /> password
            </span>
          ) : null}
          {room.waitingRoom ? <span>waiting room</span> : null}
        </p>
      </CardContent>
      <CardFooter className="flex-wrap">
        <Button size="sm" onClick={action(() => onJoin(room))} disabled={archived}>
          <LogIn className="h-3.5 w-3.5" />
          Join as host
        </Button>
        <Button
          size="sm"
          variant="outline"
          onClick={action(() => onCopy(room))}
          disabled={archived}
        >
          <Link2 className="h-3.5 w-3.5" />
          Guest link
        </Button>
        {archived ? (
          <Button
            size="sm"
            variant="ghost"
            className="ml-auto"
            onClick={action(() => onReactivate(room))}
            title="Reactivate room"
          >
            <RotateCcw className="h-3.5 w-3.5" />
          </Button>
        ) : (
          <Button
            size="sm"
            variant="ghost"
            className="ml-auto text-destructive hover:text-destructive"
            onClick={action(() => onArchive(room))}
            title="Archive room"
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
      <p className="text-muted-foreground">No rooms yet. Create your first one.</p>
      <Button onClick={onCreate}>
        <Plus className="h-4 w-4" />
        New room
      </Button>
    </div>
  )
}
