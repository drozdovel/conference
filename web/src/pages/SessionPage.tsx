import { useCallback, useEffect, useMemo, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { ArrowLeft } from 'lucide-react'
import { toast } from 'sonner'
import { api, ApiError } from '@/lib/api'
import type { SessionDetail } from '@/lib/types'
import { PageSpinner } from '@/components/ui/spinner'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { SessionVideo } from '@/components/session/SessionVideo'
import { SessionInfo } from '@/components/session/SessionInfo'
import { SessionTranscript } from '@/components/session/SessionTranscript'
import { SessionChat } from '@/components/session/SessionChat'

const POLL_MS = 5000

/** SessionPage reviews one meeting: its recording and metadata above, its
 *  transcript and chat log in tabs below. */
export function SessionPage() {
  const { roomId = '', sessionId = '' } = useParams()
  const [detail, setDetail] = useState<SessionDetail | null>(null)
  const [loading, setLoading] = useState(true)
  const [notFound, setNotFound] = useState(false)
  const [transcribing, setTranscribing] = useState(false)

  const load = useCallback(async () => {
    try {
      setDetail(await api.getSession(sessionId))
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) {
        setNotFound(true)
      } else {
        toast.error(err instanceof Error ? err.message : 'Failed to load session')
      }
    } finally {
      setLoading(false)
    }
  }, [sessionId])

  useEffect(() => {
    void load()
  }, [load])

  // While a transcript is still being generated, poll until it settles.
  const status = detail?.transcript?.status
  useEffect(() => {
    if (status !== 'pending' && status !== 'processing') return
    const timer = setInterval(() => void load(), POLL_MS)
    return () => clearInterval(timer)
  }, [status, load])

  const compositeVideo = useMemo(
    () =>
      detail?.recordings
        .flatMap((r) => r.files)
        .find((f) => f.kind === 'composite_video' && f.status === 'complete'),
    [detail],
  )

  async function transcribe() {
    if (transcribing) return
    setTranscribing(true)
    try {
      await api.transcribeSession(sessionId)
      toast.success('Transcription started')
      await load()
    } catch (err) {
      if (err instanceof ApiError && err.status === 501) {
        toast.error('Transcription is not configured on the server')
      } else {
        toast.error(err instanceof Error ? err.message : 'Failed to start transcription')
      }
    } finally {
      setTranscribing(false)
    }
  }

  if (loading) return <PageSpinner label="Loading session…" />

  if (notFound || !detail) {
    return (
      <div className="mx-auto max-w-4xl px-8 py-10">
        <BackLink roomId={roomId} />
        <p className="py-20 text-center text-sm text-muted-foreground">
          This session does not exist.
        </p>
      </div>
    )
  }

  return (
    <div className="mx-auto max-w-4xl px-8 py-10">
      <BackLink roomId={roomId} />

      <h1 className="mb-6 mt-4 text-2xl font-semibold tracking-tight">Session review</h1>

      <div className="grid gap-5 lg:grid-cols-[1.6fr_1fr]">
        <SessionVideo file={compositeVideo} />
        <SessionInfo detail={detail} />
      </div>

      <div className="mt-8">
        <Tabs defaultValue="transcript">
          <TabsList>
            <TabsTrigger value="transcript">Transcript</TabsTrigger>
            <TabsTrigger value="chat">Chat ({detail.chat.length})</TabsTrigger>
          </TabsList>
          <TabsContent value="transcript">
            <SessionTranscript
              transcript={detail.transcript}
              transcribing={transcribing}
              onTranscribe={transcribe}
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
      Back to room
    </Link>
  )
}
