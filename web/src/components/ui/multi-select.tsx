import { useMemo, useState } from 'react'
import { Check, Search } from 'lucide-react'
import type { User } from '@/lib/types'
import { cn } from '@/lib/utils'
import { Input } from '@/components/ui/input'

interface Props {
  users: User[]
  selectedIds: string[]
  onChange: (ids: string[]) => void
  /** excludeId drops one user from the list — used to hide the room owner, who
   *  always has access and is shown separately. */
  excludeId?: string
  disabled?: boolean
}

/** UserMultiSelect picks a set of company users. Each row toggles on click; the
 *  current selection is highlighted and counted. A search box appears once the
 *  list is long enough to need it. */
export function UserMultiSelect({ users, selectedIds, onChange, excludeId, disabled }: Props) {
  const [query, setQuery] = useState('')

  const options = useMemo(
    () => users.filter((u) => u.id !== excludeId),
    [users, excludeId],
  )
  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase()
    if (!q) return options
    return options.filter(
      (u) => u.name.toLowerCase().includes(q) || u.email.toLowerCase().includes(q),
    )
  }, [options, query])

  const selected = new Set(selectedIds)

  function toggle(id: string) {
    if (disabled) return
    const next = new Set(selected)
    if (next.has(id)) {
      next.delete(id)
    } else {
      next.add(id)
    }
    onChange([...next])
  }

  return (
    <div className="flex flex-col gap-2">
      {options.length > 6 ? (
        <div className="relative">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Поиск по имени или почте"
            className="pl-8"
            disabled={disabled}
          />
        </div>
      ) : null}

      <div className="max-h-56 overflow-y-auto rounded-lg border border-border">
        {filtered.length === 0 ? (
          <p className="px-3 py-4 text-center text-xs text-muted-foreground">
            {options.length === 0
              ? 'В компании нет других пользователей.'
              : 'Никого не найдено.'}
          </p>
        ) : (
          filtered.map((u) => {
            const isSelected = selected.has(u.id)
            return (
              <button
                key={u.id}
                type="button"
                onClick={() => toggle(u.id)}
                disabled={disabled}
                aria-pressed={isSelected}
                className={cn(
                  'flex w-full items-center gap-3 border-b border-border px-3 py-2 text-left transition-colors last:border-b-0',
                  isSelected ? 'bg-primary/10' : 'hover:bg-secondary',
                  disabled && 'cursor-not-allowed opacity-60',
                )}
              >
                <span
                  className={cn(
                    'flex h-7 w-7 shrink-0 items-center justify-center rounded-full text-xs font-medium uppercase',
                    isSelected
                      ? 'bg-primary text-primary-foreground'
                      : 'bg-secondary text-muted-foreground',
                  )}
                >
                  {u.name.trim().charAt(0) || '?'}
                </span>
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-sm">{u.name}</span>
                  <span className="block truncate text-xs text-muted-foreground">{u.email}</span>
                </span>
                {isSelected ? <Check className="h-4 w-4 shrink-0 text-primary" /> : null}
              </button>
            )
          })
        )}
      </div>

      <p className="text-xs text-muted-foreground">Выбрано: {selected.size}</p>
    </div>
  )
}
