import { useCallback, useEffect, useMemo, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { ArrowLeft, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import { api, ApiError } from '@/lib/api'
import type { SessionDetail } from '@/lib/types'
import { Button } from '@/components/ui/button'
import { PageSpinner, Spinner } from '@/components/ui/spinner'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { SessionVideo } from '@/components/session/SessionVideo'
import { SessionAudio } from '@/components/session/SessionAudio'
import { SessionInfo } from '@/components/session/SessionInfo'
import { SessionProcessing } from '@/components/session/SessionProcessing'
import { SessionSummary } from '@/components/session/SessionSummary'
import { SessionTranscript } from '@/components/session/SessionTranscript'
import { SessionChat } from '@/components/session/SessionChat'

const POLL_MS = 5000

/** SessionPage reviews one meeting: its recording and metadata above, its
 *  transcript and chat log in tabs below. */
export function SessionPage() {
  const { roomId = '', sessionId = '' } = useParams()
  const navigate = useNavigate()
  const [detail, setDetail] = useState<SessionDetail | null>(null)
  const [loading, setLoading] = useState(true)
  const [notFound, setNotFound] = useState(false)
  const [transcribing, setTranscribing] = useState(false)
  const [summarizing, setSummarizing] = useState(false)
  const [deleting, setDeleting] = useState(false)

  const load = useCallback(async () => {
    try {
      setDetail(await api.getSession(sessionId))
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) {
        setNotFound(true)
      } else {
        toast.error(err instanceof Error ? err.message : 'Не удалось загрузить встречу')
      }
    } finally {
      setLoading(false)
    }
  }, [sessionId])

  useEffect(() => {
    void load()
  }, [load])

  // While a transcript, any composite render or summary is still in flight,
  // poll until it settles — the UI shows a "processing" placeholder during
  // that window and needs to know when to swap it for the real artifact.
  const audioJob = detail?.compositeJobs?.find((j) => j.kind === 'audio')
  const videoJob = detail?.compositeJobs?.find((j) => j.kind === 'video')
  const transcriptStatus = detail?.transcript?.status
  const summaryStatus = detail?.summary?.status
  const inFlight = (s?: string) => s === 'pending' || s === 'processing'
  const pending =
    inFlight(transcriptStatus) ||
    inFlight(audioJob?.status) ||
    inFlight(videoJob?.status) ||
    inFlight(summaryStatus)
  useEffect(() => {
    if (!pending) return
    const timer = setInterval(() => void load(), POLL_MS)
    return () => clearInterval(timer)
  }, [pending, load])

  const compositeVideo = useMemo(
    () =>
      detail?.recordings
        .flatMap((r) => r.files ?? [])
        .find((f) => f.kind === 'composite_video' && f.status === 'complete'),
    [detail],
  )
  const compositeAudio = useMemo(
    () =>
      detail?.recordings
        .flatMap((r) => r.files ?? [])
        .find((f) => f.kind === 'composite_audio' && f.status === 'complete'),
    [detail],
  )

  const saveLabel = useCallback(
    async ({ name, tags }: { name: string; tags: string[] }) => {
      try {
        const updated = await api.updateSession(sessionId, { name, tags })
        setDetail((d) =>
          d ? { ...d, session: { ...d.session, name: updated.name, tags: updated.tags } } : d,
        )
        toast.success('Встреча помечена')
      } catch (err) {
        toast.error(err instanceof Error ? err.message : 'Не удалось сохранить метку')
      }
    },
    [sessionId],
  )

  async function transcribe() {
    if (transcribing) return
    setTranscribing(true)
    try {
      await api.transcribeSession(sessionId)
      toast.success('Расшифровка запущена')
      await load()
    } catch (err) {
      if (err instanceof ApiError && err.status === 501) {
        toast.error('Расшифровка не настроена на сервере')
      } else {
        toast.error(err instanceof Error ? err.message : 'Не удалось запустить расшифровку')
      }
    } finally {
      setTranscribing(false)
    }
  }

  async function summarize() {
    if (summarizing) return
    setSummarizing(true)
    try {
      await api.summarizeSession(sessionId)
      toast.success('Резюме запущено')
      await load()
    } catch (err) {
      if (err instanceof ApiError && err.status === 501) {
        toast.error('Резюме не настроено на сервере')
      } else {
        toast.error(err instanceof Error ? err.message : 'Не удалось запустить резюме')
      }
    } finally {
      setSummarizing(false)
    }
  }

  async function remove() {
    if (deleting) return
    if (
      !window.confirm(
        'Удалить эту встречу? Чат, расшифровка и записи будут удалены безвозвратно.',
      )
    ) {
      return
    }
    setDeleting(true)
    try {
      await api.deleteSession(sessionId)
      toast.success('Встреча удалена')
      navigate(`/rooms/${roomId}`)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось удалить встречу')
      setDeleting(false)
    }
  }

  if (loading) return <PageSpinner label="Загрузка встречи…" />

  if (notFound || !detail) {
    return (
      <div className="mx-auto max-w-4xl px-8 py-10">
        <BackLink roomId={roomId} />
        <p className="py-20 text-center text-sm text-muted-foreground">
          Такой встречи не существует.
        </p>
      </div>
    )
  }

  return (
    <div className="mx-auto max-w-4xl px-8 py-10">
      <BackLink roomId={roomId} />

      <div className="mb-6 mt-4 flex items-start justify-between gap-4">
        <h1 className="text-2xl font-semibold tracking-tight">
          {detail.session.name || 'Просмотр встречи'}
        </h1>
        <Button
          variant="outline"
          size="sm"
          onClick={remove}
          disabled={deleting || detail.session.status === 'live'}
          title={
            detail.session.status === 'live'
              ? 'Нельзя удалить встречу, которая ещё идёт'
              : undefined
          }
          className="shrink-0 text-destructive hover:bg-destructive/10 hover:text-destructive"
        >
          {deleting ? <Spinner /> : <Trash2 className="h-4 w-4" />}
          Удалить встречу
        </Button>
      </div>

      <SessionProcessing
        audioJob={audioJob}
        videoJob={videoJob}
        transcript={detail.transcript}
        summary={detail.summary}
      />

      <div className="grid gap-5 lg:grid-cols-[1.6fr_1fr]">
        <div className="flex flex-col gap-3">
          <SessionVideo file={compositeVideo} compositeJob={videoJob} />
          <SessionAudio file={compositeAudio} job={audioJob} />
        </div>
        <SessionInfo detail={detail} onSaveLabel={saveLabel} />
      </div>

      <div className="mt-6">
        <SessionSummary
          summary={detail.summary}
          transcriptStatus={detail.transcript?.status}
          summarizing={summarizing}
          onSummarize={summarize}
        />
      </div>

      <div className="mt-8">
        <Tabs defaultValue="transcript">
          <TabsList>
            <TabsTrigger value="transcript">Расшифровка</TabsTrigger>
            <TabsTrigger value="chat">Чат ({detail.chat.length})</TabsTrigger>
          </TabsList>
          <TabsContent value="transcript">
            <SessionTranscript
              transcript={detail.transcript}
              transcribing={transcribing}
              onTranscribe={transcribe}
              meetingName={detail.session.name || 'Расшифровка'}
            />
          </TabsContent>
          <TabsContent value="chat">
            <SessionChat chat={detail.chat} />
          </TabsContent>
        </Tabs>
      </div>
    </div>
  )
}

function BackLink({ roomId }: { roomId: string }) {
  return (
    <Link
      to={`/rooms/${roomId}`}
      className="inline-flex items-center gap-1.5 text-sm text-muted-foreground transition-colors hover:text-foreground"
    >
      <ArrowLeft className="h-4 w-4" />
      Назад к комнате
    </Link>
  )
}
