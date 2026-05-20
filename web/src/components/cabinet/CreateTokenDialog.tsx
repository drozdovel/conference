import { useEffect, useState } from 'react'
import { Check, Copy, Shield, User as UserIcon } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import type { ApiToken, UserRole } from '@/lib/types'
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

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  onCreated: (token: ApiToken) => void
}

const ROLE_OPTIONS: { value: UserRole; title: string; hint: string; icon: typeof Shield }[] = [
  { value: 'admin', title: 'Admin', hint: 'Full company management', icon: Shield },
  { value: 'member', title: 'Member', hint: 'Rooms and sessions only', icon: UserIcon },
]

const EXPIRY_OPTIONS: { value: number; label: string }[] = [
  { value: 0, label: 'Never' },
  { value: 30, label: '30 days' },
  { value: 90, label: '90 days' },
  { value: 365, label: '1 year' },
]

/** CreateTokenDialog mints a long-lived API token. The plaintext secret is
 *  shown exactly once, right after creation — it can never be retrieved again. */
export function CreateTokenDialog({ open, onOpenChange, onCreated }: Props) {
  const [name, setName] = useState('')
  const [role, setRole] = useState<UserRole>('admin')
  const [expiresInDays, setExpiresInDays] = useState(0)
  const [busy, setBusy] = useState(false)
  const [secret, setSecret] = useState<string | null>(null)
  const [copied, setCopied] = useState(false)

  // Start every fresh open from a clean slate so a previous secret is never
  // re-shown. Resetting on open (not close) avoids a flash during the close
  // animation, while DialogContent stays unmounted between openings.
  useEffect(() => {
    if (!open) return
    setName('')
    setRole('admin')
    setExpiresInDays(0)
    setSecret(null)
    setCopied(false)
  }, [open])

  const ready = name.trim() !== ''

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault()
    if (busy || !ready) return
    setBusy(true)
    try {
      const minted = await api.createApiToken({ name: name.trim(), role, expiresInDays })
      onCreated(minted.token)
      setSecret(minted.secret)
      toast.success('API token created')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to create the token')
    } finally {
      setBusy(false)
    }
  }

  async function copySecret() {
    if (!secret) return
    try {
      await navigator.clipboard.writeText(secret)
      setCopied(true)
      toast.success('Secret copied to clipboard')
    } catch {
      toast.error('Could not copy — select the secret and copy it manually')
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
        {secret ? (
          <>
            <DialogHeader>
              <DialogTitle>Copy your API token</DialogTitle>
              <DialogDescription>
                This secret is shown only once and cannot be retrieved later.
              </DialogDescription>
            </DialogHeader>
            <div className="flex flex-col gap-3">
              <div className="flex items-start gap-2">
                <code className="flex-1 break-all rounded-md border border-border bg-secondary px-3 py-2 font-mono text-xs">
                  {secret}
                </code>
                <Button type="button" size="icon" variant="outline" onClick={copySecret}>
                  {copied ? <Check className="text-success" /> : <Copy />}
                </Button>
              </div>
              <p className="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive">
                You won't be able to see this secret again. If you lose it, revoke the token
                and create a new one.
              </p>
            </div>
            <DialogFooter>
              <Button type="button" onClick={() => onOpenChange(false)}>
                Done
              </Button>
            </DialogFooter>
          </>
        ) : (
          <>
            <DialogHeader>
              <DialogTitle>Create an API token</DialogTitle>
              <DialogDescription>
                A long-lived credential for Claude Code and the MCP server. It acts with the
                role you choose.
              </DialogDescription>
            </DialogHeader>
            <form className="flex flex-col gap-4" onSubmit={onSubmit}>
              <div className="flex flex-col gap-2">
                <Label htmlFor="token-name">Name</Label>
                <Input
                  id="token-name"
                  autoFocus
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder="Claude Code — laptop"
                  maxLength={120}
                />
              </div>

              <div className="flex flex-col gap-2">
                <Label>Role</Label>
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
              </div>

              <div className="flex flex-col gap-2">
                <Label>Expires</Label>
                <div className="grid grid-cols-4 gap-2">
                  {EXPIRY_OPTIONS.map((opt) => {
                    const selected = expiresInDays === opt.value
                    return (
                      <button
                        key={opt.value}
                        type="button"
                        onClick={() => setExpiresInDays(opt.value)}
                        className={cn(
                          'rounded-md border px-2 py-1.5 text-xs font-medium transition-colors',
                          selected
                            ? 'border-primary bg-primary/10 text-primary'
                            : 'border-border text-muted-foreground hover:border-muted-foreground/40',
                        )}
                      >
                        {opt.label}
                      </button>
                    )
                  })}
                </div>
              </div>

              <DialogFooter>
                <Button
                  type="button"
                  variant="ghost"
                  onClick={() => onOpenChange(false)}
                  disabled={busy}
                >
                  Cancel
                </Button>
                <Button type="submit" disabled={busy || !ready}>
                  {busy ? <Spinner /> : null}
                  Create token
                </Button>
              </DialogFooter>
            </form>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}
