import { useState } from 'react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import type { Room } from '@/lib/types'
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

export function CreateRoomDialog({ open, onOpenChange, onCreated }: Props) {
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [maxParticipants, setMaxParticipants] = useState(DEFAULT_MAX)
  const [busy, setBusy] = useState(false)

  function reset() {
    setName('')
    setDescription('')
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
        maxParticipants,
      })
      toast.success(`Комната «${room.name}» создана`)
      onCreated(room)
      reset()
      onOpenChange(false)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось создать комнату')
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
          <DialogTitle>Новая комната</DialogTitle>
          <DialogDescription>
            Создайте комнату и поделитесь ссылкой — она остаётся открытой для повторного использования.
          </DialogDescription>
        </DialogHeader>
        <form className="flex flex-col gap-4" onSubmit={onSubmit}>
          <div className="flex flex-col gap-2">
            <Label htmlFor="room-name">Имя</Label>
            <Input
              id="room-name"
              autoFocus
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Еженедельная синхронизация"
              maxLength={120}
            />
          </div>

          <div className="flex flex-col gap-2">
            <Label htmlFor="room-desc">Описание</Label>
            <Textarea
              id="room-desc"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="Необязательно — показывается участникам перед входом."
              maxLength={2000}
            />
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

          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)} disabled={busy}>
              Отмена
            </Button>
            <Button type="submit" disabled={busy || !name.trim()}>
              {busy ? <Spinner /> : null}
              Создать комнату
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
