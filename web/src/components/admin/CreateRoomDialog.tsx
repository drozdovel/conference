import { useState } from 'react'
import { CalendarClock, Infinity as InfinityIcon } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import type { Room, RoomType } from '@/lib/types'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Spinner } from '@/components/ui/spinner'
import { Textarea } from '@/components/ui/textarea'

const DEFAULT_MAX = 25

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  onCreated: (room: Room) => void
}

const TYPE_OPTIONS: { value: RoomType; title: string; hint: string; icon: typeof InfinityIcon }[] = [
  { value: 'conference', title: 'Conference', hint: 'One-off meeting', icon: CalendarClock },
  { value: 'permanent', title: 'Permanent', hint: 'Always-open room', icon: InfinityIcon },
]

export function CreateRoomDialog({ open, onOpenChange, onCreated }: Props) {
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [type, setType] = useState<RoomType>('conference')
  const [maxParticipants, setMaxParticipants] = useState(DEFAULT_MAX)
  const [busy, setBusy] = useState(false)

  function reset() {
    setName('')
    setDescription('')
    setType('conference')
    setMaxParticipants(DEFAULT_MAX)
  }

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault()
    if (!name.trim() || busy) return
    setBusy(true)
    try {
      const room = await api.createRoom({
        name: name.trim(),
        description: description.trim(),
        type,
        maxParticipants,
      })
      toast.success(`Room "${room.name}" created`)
      onCreated(room)
      reset()
      onOpenChange(false)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to create room')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!busy) onOpenChange(next)
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New room</DialogTitle>
          <DialogDescription>
            Conferences are for scheduled calls; permanent rooms stay open for repeated use.
          </DialogDescription>
        </DialogHeader>
        <form className="flex flex-col gap-4" onSubmit={onSubmit}>
          <div className="grid grid-cols-2 gap-3">
            {TYPE_OPTIONS.map((opt) => {
              const Icon = opt.icon
              const selected = type === opt.value
              return (
                <button
                  key={opt.value}
                  type="button"
                  onClick={() => setType(opt.value)}
                  className={cn(
                    'flex flex-col gap-1 rounded-lg border p-3 text-left transition-colors',
                    selected
                      ? 'border-primary bg-primary/10'
                      : 'border-border hover:border-muted-foreground/40',
                  )}
                >
                  <Icon className={cn('h-4 w-4', selected ? 'text-primary' : 'text-muted-foreground')} />
                  <span className="text-sm font-medium">{opt.title}</span>
                  <span className="text-xs text-muted-foreground">{opt.hint}</span>
                </button>
              )
            })}
          </div>

          <div className="flex flex-col gap-2">
            <Label htmlFor="room-name">Name</Label>
            <Input
              id="room-name"
              autoFocus
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Weekly sync"
              maxLength={120}
            />
          </div>

          <div className="flex flex-col gap-2">
            <Label htmlFor="room-desc">Description</Label>
            <Textarea
              id="room-desc"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="Optional — shown to participants before they join."
              maxLength={2000}
            />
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

          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)} disabled={busy}>
              Cancel
            </Button>
            <Button type="submit" disabled={busy || !name.trim()}>
              {busy ? <Spinner /> : null}
              Create room
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
