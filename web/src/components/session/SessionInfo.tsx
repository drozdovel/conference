import type { SessionDetail } from '@/lib/types'
import { formatDateTime, formatDuration, formatTime } from '@/lib/utils'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Separator } from '@/components/ui/separator'

interface Props {
  detail: SessionDetail
}

/** SessionInfo is the meeting's metadata panel: when it ran, how long, and how
 *  much it produced. */
export function SessionInfo({ detail }: Props) {
  const { session, recordings, chat, transcript } = detail
  const live = session.status === 'live'
  const end = session.endedAt ? new Date(session.endedAt).getTime() : Date.now()
  const durationMs = Math.max(0, end - new Date(session.startedAt).getTime())
  const recordingFiles = recordings.reduce((n, r) => n + r.files.length, 0)

  return (
    <Card className="h-full">
      <CardHeader>
        <CardTitle className="flex items-center justify-between gap-2">
          Meeting
          <Badge variant={live ? 'default' : 'secondary'}>{session.status}</Badge>
        </CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-3 text-sm">
        <Row label="Date" value={formatDateTime(session.startedAt).split(',')[0]} />
        <Row label="Started" value={formatTime(session.startedAt)} />
        <Row label="Ended" value={live ? 'In progress' : formatTime(session.endedAt)} />
        <Row label="Duration" value={formatDuration(durationMs)} />
        <Separator className="my-1" />
        <Row label="Chat messages" value={String(chat.length)} />
        <Row label="Recordings" value={String(recordingFiles)} />
        <Row
          label="Transcript"
          value={transcript ? transcript.status : 'none'}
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
