import { useCallback, useEffect, useState } from 'react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { useAccount } from '@/lib/session'
import type { User } from '@/lib/types'
import { PageSpinner } from '@/components/ui/spinner'
import { ApiTokensSection } from '@/components/cabinet/ApiTokensSection'
import { CompanySettings } from '@/components/cabinet/CompanySettings'
import { TeamSection } from '@/components/cabinet/TeamSection'

/** CabinetPage is the personal cabinet: company settings and team management. */
export function CabinetPage() {
  const { isAdmin } = useAccount()
  const [users, setUsers] = useState<User[]>([])
  const [loading, setLoading] = useState(true)

  const load = useCallback(async () => {
    try {
      setUsers(await api.listUsers())
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to load the team')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  return (
    <div className="mx-auto max-w-3xl px-6 py-10">
      <header className="mb-8">
        <h1 className="text-2xl font-semibold tracking-tight">Settings</h1>
        <p className="text-sm text-muted-foreground">
          Manage your company and the people who can run rooms.
        </p>
      </header>

      {loading ? (
        <PageSpinner label="Loading…" />
      ) : (
        <div className="flex flex-col gap-8">
          <CompanySettings />
          <TeamSection
            users={users}
            onAdded={(user) => setUsers((prev) => [...prev, user])}
          />
          {isAdmin ? <ApiTokensSection /> : null}
        </div>
      )}
    </div>
  )
}
