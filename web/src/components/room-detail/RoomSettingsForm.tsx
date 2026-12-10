import { useState } from 'react'
import { ChevronDown, RotateCcw, Save, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import { api, ApiError } from '@/lib/api'
import type { Room, User } from '@/lib/types'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Separator } from '@/components/ui/separator'
import { Spinner } from '@/components/ui/spinner'
import { Textarea } from '@/components/ui/textarea'
import {
  RoomAccessFields,
  roomAccessInvalid,
  type RoomAccess,
} from '@/components/admin/RoomAccessFields'

interface Props {
  room: Room
  /** users is the company roster, for the private-session access list. */
  users: User[]
  onUpdated: (room: Room) => void
  onArchived: (room: Room) => void
}

/** roomAccessOf reads a room's join and privacy settings into the editable
 *  shape used by RoomAccessFields. */
function roomAccessOf(room: Room): RoomAccess {
  return {
    password: '',
    hasStoredPassword: room.requiresPassword,
    waitingRoom: room.waitingRoom,
    privateSessions: room.privateSessions,
    memberIds: room.memberIds ?? [],
  }
}

/** sameIds compares two id lists as sets — order does not matter. */
function sameIds(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false
  const set = new Set(a)
  return b.every((id) => set.has(id))
}

/** RoomSettingsForm edits a room's name, link slug, capacity, password, waiting
 *  room and session privacy, and archives or reactivates it. It is collapsed by
 *  default so the room page leads with its waiting room and meeting history. */
export function RoomSettingsForm({ room, users, onUpdated, onArchived }: Props) {
  const [expanded, setExpanded] = useState(false)
  const [name, setName] = useState(room.name)
  const [description, setDescription] = useState(room.description)
  const [slug, setSlug] = useState(room.slug)
  const [access, setAccess] = useState<RoomAccess>(roomAccessOf(room))
  const [maxParticipants, setMaxParticipants] = useState(room.maxParticipants)
  const [slugError, setSlugError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [archiving, setArchiving] = useState(false)

  const archived = room.status === 'archived'
  const accessInvalid = roomAccessInvalid(access)
  const dirty =
    name !== room.name ||
    description !== room.description ||
    slug !== room.slug ||
    access.password.trim() !== '' ||
    access.waitingRoom !== room.waitingRoom ||
    access.privateSessions !== room.privateSessions ||
    !sameIds(access.memberIds, room.memberIds ?? []) ||
    maxParticipants !== room.maxParticipants

  async function save(e: React.FormEvent) {
    e.preventDefault()
    if (busy || !dirty || !name.trim() || accessInvalid) return
    setBusy(true)
    setSlugError(null)
    try {
      const updated = await api.updateRoom(room.id, {
        name: name.trim(),
        description: description.trim(),
        slug: slug.trim(),
        ...(!access.waitingRoom ? { password: '' } : access.password.trim() ? { password: access.password } : {}),
        waitingRoom: access.waitingRoom,
        privateSessions: access.privateSessions,
        memberIds: access.memberIds,
        maxParticipants,
      })
      onUpdated(updated)
      setSlug(updated.slug)
      setAccess(roomAccessOf(updated))
      toast.success('Настройки комнаты сохранены')
    } catch (err) {
      if (err instanceof ApiError && (err.status === 409 || err.status === 400)) {
        setSlugError(err.message)
      }
      toast.error(err instanceof Error ? err.message : 'Не удалось сохранить комнату')
    } finally {
      setBusy(false)
    }
  }

  async function toggleArchive() {
    const next = archived ? 'reactivate' : 'archive'
    if (
      next === 'archive' &&
      !confirm(`Архивировать «${room.name}»? Гости больше не смогут присоединиться.`)
    ) {
      return
    }
    setArchiving(true)
    try {
      const updated = archived
        ? await api.reactivateRoom(room.id)
        : await api.archiveRoom(room.id)
      onArchived(updated)
      if (archived) {
        onUpdated(updated)
        toast.success('Комната восстановлена')
      }
    } catch (err) {
      toast.error(
        err instanceof Error
          ? err.message
          : next === 'archive'
            ? 'Не удалось архивировать комнату'
            : 'Не удалось восстановить комнату',
      )
    } finally {
      setArchiving(false)
    }
  }

  return (
    <Card>
      <button
        type="button"
        onClick={() => setExpanded((v) => !v)}
        className="flex w-full items-center justify-between gap-2 p-5 text-left"
        aria-expanded={expanded}
      >
        <span className="font-semibold leading-tight tracking-tight">Настройки</span>
        <ChevronDown
          className={cn(
            'h-4 w-4 shrink-0 text-muted-foreground transition-transform',
            expanded && 'rotate-180',
          )}
        />
      </button>

      {expanded ? (
        <div className="border-t border-border p-5">
          <form className="flex flex-col gap-5" onSubmit={save}>
            <div className="flex flex-col gap-2">
              <Label htmlFor="room-name">Название</Label>
              <Input
                id="room-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                maxLength={120}
              />
            </div>

            <div className="flex flex-col gap-2">
              <Label htmlFor="room-desc">Описание</Label>
              <Textarea
                id="room-desc"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
                maxLength={2000}
              />
            </div>

            <div className="flex flex-col gap-2">
              <Label htmlFor="room-slug">Ссылка для входа</Label>
              <div className="flex items-center gap-1.5">
                <span className="shrink-0 font-mono text-sm text-muted-foreground">/r/</span>
                <Input
                  id="room-slug"
                  value={slug}
                  onChange={(e) => {
                    setSlug(e.target.value)
                    setSlugError(null)
                  }}
                  placeholder="alexey-personal"
                  className="font-mono"
                />
              </div>
              {slugError ? (
                <p className="text-xs text-destructive">{slugError}</p>
              ) : (
                <p className="text-xs text-muted-foreground">
                  3–40 строчных букв, цифр и дефисов. При изменении старые ссылки перестанут работать.
                </p>
              )}
            </div>

            <div className="flex flex-col gap-2">
              <Label htmlFor="room-max">Макс. участников</Label>
              <Input
                id="room-max"
                type="number"
                min={2}
                max={500}
                value={maxParticipants}
                onChange={(e) => setMaxParticipants(Number(e.target.value))}
                className="w-32"
              />
            </div>

            <Separator />

            <RoomAccessFields
              value={access}
              onChange={setAccess}
              users={users}
              ownerId={room.ownerId}
            />

            <div className="flex justify-end">
              <Button type="submit" disabled={busy || !dirty || !name.trim() || accessInvalid}>
                {busy ? <Spinner /> : <Save className="h-4 w-4" />}
                Сохранить изменения
              </Button>
            </div>
          </form>

          <Separator className="my-5" />

          <div className="flex items-center justify-between gap-4">
            <p className="text-sm text-muted-foreground">
              {archived
                ? 'Эта комната в архиве — гости не могут присоединиться.'
                : 'Архивирование закрывает вход, но сохраняет комнату и её историю.'}
            </p>
            <Button
              type="button"
              variant={archived ? 'outline' : 'destructive'}
              disabled={archiving}
              onClick={toggleArchive}
            >
              {archiving ? (
                <Spinner />
              ) : archived ? (
                <RotateCcw className="h-4 w-4" />
              ) : (
                <Trash2 className="h-4 w-4" />
              )}
              {archived ? 'Восстановить' : 'Архивировать'}
            </Button>
          </div>
        </div>
      ) : null}
    </Card>
  )
}
