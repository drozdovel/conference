import { useCallback, useEffect, useMemo, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { ChevronLeft, ChevronRight, History } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import type { SessionFilters, SessionPage, SessionSummary } from '@/lib/types'
import { formatDateTime, formatDuration } from '@/lib/utils'
import { MEETING_STATUS_LABELS, transcriptStatusLabel } from '@/lib/labels'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Spinner } from '@/components/ui/spinner'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

const PAGE_SIZE = 20

const TRANSCRIPT_VARIANT: Record<string, 'default' | 'success' | 'destructive' | 'secondary'> = {
  pending: 'secondary',
  processing: 'default',
  complete: 'success',
  failed: 'destructive',
}

interface Props {
  roomId: string
}

interface FilterForm {
  search: string
  from: string
  to: string
  minMinutes: string
  maxMinutes: string
}

const EMPTY_FORM: FilterForm = { search: '', from: '', to: '', minMinutes: '', maxMinutes: '' }

/** sessionDurationMs measures a session's length, treating a still-live session
 *  as running up to now. */
function sessionDurationMs(s: SessionSummary): number {
  const end = s.endedAt ? new Date(s.endedAt).getTime() : Date.now()
  return Math.max(0, end - new Date(s.startedAt).getTime())
}

/** SessionsTable lists a room's meeting history with date and duration filters
 *  and pagination. Rows open the session review page. */
export function SessionsTable({ roomId }: Props) {
  const navigate = useNavigate()
  const [form, setForm] = useState<FilterForm>(EMPTY_FORM)
  const [applied, setApplied] = useState<FilterForm>(EMPTY_FORM)
  const [offset, setOffset] = useState(0)
  const [page, setPage] = useState<SessionPage | null>(null)
  const [loading, setLoading] = useState(true)

  const filters = useMemo<SessionFilters>(() => {
    const out: SessionFilters = { limit: PAGE_SIZE, offset }
    if (applied.search.trim()) out.search = applied.search.trim()
    if (applied.from) out.from = new Date(`${applied.from}T00:00:00`).toISOString()
    if (applied.to) out.to = new Date(`${applied.to}T23:59:59`).toISOString()
    const min = Number(applied.minMinutes)
    const max = Number(applied.maxMinutes)
    if (applied.minMinutes && min > 0) out.minDuration = min * 60
    if (applied.maxMinutes && max > 0) out.maxDuration = max * 60
    return out
  }, [applied, offset])

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setPage(await api.listSessions(roomId, filters))
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось загрузить встречи')
    } finally {
      setLoading(false)
    }
  }, [roomId, filters])

  useEffect(() => {
    void load()
  }, [load])

  function applyFilters(e: React.FormEvent) {
    e.preventDefault()
    setOffset(0)
    setApplied(form)
  }

  function clearFilters() {
    setForm(EMPTY_FORM)
    setApplied(EMPTY_FORM)
    setOffset(0)
  }

  /** searchTag filters the list down to one tag, applied immediately. */
  function searchTag(tag: string) {
    setOffset(0)
    setForm((f) => ({ ...f, search: tag }))
    setApplied((a) => ({ ...a, search: tag }))
  }

  const total = page?.total ?? 0
  const items = page?.items ?? []
  const hasFilters = Boolean(
    applied.search.trim() || applied.from || applied.to || applied.minMinutes || applied.maxMinutes,
  )
  const from = total === 0 ? 0 : offset + 1
  const to = offset + items.length

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <History className="h-4 w-4" />
          Встречи
          {total > 0 ? (
            <span className="text-sm font-normal text-muted-foreground">({total})</span>
          ) : null}
        </CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <form className="flex flex-wrap items-end gap-3" onSubmit={applyFilters}>
          <Field label="Поиск">
            <Input
              type="search"
              value={form.search}
              onChange={(e) => setForm((f) => ({ ...f, search: e.target.value }))}
              className="w-72"
              placeholder="Название, тег, чат, расшифровка…"
            />
          </Field>
          <Field label="С">
            <Input
              type="date"
              value={form.from}
              onChange={(e) => setForm((f) => ({ ...f, from: e.target.value }))}
              className="w-40"
            />
          </Field>
          <Field label="По">
            <Input
              type="date"
              value={form.to}
              onChange={(e) => setForm((f) => ({ ...f, to: e.target.value }))}
              className="w-40"
            />
          </Field>
          <Field label="Мин (мин)">
            <Input
              type="number"
              min={0}
              value={form.minMinutes}
              onChange={(e) => setForm((f) => ({ ...f, minMinutes: e.target.value }))}
              className="w-24"
              placeholder="0"
            />
          </Field>
          <Field label="Макс (мин)">
            <Input
              type="number"
              min={0}
              value={form.maxMinutes}
              onChange={(e) => setForm((f) => ({ ...f, maxMinutes: e.target.value }))}
              className="w-24"
              placeholder="∞"
            />
          </Field>
          <Button type="submit" variant="secondary">
            Применить
          </Button>
          {hasFilters ? (
            <Button type="button" variant="ghost" onClick={clearFilters}>
              Сбросить
            </Button>
          ) : null}
        </form>

        {loading ? (
          <div className="flex items-center justify-center gap-2 py-10 text-sm text-muted-foreground">
            <Spinner /> Загрузка встреч…
          </div>
        ) : items.length === 0 ? (
          <p className="py-10 text-center text-sm text-muted-foreground">
            {hasFilters
              ? 'Нет встреч, подходящих под эти фильтры.'
              : 'Встреч пока нет. Они появятся, как только кто-то присоединится к этой комнате.'}
          </p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Встреча</TableHead>
                <TableHead>Начало</TableHead>
                <TableHead>Длительность</TableHead>
                <TableHead>Чат</TableHead>
                <TableHead>Записи</TableHead>
                <TableHead>Расшифровка</TableHead>
                <TableHead>Статус</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((s) => (
                <TableRow
                  key={s.id}
                  className="cursor-pointer"
                  onClick={() => navigate(`/rooms/${roomId}/sessions/${s.id}`)}
                >
                  <TableCell>
                    <div className="flex flex-col gap-1">
                      <span className={s.name ? 'font-medium' : 'text-muted-foreground'}>
                        {s.name || 'Без названия'}
                      </span>
                      {s.tags.length > 0 ? (
                        <div className="flex flex-wrap gap-1">
                          {s.tags.map((tag) => (
                            <button
                              key={tag}
                              type="button"
                              title={`Найти встречи с тегом «${tag}»`}
                              onClick={(e) => {
                                e.stopPropagation()
                                searchTag(tag)
                              }}
                            >
                              <Badge variant="outline" className="hover:text-foreground">
                                {tag}
                              </Badge>
                            </button>
                          ))}
                        </div>
                      ) : null}
                    </div>
                  </TableCell>
                  <TableCell>{formatDateTime(s.startedAt)}</TableCell>
                  <TableCell className="tabular-nums">
                    {formatDuration(sessionDurationMs(s))}
                  </TableCell>
                  <TableCell className="tabular-nums">{s.messageCount}</TableCell>
                  <TableCell className="tabular-nums">{s.recordingCount}</TableCell>
                  <TableCell>
                    {s.transcriptStatus ? (
                      <Badge variant={TRANSCRIPT_VARIANT[s.transcriptStatus] ?? 'secondary'}>
                        {transcriptStatusLabel(s.transcriptStatus)}
                      </Badge>
                    ) : (
                      <span className="text-xs text-muted-foreground">—</span>
                    )}
                  </TableCell>
                  <TableCell>
                    <Badge variant={s.status === 'live' ? 'default' : 'secondary'}>
                      {MEETING_STATUS_LABELS[s.status]}
                    </Badge>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}

        {total > 0 ? (
          <div className="flex items-center justify-between gap-3">
            <p className="text-xs text-muted-foreground">
              {from}–{to} из {total}
            </p>
            <div className="flex items-center gap-1.5">
              <Button
                variant="outline"
                size="sm"
                disabled={offset === 0 || loading}
                onClick={() => setOffset((o) => Math.max(0, o - PAGE_SIZE))}
              >
                <ChevronLeft className="h-3.5 w-3.5" />
                Назад
              </Button>
              <Button
                variant="outline"
                size="sm"
                disabled={offset + PAGE_SIZE >= total || loading}
                onClick={() => setOffset((o) => o + PAGE_SIZE)}
              >
                Вперёд
                <ChevronRight className="h-3.5 w-3.5" />
              </Button>
            </div>
          </div>
        ) : null}
      </CardContent>
    </Card>
  )
}

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-1.5">
      <Label className="text-xs text-muted-foreground">{label}</Label>
      {children}
    </div>
  )
}
