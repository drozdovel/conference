import { useState } from 'react'
import { Shield, User as UserIcon } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import type { User, UserRole } from '@/lib/types'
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
import { PasswordInput } from '@/components/ui/password-input'
import { Spinner } from '@/components/ui/spinner'

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  onAdded: (user: User) => void
}

const ROLE_OPTIONS: { value: UserRole; title: string; hint: string; icon: typeof Shield }[] = [
  { value: 'member', title: 'Участник', hint: 'Создаёт и проводит встречи', icon: UserIcon },
  { value: 'admin', title: 'Администратор', hint: 'Также управляет командой', icon: Shield },
]

const MIN_PASSWORD = 8

/** AddUserDialog lets an admin create an account for a teammate. */
export function AddUserDialog({ open, onOpenChange, onAdded }: Props) {
  const [name, setName] = useState('')
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [role, setRole] = useState<UserRole>('member')
  const [busy, setBusy] = useState(false)

  function reset() {
    setName('')
    setEmail('')
    setPassword('')
    setRole('member')
  }

  const ready =
    name.trim() !== '' && email.trim() !== '' && password.length >= MIN_PASSWORD

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault()
    if (busy || !ready) return
    setBusy(true)
    try {
      const user = await api.createUser({
        name: name.trim(),
        email: email.trim(),
        password,
        role,
      })
      toast.success(`${user.name} добавлен(а) в команду`)
      onAdded(user)
      reset()
      onOpenChange(false)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось добавить пользователя')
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
          <DialogTitle>Добавить пользователя</DialogTitle>
          <DialogDescription>
            Создайте аккаунт для участника команды, затем передайте ему пароль для входа.
          </DialogDescription>
        </DialogHeader>
        <form className="flex flex-col gap-4" onSubmit={onSubmit}>
          <div className="grid grid-cols-2 gap-3">
            {ROLE_OPTIONS.map((opt) => {
              const Icon = opt.icon
              const selected = role === opt.value
              return (
                <button
                  key={opt.value}
                  type="button"
                  onClick={() => setRole(opt.value)}
                  className={cn(
                    'flex flex-col gap-1 rounded-lg border p-3 text-left transition-colors',
                    selected
                      ? 'border-primary bg-primary/10'
                      : 'border-border hover:border-muted-foreground/40',
                  )}
                >
                  <Icon
                    className={cn(
                      'h-4 w-4',
                      selected ? 'text-primary' : 'text-muted-foreground',
                    )}
                  />
                  <span className="text-sm font-medium">{opt.title}</span>
                  <span className="text-xs text-muted-foreground">{opt.hint}</span>
                </button>
              )
            })}
          </div>

          <div className="flex flex-col gap-2">
            <Label htmlFor="user-name">Имя</Label>
            <Input
              id="user-name"
              autoFocus
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Jane Cooper"
              maxLength={120}
            />
          </div>

          <div className="flex flex-col gap-2">
            <Label htmlFor="user-email">Email</Label>
            <Input
              id="user-email"
              type="email"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              placeholder="jane@company.com"
            />
          </div>

          <div className="flex flex-col gap-2">
            <Label htmlFor="user-password">Временный пароль</Label>
            <PasswordInput
              id="user-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder="Не менее 8 символов"
              minLength={MIN_PASSWORD}
              maxLength={72}
            />
          </div>

          <DialogFooter>
            <Button
              type="button"
              variant="ghost"
              onClick={() => onOpenChange(false)}
              disabled={busy}
            >
              Отмена
            </Button>
            <Button type="submit" disabled={busy || !ready}>
              {busy ? <Spinner /> : null}
              Добавить пользователя
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
