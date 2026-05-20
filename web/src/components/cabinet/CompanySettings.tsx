import { useState } from 'react'
import { Building2 } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { useAccount } from '@/lib/session'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Spinner } from '@/components/ui/spinner'

/** CompanySettings shows the company name — editable for admins, read-only for
 *  members. */
export function CompanySettings() {
  const { account, isAdmin, setCompany } = useAccount()
  const [name, setName] = useState(account.company.name)
  const [busy, setBusy] = useState(false)

  const dirty = name.trim() !== account.company.name && name.trim().length >= 2

  async function onSave(e: React.FormEvent) {
    e.preventDefault()
    if (busy || !dirty) return
    setBusy(true)
    try {
      const updated = await api.updateCompany(name.trim())
      setCompany(updated)
      setName(updated.name)
      toast.success('Company updated')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to update the company')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <Building2 className="h-4 w-4 text-muted-foreground" />
          Company
        </CardTitle>
        <CardDescription>
          {isAdmin ? 'The name your team and guests see.' : 'Your company workspace.'}
        </CardDescription>
      </CardHeader>
      <CardContent>
        {isAdmin ? (
          <form className="flex items-end gap-3" onSubmit={onSave}>
            <div className="flex flex-1 flex-col gap-2">
              <Label htmlFor="company-name">Company name</Label>
              <Input
                id="company-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                maxLength={120}
              />
            </div>
            <Button type="submit" disabled={busy || !dirty}>
              {busy ? <Spinner /> : null}
              Save
            </Button>
          </form>
        ) : (
          <div className="flex flex-col gap-1.5">
            <Label>Company name</Label>
            <p className="text-sm">{account.company.name}</p>
            <p className="text-xs text-muted-foreground">
              Only admins can rename the company.
            </p>
          </div>
        )}
      </CardContent>
    </Card>
  )
}
