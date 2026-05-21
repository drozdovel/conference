import type { Transcript } from '@/lib/types'
import { formatClock } from '@/lib/utils'
import { TRANSCRIPT_STATUS_LABELS } from '@/lib/labels'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'

const TRANSCRIPT_VARIANT: Record<
  Transcript['status'],
  'default' | 'success' | 'destructive' | 'secondary'
> = {
  pending: 'secondary',
  processing: 'default',
  complete: 'success',
  failed: 'destructive',
}

interface Props {
  transcript?: Transcript
  transcribing: boolean
  onTranscribe: () => void
}

/** SessionTranscript renders a meeting's speaker-attributed, time-aligned
 *  transcript and offers to (re-)run transcription. */
export function SessionTranscript({ transcript, transcribing, onTranscribe }: Props) {
  const processing =
    transcript?.status === 'pending' || transcript?.status === 'processing'

  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          {transcript ? (
            <Badge variant={TRANSCRIPT_VARIANT[transcript.status]}>
              {TRANSCRIPT_STATUS_LABELS[transcript.status]}
            </Badge>
          ) : (
            <span className="text-sm text-muted-foreground">Ещё не расшифровано</span>
          )}
          {processing ? <Spinner className="text-muted-foreground" /> : null}
          {transcript?.model ? (
            <span className="text-xs text-muted-foreground">{transcript.model}</span>
          ) : null}
        </div>
        <Button size="sm" variant="outline" disabled={transcribing} onClick={onTranscribe}>
          {transcribing ? <Spinner /> : null}
          {transcript ? 'Расшифровать заново' : 'Расшифровать'}
        </Button>
      </div>

      {transcript?.error ? (
        <p className="text-xs text-destructive">{transcript.error}</p>
      ) : null}

      {!transcript ? (
        <p className="text-sm text-muted-foreground">
          Расшифровка разделяет аудио каждого участника и выстраивает его на единой шкале времени.
        </p>
      ) : transcript.segments.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          {processing ? 'Идёт расшифровка…' : 'В этой встрече не обнаружено речи.'}
        </p>
      ) : (
        <ul className="flex flex-col">
          {transcript.segments.map((seg) => (
            <li
              key={seg.id}
              className="flex gap-3 border-b border-border/60 py-2.5 text-sm last:border-0"
            >
              <span className="shrink-0 pt-0.5 font-mono text-xs tabular-nums text-muted-foreground">
                {formatClock(seg.startMs)}
              </span>
              <p className="min-w-0 break-words leading-relaxed text-foreground">
                <span className="font-medium">
                  {seg.name || seg.identity || 'Неизвестно'}:
                </span>{' '}
                {seg.text}
              </p>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
