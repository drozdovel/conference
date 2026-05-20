import { useState } from 'react'
import { UserPlus, Users } from 'lucide-react'
import { useAccount } from '@/lib/session'
import type { User } from '@/lib/types'
import { USER_ROLE_LABELS } from '@/lib/labels'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { AddUserDialog } from '@/components/cabinet/AddUserDialog'

interface Props {
  users: User[]
  onAdded: (user: User) => void
}

/** TeamSection lists the company's users; admins can also add new ones. */
export function TeamSection({ users, onAdded }: Props) {
  const { account, isAdmin } = useAccount()
  const [addOpen, setAddOpen] = useState(false)

  return (
    <Card>
      <CardHeader>
        <div className="flex items-start justify-between gap-3">
          <div className="flex flex-col gap-1.5">
            <CardTitle className="flex items-center gap-2">
              <Users className="h-4 w-4 text-muted-foreground" />
              Команда
            </CardTitle>
            <CardDescription>
              {isAdmin
                ? 'Все участники здесь могут создавать и проводить встречи.'
                : 'Люди в рабочем пространстве вашей компании.'}
            </CardDescription>
          </div>
          {isAdmin ? (
            <Button size="sm" onClick={() => setAddOpen(true)}>
              <UserPlus className="h-3.5 w-3.5" />
              Добавить пользователя
            </Button>
          ) : null}
        </div>
      </CardHeader>
      <CardContent>
        <ul className="flex flex-col divide-y divide-border">
          {users.map((user) => (
            <li
              key={user.id}
              className="flex items-center gap-3 py-3 first:pt-0 last:pb-0"
            >
              <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-secondary text-sm font-medium uppercase">
                {user.name.charAt(0)}
              </div>
              <div className="min-w-0 flex-1">
                <p className="truncate text-sm font-medium">
                  {user.name}
                  {user.id === account.user.id ? (
                    <span className="ml-1.5 text-xs font-normal text-muted-foreground">
                      (вы)
                    </span>
                  ) : null}
                </p>
                <p className="truncate text-xs text-muted-foreground">{user.email}</p>
              </div>
              <Badge variant={user.role === 'admin' ? 'default' : 'outline'}>
                {USER_ROLE_LABELS[user.role]}
              </Badge>
            </li>
          ))}
        </ul>
      </CardContent>
      {isAdmin ? (
        <AddUserDialog open={addOpen} onOpenChange={setAddOpen} onAdded={onAdded} />
      ) : null}
    </Card>
  )
}
