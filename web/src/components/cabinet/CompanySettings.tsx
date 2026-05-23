import { useState } from 'react'
import { Building2, Sparkles } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { useAccount } from '@/lib/session'
import { DEFAULT_SUMMARY_PROMPT } from '@/lib/summary-prompt'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Spinner } from '@/components/ui/spinner'
import { Textarea } from '@/components/ui/textarea'

/** CompanySettings shows the company name and AI-summary prompt — editable
 *  for admins, read-only for members. */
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
      const updated = await api.updateCompany({ name: name.trim() })
      setCompany(updated)
      setName(updated.name)
      toast.success('Компания обновлена')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось обновить компанию')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex flex-col gap-6">
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <Building2 className="h-4 w-4 text-muted-foreground" />
            Компания
          </CardTitle>
          <CardDescription>
            {isAdmin
              ? 'Название, которое видят ваша команда и гости.'
              : 'Рабочее пространство вашей компании.'}
          </CardDescription>
        </CardHeader>
        <CardContent>
          {isAdmin ? (
            <form className="flex items-end gap-3" onSubmit={onSave}>
              <div className="flex flex-1 flex-col gap-2">
                <Label htmlFor="company-name">Название компании</Label>
                <Input
                  id="company-name"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  maxLength={120}
                />
              </div>
              <Button type="submit" disabled={busy || !dirty}>
                {busy ? <Spinner /> : null}
                Сохранить
              </Button>
            </form>
          ) : (
            <div className="flex flex-col gap-1.5">
              <Label>Название компании</Label>
              <p className="text-sm">{account.company.name}</p>
              <p className="text-xs text-muted-foreground">
                Переименовывать компанию могут только администраторы.
              </p>
            </div>
          )}
        </CardContent>
      </Card>

      <SummaryPromptCard />
    </div>
  )
}

/** SummaryPromptCard is the per-company system prompt for AI meeting
 *  summaries. An empty value falls back to the server's default (shown as a
 *  placeholder when the field is empty). */
function SummaryPromptCard() {
  const { account, isAdmin, setCompany } = useAccount()
  // The stored prompt is empty until an admin sets one. Pre-fill the textarea
  // with the default so the admin sees the baseline and can tweak it.
  const initial = account.company.summaryPrompt || DEFAULT_SUMMARY_PROMPT
  const [prompt, setPrompt] = useState(initial)
  const [busy, setBusy] = useState(false)

  const trimmed = prompt.trim()
  const stored = account.company.summaryPrompt.trim()
  const dirty = trimmed !== stored

  async function onSave(e: React.FormEvent) {
    e.preventDefault()
    if (busy || !dirty) return
    setBusy(true)
    try {
      // Saving the default verbatim clears the override on the server — that
      // way a future change to the default propagates automatically.
      const value = trimmed === DEFAULT_SUMMARY_PROMPT.trim() ? '' : trimmed
      const updated = await api.updateCompany({ summaryPrompt: value })
      setCompany(updated)
      setPrompt(updated.summaryPrompt || DEFAULT_SUMMARY_PROMPT)
      toast.success('Промпт резюме сохранён')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось сохранить промпт')
    } finally {
      setBusy(false)
    }
  }

  function onReset() {
    setPrompt(DEFAULT_SUMMARY_PROMPT)
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <Sparkles className="h-4 w-4 text-muted-foreground" />
          Промпт авто-резюме встреч
        </CardTitle>
        <CardDescription>
          {isAdmin
            ? 'Системный промпт, по которому AI собирает резюме встречи из её расшифровки. Пустое поле — используется дефолт.'
            : 'Промпт, по которому AI пишет резюме встреч в вашей компании.'}
        </CardDescription>
      </CardHeader>
      <CardContent>
        {isAdmin ? (
          <form className="flex flex-col gap-3" onSubmit={onSave}>
            <Label htmlFor="summary-prompt" className="sr-only">
              Промпт резюме
            </Label>
            <Textarea
              id="summary-prompt"
              value={prompt}
              onChange={(e) => setPrompt(e.target.value)}
              rows={14}
              className="font-mono text-xs"
              maxLength={8000}
              placeholder={DEFAULT_SUMMARY_PROMPT}
            />
            <div className="flex flex-wrap items-center justify-between gap-3">
              <p className="text-xs text-muted-foreground">
                {trimmed.length}/8000 символов
              </p>
              <div className="flex items-center gap-2">
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={onReset}
                  disabled={busy}
                >
                  Сбросить к дефолту
                </Button>
                <Button type="submit" disabled={busy || !dirty}>
                  {busy ? <Spinner /> : null}
                  Сохранить промпт
                </Button>
              </div>
            </div>
          </form>
        ) : (
          <pre className="max-h-72 overflow-auto rounded-md border border-border bg-card p-3 text-xs text-muted-foreground whitespace-pre-wrap">
            {account.company.summaryPrompt || DEFAULT_SUMMARY_PROMPT}
          </pre>
        )}
      </CardContent>
    </Card>
  )
}
