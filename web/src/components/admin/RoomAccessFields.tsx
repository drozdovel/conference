import { useMemo } from 'react'
import { Copy } from 'lucide-react'
import { toast } from 'sonner'
import type { User } from '@/lib/types'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { PasswordInput } from '@/components/ui/password-input'
import { Switch } from '@/components/ui/switch'
import { UserMultiSelect } from '@/components/ui/multi-select'

/** RoomAccess is a room's join + visibility settings, edited together because
 *  the password and the waiting room are coupled. */
export interface RoomAccess {
  password: string
  hasStoredPassword?: boolean
  waitingRoom: boolean
  privateSessions: boolean
  memberIds: string[]
}

/** roomAccessInvalid reports the one transient state the coupling forbids: a
 *  waiting room switched on with no password typed yet. */
export function roomAccessInvalid(a: RoomAccess): boolean {
  return a.waitingRoom && !a.hasStoredPassword && a.password.trim() === ''
}

interface Props {
  value: RoomAccess
  onChange: (next: RoomAccess) => void
  /** users is the company roster, for the private-session access list. */
  users: User[]
  /** ownerId is the room owner — they always have access, so they are shown as
   *  a fixed entry and hidden from the selectable list. */
  ownerId?: string
  disabled?: boolean
}

/** RoomAccessFields renders a room's password, waiting room and session-privacy
 *  controls. Password and waiting room are hard-coupled: turning the waiting
 *  room on demands a password, typing a password turns the waiting room on, and
 *  clearing the password turns it off. */
export function RoomAccessFields({ value, onChange, users, ownerId, disabled }: Props) {
  const owner = useMemo(() => users.find((u) => u.id === ownerId), [users, ownerId])

  function setPassword(password: string) {
    onChange({ ...value, password, waitingRoom: value.hasStoredPassword || password.trim() !== '' })
  }
  function setWaitingRoom(waitingRoom: boolean) {
    onChange({ ...value, waitingRoom, password: waitingRoom ? value.password : '' })
  }

  async function copyPassword() {
    try {
      await navigator.clipboard.writeText(value.password)
      toast.success('Пароль скопирован')
    } catch {
      toast.message('Пароль комнаты', { description: value.password })
    }
  }

  return (
    <div className="flex flex-col gap-5">
      <div className="flex items-center justify-between gap-4">
        <div>
          <Label htmlFor="room-waiting">Зал ожидания и пароль</Label>
          <p className="text-xs text-muted-foreground">
            Гости с паролем входят как ведущие; без пароля — ждут, пока их впустят.
          </p>
        </div>
        <Switch
          id="room-waiting"
          checked={value.waitingRoom}
          onCheckedChange={setWaitingRoom}
          disabled={disabled}
        />
      </div>

      {value.waitingRoom ? (
        <div className="flex flex-col gap-2">
          <Label htmlFor="room-password">Пароль</Label>
          <div className="flex items-center gap-1.5">
            <PasswordInput
              id="room-password"
              value={value.password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder={value.hasStoredPassword ? "Введите новый пароль, чтобы заменить текущий" : "Обязателен при включённом зале ожидания"}
              maxLength={100}
              disabled={disabled}
            />
            <Button
              type="button"
              variant="outline"
              size="icon"
              onClick={copyPassword}
              disabled={disabled || !value.password}
              title="Скопировать пароль"
            >
              <Copy className="h-4 w-4" />
            </Button>
          </div>
          {roomAccessInvalid(value) ? (
            <p className="text-xs text-destructive">
              Введите пароль — без него зал ожидания не сохранится.
            </p>
          ) : (
            <p className="text-xs text-muted-foreground">
              Очистите пароль, чтобы выключить зал ожидания и открыть вход всем по ссылке.
            </p>
          )}
        </div>
      ) : null}

      <div className="flex items-center justify-between gap-4">
        <div>
          <Label htmlFor="room-private">Приватность сессий</Label>
          <p className="text-xs text-muted-foreground">
            Комнату и историю встреч видят только владелец и выбранные пользователи.
          </p>
        </div>
        <Switch
          id="room-private"
          checked={value.privateSessions}
          onCheckedChange={(privateSessions) => onChange({ ...value, privateSessions })}
          disabled={disabled}
        />
      </div>

      {value.privateSessions ? (
        <div className="flex flex-col gap-2">
          <Label>Доступ к комнате</Label>
          {owner ? (
            <div className="flex items-center gap-3 rounded-lg border border-border bg-secondary/50 px-3 py-2">
              <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-primary text-xs font-medium uppercase text-primary-foreground">
                {owner.name.trim().charAt(0) || '?'}
              </span>
              <span className="min-w-0 flex-1">
                <span className="block truncate text-sm">{owner.name}</span>
                <span className="block truncate text-xs text-muted-foreground">{owner.email}</span>
              </span>
              <span className="shrink-0 text-xs text-muted-foreground">владелец</span>
            </div>
          ) : null}
          <UserMultiSelect
            users={users}
            selectedIds={value.memberIds}
            onChange={(memberIds) => onChange({ ...value, memberIds })}
            excludeId={ownerId}
            disabled={disabled}
          />
          <p className="text-xs text-muted-foreground">
            Если никого не выбрать, комната доступна только владельцу.
          </p>
        </div>
      ) : null}
    </div>
  )
}
