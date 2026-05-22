import { useEffect, useState } from 'react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { useAccount } from '@/lib/session'
import type { Room, User } from '@/lib/types'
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
import { Separator } from '@/components/ui/separator'
import { Spinner } from '@/components/ui/spinner'
import { Textarea } from '@/components/ui/textarea'
import {
  RoomAccessFields,
  roomAccessInvalid,
  type RoomAccess,
} from '@/components/admin/RoomAccessFields'

const DEFAULT_MAX = 25

const EMPTY_ACCESS: RoomAccess = {
  password: '',
  waitingRoom: false,
  privateSessions: false,
  memberIds: [],
}

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  onCreated: (room: Room) => void
}

export function CreateRoomDialog({ open, onOpenChange, onCreated }: Props) {
  const { account } = useAccount()
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [maxParticipants, setMaxParticipants] = useState(DEFAULT_MAX)
  const [access, setAccess] = useState<RoomAccess>(EMPTY_ACCESS)
  const [users, setUsers] = useState<User[]>([])
  const [busy, setBusy] = useState(false)

  // Reset to a clean slate and load the company roster each time the dialog
  // opens, so the private-session selector is ready if the user needs it.
  useEffect(() => {
    if (!open) return
    setName('')
    setDescription('')
    setMaxParticipants(DEFAULT_MAX)
    setAccess(EMPTY_ACCESS)
    api
      .listUsers()
      .then(setUsers)
      .catch(() => setUsers([]))
  }, [open])

  const accessInvalid = roomAccessInvalid(access)

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault()
    if (!name.trim() || busy || accessInvalid) return
    setBusy(true)
    try {
      const room = await api.createRoom({
        name: name.trim(),
        description: description.trim(),
        password: access.password,
        waitingRoom: access.waitingRoom,
        privateSessions: access.privateSessions,
        memberIds: access.memberIds,
        maxParticipants,
      })
      toast.success(`Комната «${room.name}» создана`)
      onCreated(room)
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
      <DialogContent className="max-h-[85vh] overflow-y-auto">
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

          <Separator />

          <RoomAccessFields
            value={access}
            onChange={setAccess}
            users={users}
            ownerId={account.user.id}
          />

          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)} disabled={busy}>
              Отмена
            </Button>
            <Button type="submit" disabled={busy || !name.trim() || accessInvalid}>
              {busy ? <Spinner /> : null}
              Создать комнату
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
