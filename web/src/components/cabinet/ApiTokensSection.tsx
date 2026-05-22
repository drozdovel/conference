import { useCallback, useEffect, useState } from 'react'
import { KeyRound, Plus } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import type { ApiToken } from '@/lib/types'
import { USER_ROLE_LABELS } from '@/lib/labels'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Spinner } from '@/components/ui/spinner'
import { CreateTokenDialog } from '@/components/cabinet/CreateTokenDialog'
import { McpConnectGuide } from '@/components/cabinet/McpConnectGuide'

/** formatDate renders an ISO timestamp as a short, locale-aware date. */
function formatDate(iso: string): string {
  return new Date(iso).toLocaleDateString(undefined, {
    day: 'numeric',
    month: 'short',
    year: 'numeric',
  })
}

/** tokenState reports whether a token is no longer usable, and why. A revoked
 *  or past-expiry token still appears in the list, marked with a badge. */
function tokenState(token: ApiToken): 'revoked' | 'expired' | null {
  if (token.revokedAt) return 'revoked'
  if (token.expiresAt && new Date(token.expiresAt).getTime() <= Date.now()) {
    return 'expired'
  }
  return null
}

/** ApiTokensSection lets a user mint and revoke their own long-lived API
 *  tokens — the credentials that drive Claude Code and the MCP server. Each
 *  token acts as that user and inherits their room access. */
export function ApiTokensSection() {
  const [tokens, setTokens] = useState<ApiToken[]>([])
  const [loading, setLoading] = useState(true)
  const [createOpen, setCreateOpen] = useState(false)
  const [revokingId, setRevokingId] = useState<string | null>(null)

  const load = useCallback(async () => {
    try {
      setTokens(await api.listApiTokens())
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось загрузить API-токены')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  async function revoke(token: ApiToken) {
    const ok = window.confirm(
      `Отозвать «${token.name}»? Любой клиент, использующий его, сразу перестанет работать.`,
    )
    if (!ok) return
    setRevokingId(token.id)
    try {
      const updated = await api.revokeApiToken(token.id)
      setTokens((prev) => prev.map((t) => (t.id === updated.id ? updated : t)))
      toast.success('API-токен отозван')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось отозвать токен')
    } finally {
      setRevokingId(null)
    }
  }

  return (
    <Card>
      <CardHeader>
        <div className="flex items-start justify-between gap-3">
          <div className="flex flex-col gap-1.5">
            <CardTitle className="flex items-center gap-2">
              <KeyRound className="h-4 w-4 text-muted-foreground" />
              API-токены
            </CardTitle>
            <CardDescription>
              Долгоживущие учётные данные для Claude Code и MCP-сервера.
            </CardDescription>
          </div>
          <Button size="sm" onClick={() => setCreateOpen(true)}>
            <Plus className="h-3.5 w-3.5" />
            Создать токен
          </Button>
        </div>
      </CardHeader>
      <CardContent>
        {loading ? (
          <div className="flex justify-center py-6">
            <Spinner className="text-muted-foreground" />
          </div>
        ) : tokens.length === 0 ? (
          <p className="py-2 text-sm text-muted-foreground">
            Пока нет API-токенов. Создайте токен, чтобы работать из Claude Code от своего имени.
          </p>
        ) : (
          <ul className="flex flex-col divide-y divide-border">
            {tokens.map((token) => {
              const state = tokenState(token)
              return (
                <li
                  key={token.id}
                  className="flex items-center gap-3 py-3 first:pt-0 last:pb-0"
                >
                  <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-secondary">
                    <KeyRound className="h-4 w-4 text-muted-foreground" />
                  </div>
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-2">
                      <p className="min-w-0 truncate text-sm font-medium">{token.name}</p>
                      <Badge
                        variant={token.role === 'admin' ? 'default' : 'outline'}
                        className="shrink-0"
                      >
                        {USER_ROLE_LABELS[token.role]}
                      </Badge>
                      {state ? (
                        <Badge variant="destructive" className="shrink-0">
                          {state}
                        </Badge>
                      ) : null}
                    </div>
                    <p className="truncate text-xs text-muted-foreground">
                      <code className="font-mono">{token.prefix}…</code>
                      {' · '}
                      {token.lastUsedAt
                        ? `последнее использование ${formatDate(token.lastUsedAt)}`
                        : 'не использовался'}
                      {' · '}
                      {token.expiresAt
                        ? `истекает ${formatDate(token.expiresAt)}`
                        : 'без срока действия'}
                    </p>
                  </div>
                  {token.revokedAt ? null : (
                    <Button
                      size="sm"
                      variant="ghost"
                      className="shrink-0 text-destructive hover:bg-destructive/10 hover:text-destructive"
                      disabled={revokingId === token.id}
                      onClick={() => revoke(token)}
                    >
                      {revokingId === token.id ? <Spinner /> : null}
                      Отозвать
                    </Button>
                  )}
                </li>
              )
            })}
          </ul>
        )}
        {loading ? null : <McpConnectGuide />}
      </CardContent>
      <CreateTokenDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={(token) => setTokens((prev) => [token, ...prev])}
      />
    </Card>
  )
}
