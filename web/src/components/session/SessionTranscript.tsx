import { Download } from 'lucide-react'
import type { Transcript } from '@/lib/types'
import { formatClock } from '@/lib/utils'
import { downloadTranscriptCsv } from '@/lib/transcript-csv'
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
  /** Meeting name, used to name the downloaded CSV file. */
  meetingName: string
}

/** SessionTranscript renders a meeting's speaker-attributed, time-aligned
 *  transcript and offers to (re-)run transcription or export it as CSV. */
export function SessionTranscript({
  transcript,
  transcribing,
  onTranscribe,
  meetingName,
}: Props) {
  const processing =
    transcript?.status === 'pending' || transcript?.status === 'processing'
  const hasSegments = (transcript?.segments.length ?? 0) > 0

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
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {transcript && hasSegments ? (
            <Button
              size="sm"
              variant="outline"
              onClick={() => downloadTranscriptCsv(transcript, meetingName)}
            >
              <Download className="h-4 w-4" />
              Скачать CSV
            </Button>
          ) : null}
          <Button size="sm" variant="outline" disabled={transcribing} onClick={onTranscribe}>
            {transcribing ? <Spinner /> : null}
            {transcript ? 'Расшифровать заново' : 'Расшифровать'}
          </Button>
        </div>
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
        // Cap the transcript block; long meetings produce hundreds of
        // segments and dumping them all inline blows out the page layout.
        <div className="max-h-[28rem] overflow-y-auto rounded-md border border-border/60 bg-card/30 p-3">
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
        </div>
      )}
    </div>
  )
}
