import { useState } from 'react'
import { ChevronDown, Copy, Eye, EyeOff, RotateCcw, Save, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import { api, ApiError } from '@/lib/api'
import type { Room } from '@/lib/types'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Separator } from '@/components/ui/separator'
import { Spinner } from '@/components/ui/spinner'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'

interface Props {
  room: Room
  onUpdated: (room: Room) => void
  onArchived: (room: Room) => void
}

/** RoomSettingsForm edits a room's name, link slug, password, waiting room and
 *  capacity, and archives or reactivates it. It is collapsed by default so the
 *  room page leads with its waiting room and meeting history. */
export function RoomSettingsForm({ room, onUpdated, onArchived }: Props) {
  const [expanded, setExpanded] = useState(false)
  const [name, setName] = useState(room.name)
  const [description, setDescription] = useState(room.description)
  const [slug, setSlug] = useState(room.slug)
  const [password, setPassword] = useState(room.password)
  const [waitingRoom, setWaitingRoom] = useState(room.waitingRoom)
  const [maxParticipants, setMaxParticipants] = useState(room.maxParticipants)
  const [showPassword, setShowPassword] = useState(false)
  const [slugError, setSlugError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [archiving, setArchiving] = useState(false)

  const archived = room.status === 'archived'
  const dirty =
    name !== room.name ||
    description !== room.description ||
    slug !== room.slug ||
    password !== room.password ||
    waitingRoom !== room.waitingRoom ||
    maxParticipants !== room.maxParticipants

  async function save(e: React.FormEvent) {
    e.preventDefault()
    if (busy || !dirty || !name.trim()) return
    setBusy(true)
    setSlugError(null)
    try {
      const updated = await api.updateRoom(room.id, {
        name: name.trim(),
        description: description.trim(),
        slug: slug.trim(),
        password,
        waitingRoom,
        maxParticipants,
      })
      onUpdated(updated)
      setSlug(updated.slug)
      toast.success('Настройки комнаты сохранены')
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        setSlugError(err.message)
      } else if (err instanceof ApiError && err.status === 400) {
        setSlugError(err.message)
      }
      toast.error(err instanceof Error ? err.message : 'Не удалось сохранить комнату')
    } finally {
      setBusy(false)
    }
  }

  async function copyPassword() {
    try {
      await navigator.clipboard.writeText(password)
      toast.success('Пароль скопирован')
    } catch {
      toast.message('Пароль комнаты', { description: password })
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
              <Label htmlFor="room-password">Пароль</Label>
              <div className="flex items-center gap-1.5">
                <Input
                  id="room-password"
                  type={showPassword ? 'text' : 'password'}
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder="Без пароля — войти сможет любой по ссылке"
                  maxLength={100}
                />
                <Button
                  type="button"
                  variant="outline"
                  size="icon"
                  onClick={() => setShowPassword((v) => !v)}
                  title={showPassword ? 'Скрыть пароль' : 'Показать пароль'}
                >
                  {showPassword ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="icon"
                  onClick={copyPassword}
                  disabled={!password}
                  title="Скопировать пароль"
                >
                  <Copy className="h-4 w-4" />
                </Button>
              </div>
              <p className="text-xs text-muted-foreground">
                Каждый, кто введёт этот пароль, входит как ведущий. Гости, оставившие
                поле пустым, ждут в зале ожидания, пока ведущий не впустит их.
              </p>
            </div>

            <div className="flex items-center justify-between gap-4">
              <div>
                <Label htmlFor="room-waiting">Зал ожидания</Label>
                <p className="text-xs text-muted-foreground">
                  Гости ждут в зале ожидания, пока вы не впустите их.
                </p>
              </div>
              <Switch id="room-waiting" checked={waitingRoom} onCheckedChange={setWaitingRoom} />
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

            <div className="flex justify-end">
              <Button type="submit" disabled={busy || !dirty || !name.trim()}>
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
