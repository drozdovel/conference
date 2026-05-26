import { useEffect, useState } from 'react'
import { Download, FileAudio } from 'lucide-react'
import { api } from '@/lib/api'
import type { CompositeJob, RecordingFile } from '@/lib/types'
import { cn } from '@/lib/utils'
import { buttonVariants } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'

interface Props {
  /** The completed composite-audio MP3, or undefined when it hasn't landed
   * yet (audio job still queued/processing or the meeting captured no audio). */
  file?: RecordingFile
  /** The audio-render job, used to distinguish "still processing" from
   * "this meeting has no audio at all". */
  job?: CompositeJob
}

/** SessionAudio renders the audio-mix tile: a downloadable MP3 the moment the
 *  audio composite lands. The audio mix finishes in minutes — well before the
 *  video composite — so this is the first downloadable artifact the host
 *  reliably gets out of every meeting. */
export function SessionAudio({ file, job }: Props) {
  const [url, setUrl] = useState<string | null>(null)
  const [failed, setFailed] = useState(false)

  useEffect(() => {
    setUrl(null)
    setFailed(false)
    if (!file) return
    let active = true
    api
      .recordingUrl(file.id)
      .then((r) => active && setUrl(r.url))
      .catch(() => active && setFailed(true))
    return () => {
      active = false
    }
  }, [file])

  if (file) {
    if (failed) {
      return (
        <Tile>
          <span className="text-destructive">Не удалось загрузить ссылку.</span>
        </Tile>
      )
    }
    if (!url) {
      return (
        <Tile>
          <Spinner />
          <span>Готовим ссылку…</span>
        </Tile>
      )
    }
    return (
      <Tile>
        <div className="flex items-center gap-2">
          <FileAudio className="h-4 w-4 text-emerald-500" />
          <span className="font-medium text-foreground">Аудио готово</span>
        </div>
        <audio controls src={url} className="w-full" />
        <a
          href={url}
          download
          className={cn(buttonVariants({ variant: 'secondary', size: 'sm' }), 'self-start')}
        >
          <Download className="h-4 w-4" />
          Скачать аудио (mp3)
        </a>
      </Tile>
    )
  }

  // No file yet — show progress based on the audio job's state.
  const status = job?.status
  if (status === 'pending' || status === 'processing') {
    return (
      <Tile>
        <div className="flex items-center gap-2">
          <Spinner />
          <span>Готовим аудио…</span>
        </div>
        {job?.message ? (
          <span className="text-xs text-muted-foreground">{job.message}</span>
        ) : null}
      </Tile>
    )
  }
  if (status === 'failed') {
    return (
      <Tile>
        <span className="text-destructive">Не удалось собрать аудио.</span>
        {job?.error ? <span className="text-xs">{job.error}</span> : null}
      </Tile>
    )
  }
  if (!job) return null
  return (
    <Tile>
      <FileAudio className="h-5 w-5 text-muted-foreground" />
      <span>Аудиозаписи нет.</span>
    </Tile>
  )
}

function Tile({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-2 rounded-xl border border-border bg-card px-4 py-3 text-sm text-muted-foreground">
      {children}
    </div>
  )
}
