import { useState } from 'react'
import { Copy, Eye, EyeOff, RotateCcw, Save, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import { api, ApiError } from '@/lib/api'
import type { Room } from '@/lib/types'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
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
 *  capacity, and archives or reactivates it. */
export function RoomSettingsForm({ room, onUpdated, onArchived }: Props) {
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
      toast.success('Room settings saved')
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        setSlugError(err.message)
      } else if (err instanceof ApiError && err.status === 400) {
        setSlugError(err.message)
      }
      toast.error(err instanceof Error ? err.message : 'Failed to save room')
    } finally {
      setBusy(false)
    }
  }

  async function copyPassword() {
    try {
      await navigator.clipboard.writeText(password)
      toast.success('Password copied')
    } catch {
      toast.message('Room password', { description: password })
    }
  }

  async function toggleArchive() {
    const next = archived ? 'reactivate' : 'archive'
    if (next === 'archive' && !confirm(`Archive "${room.name}"? Guests can no longer join.`)) {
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
        toast.success('Room reactivated')
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : `Failed to ${next} room`)
    } finally {
      setArchiving(false)
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>Settings</CardTitle>
      </CardHeader>
      <CardContent>
        <form className="flex flex-col gap-5" onSubmit={save}>
          <div className="flex flex-col gap-2">
            <Label htmlFor="room-name">Name</Label>
            <Input
              id="room-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              maxLength={120}
            />
          </div>

          <div className="flex flex-col gap-2">
            <Label htmlFor="room-desc">Description</Label>
            <Textarea
              id="room-desc"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              maxLength={2000}
            />
          </div>

          <div className="flex flex-col gap-2">
            <Label htmlFor="room-slug">Join link</Label>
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
                3–40 lowercase letters, digits and hyphens. Changing it breaks old links.
              </p>
            )}
          </div>

          <div className="flex flex-col gap-2">
            <Label htmlFor="room-password">Password</Label>
            <div className="flex items-center gap-1.5">
              <Input
                id="room-password"
                type={showPassword ? 'text' : 'password'}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="No password — anyone with the link can join"
                maxLength={100}
              />
              <Button
                type="button"
                variant="outline"
                size="icon"
                onClick={() => setShowPassword((v) => !v)}
                title={showPassword ? 'Hide password' : 'Show password'}
              >
                {showPassword ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
              </Button>
              <Button
                type="button"
                variant="outline"
                size="icon"
                onClick={copyPassword}
                disabled={!password}
                title="Copy password"
              >
                <Copy className="h-4 w-4" />
              </Button>
            </div>
          </div>

          <div className="flex items-center justify-between gap-4">
            <div>
              <Label htmlFor="room-waiting">Waiting room</Label>
              <p className="text-xs text-muted-foreground">
                Guests wait in a lobby until you admit them.
              </p>
            </div>
            <Switch id="room-waiting" checked={waitingRoom} onCheckedChange={setWaitingRoom} />
          </div>

          <div className="flex flex-col gap-2">
            <Label htmlFor="room-max">Max participants</Label>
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
              Save changes
            </Button>
          </div>
        </form>

        <Separator className="my-5" />

        <div className="flex items-center justify-between gap-4">
          <p className="text-sm text-muted-foreground">
            {archived
              ? 'This room is archived — guests cannot join.'
              : 'Archiving stops new joins but keeps the room and its history.'}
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
            {archived ? 'Reactivate' : 'Archive'}
          </Button>
        </div>
      </CardContent>
    </Card>
  )
}
