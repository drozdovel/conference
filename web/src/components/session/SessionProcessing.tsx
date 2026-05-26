import { Check, Clock, Loader2, X } from 'lucide-react'
import type { CompositeJob, MeetingSummary, Transcript } from '@/lib/types'
import { cn } from '@/lib/utils'

interface Props {
  audioJob?: CompositeJob
  videoJob?: CompositeJob
  transcript?: Transcript
  summary?: MeetingSummary
}

/** SessionProcessing surfaces the four post-meeting pipelines as a chip row
 *  on the session page. The audio mix is the fast unblocker (mixes in
 *  minutes); transcript + summary follow once the audio is done; the video
 *  composite runs independently on its own slow queue. Each chip shows the
 *  per-step stage and progress so the host never wonders "is anything
 *  happening?". The whole row hides itself once every step is complete or
 *  there is nothing to process at all. */
export function SessionProcessing({ audioJob, videoJob, transcript, summary }: Props) {
  const items: ChipState[] = [
    audioChip(audioJob),
    transcriptChip(transcript),
    summaryChip(summary),
    videoChip(videoJob),
  ].filter((c): c is ChipState => c !== null)
  if (items.length === 0) return null
  const allDone = items.every((c) => c.kind === 'done')
  if (allDone) return null
  return (
    <div className="mb-5 grid grid-cols-2 gap-2 sm:grid-cols-4">
      {items.map((c) => (
        <Chip key={c.label} state={c} />
      ))}
    </div>
  )
}

type ChipKind = 'queued' | 'processing' | 'done' | 'failed'

interface ChipState {
  label: string
  kind: ChipKind
  detail?: string
  progress?: number
}

function Chip({ state }: { state: ChipState }) {
  const tone = chipTone(state.kind)
  return (
    <div
      className={cn(
        'flex flex-col gap-1 rounded-lg border px-3 py-2 text-xs',
        tone.border,
        tone.bg,
      )}
    >
      <div className="flex items-center gap-2 font-medium">
        <ChipIcon kind={state.kind} className={tone.iconColor} />
        <span className={tone.labelColor}>{state.label}</span>
      </div>
      {state.detail ? (
        <span className="truncate text-[11px] text-muted-foreground" title={state.detail}>
          {state.detail}
        </span>
      ) : null}
      {state.kind === 'processing' && typeof state.progress === 'number' && state.progress > 0 ? (
        <div className="mt-1 h-1 w-full overflow-hidden rounded-full bg-muted">
          <div
            className="h-full rounded-full bg-primary transition-[width] duration-500"
            style={{ width: `${Math.max(0, Math.min(100, state.progress))}%` }}
          />
        </div>
      ) : null}
    </div>
  )
}

function ChipIcon({ kind, className }: { kind: ChipKind; className: string }) {
  switch (kind) {
    case 'queued':
      return <Clock className={cn('h-3.5 w-3.5', className)} />
    case 'processing':
      return <Loader2 className={cn('h-3.5 w-3.5 animate-spin', className)} />
    case 'done':
      return <Check className={cn('h-3.5 w-3.5', className)} />
    case 'failed':
      return <X className={cn('h-3.5 w-3.5', className)} />
  }
}

function chipTone(kind: ChipKind) {
  switch (kind) {
    case 'done':
      return {
        border: 'border-emerald-500/40',
        bg: 'bg-emerald-500/10',
        iconColor: 'text-emerald-500',
        labelColor: 'text-emerald-100',
      }
    case 'processing':
      return {
        border: 'border-primary/40',
        bg: 'bg-primary/10',
        iconColor: 'text-primary',
        labelColor: 'text-foreground',
      }
    case 'failed':
      return {
        border: 'border-destructive/50',
        bg: 'bg-destructive/10',
        iconColor: 'text-destructive',
        labelColor: 'text-foreground',
      }
    case 'queued':
    default:
      return {
        border: 'border-border',
        bg: 'bg-card',
        iconColor: 'text-muted-foreground',
        labelColor: 'text-muted-foreground',
      }
  }
}

function jobChip(label: string, job?: CompositeJob): ChipState | null {
  if (!job) return null
  switch (job.status) {
    case 'complete':
      return { label, kind: 'done' }
    case 'failed':
      return { label, kind: 'failed', detail: job.error || 'Ошибка' }
    case 'processing':
      return {
        label,
        kind: 'processing',
        detail: job.message || compositeStageLabel(job.stage),
        progress: job.progressPct,
      }
    case 'pending':
    default:
      return { label, kind: 'queued', detail: 'В очереди' }
  }
}

function audioChip(job?: CompositeJob): ChipState | null {
  return jobChip('Аудио', job)
}

function videoChip(job?: CompositeJob): ChipState | null {
  return jobChip('Видео', job)
}

function transcriptChip(t?: Transcript): ChipState | null {
  if (!t) return null
  switch (t.status) {
    case 'complete':
      return { label: 'Транскрипт', kind: 'done' }
    case 'failed':
      return { label: 'Транскрипт', kind: 'failed', detail: t.error || 'Ошибка' }
    case 'processing':
      return { label: 'Транскрипт', kind: 'processing', detail: 'Расшифровка…' }
    case 'pending':
    default:
      return { label: 'Транскрипт', kind: 'queued', detail: 'В очереди' }
  }
}

function summaryChip(s?: MeetingSummary): ChipState | null {
  if (!s) return null
  switch (s.status) {
    case 'complete':
      return { label: 'Резюме', kind: 'done' }
    case 'failed':
      return { label: 'Резюме', kind: 'failed', detail: s.error || 'Ошибка' }
    case 'processing':
      return { label: 'Резюме', kind: 'processing', detail: 'Готовим резюме…' }
    case 'pending':
    default:
      return { label: 'Резюме', kind: 'queued', detail: 'В очереди' }
  }
}

function compositeStageLabel(stage?: string): string {
  switch (stage) {
    case 'waiting_for_captures':
      return 'Ждём дорожки'
    case 'downloading':
      return 'Скачиваем'
    case 'rendering':
      return 'Кодируем'
    case 'uploading':
      return 'Загружаем'
    default:
      return 'Обрабатываем'
  }
}
