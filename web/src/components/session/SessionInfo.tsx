import type { SessionDetail } from '@/lib/types'
import { formatDateTime, formatDuration, formatTime } from '@/lib/utils'
import { MEETING_STATUS_LABELS, TRANSCRIPT_STATUS_LABELS } from '@/lib/labels'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Separator } from '@/components/ui/separator'
import { SessionLabelEditor } from '@/components/session/SessionLabelEditor'

interface Props {
  detail: SessionDetail
  /** onSaveLabel persists an edited meeting name and tag set. */
  onSaveLabel: (input: { name: string; tags: string[] }) => Promise<void>
}

/** SessionInfo is the meeting's metadata panel: its editable label, when it
 *  ran, how long, and how much it produced. */
export function SessionInfo({ detail, onSaveLabel }: Props) {
  const { session, recordings, chat, transcript } = detail
  const live = session.status === 'live'
  const end = session.endedAt ? new Date(session.endedAt).getTime() : Date.now()
  const durationMs = Math.max(0, end - new Date(session.startedAt).getTime())
  const recordingFiles = recordings.reduce((n, r) => n + r.files.length, 0)

  return (
    <Card className="h-full">
      <CardHeader>
        <CardTitle className="flex items-center justify-between gap-2">
          Встреча
          <Badge variant={live ? 'default' : 'secondary'}>
            {MEETING_STATUS_LABELS[session.status]}
          </Badge>
        </CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-3 text-sm">
        <SessionLabelEditor
          name={session.name}
          tags={session.tags}
          onSave={onSaveLabel}
          namePlaceholder="Без названия"
        />
        <Separator className="my-1" />
        <Row label="Дата" value={formatDateTime(session.startedAt).split(',')[0]} />
        <Row label="Начало" value={formatTime(session.startedAt)} />
        <Row label="Окончание" value={live ? 'Идёт' : formatTime(session.endedAt)} />
        <Row label="Длительность" value={formatDuration(durationMs)} />
        <Separator className="my-1" />
        <Row label="Сообщений в чате" value={String(chat.length)} />
        <Row label="Записи" value={String(recordingFiles)} />
        <Row
          label="Расшифровка"
          value={transcript ? TRANSCRIPT_STATUS_LABELS[transcript.status] : 'нет'}
        />
      </CardContent>
    </Card>
  )
}

function Row({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-center justify-between gap-3">
      <span className="text-muted-foreground">{label}</span>
      <span className="font-medium tabular-nums">{value}</span>
    </div>
  )
}
