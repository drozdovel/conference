import { useEffect, useState } from 'react'
import { Download, FileVideo } from 'lucide-react'
import { api } from '@/lib/api'
import type { CompositeJob, RecordingFile } from '@/lib/types'
import { cn } from '@/lib/utils'
import { buttonVariants } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'

interface Props {
  /** The completed composite-video file, or undefined when none was captured. */
  file?: RecordingFile
  /** The offline-render job, when one was queued for this meeting. The UI
   * shows a "processing" state while it's pending/processing and only falls
   * back to "no video" when there's neither a file nor a job. */
  compositeJob?: CompositeJob
}

/** SessionVideo presigns and plays a meeting's composite recording. */
export function SessionVideo({ file, compositeJob }: Props) {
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

  if (!file) {
    const status = compositeJob?.status
    if (status === 'pending' || status === 'processing') {
      return (
        <Placeholder>
          <Spinner />
          <span>{stageLabel(compositeJob)}</span>
          {compositeJob?.message ? (
            <span className="text-xs">{compositeJob.message}</span>
          ) : (
            <span className="text-xs">Готовое видео появится здесь по окончании рендера.</span>
          )}
          {compositeJob && compositeJob.progressPct > 0 ? (
            <ProgressBar pct={compositeJob.progressPct} />
          ) : null}
        </Placeholder>
      )
    }
    if (status === 'failed') {
      return (
        <Placeholder>
          <span className="text-destructive">Не удалось собрать запись.</span>
          {compositeJob?.error ? (
            <span className="text-xs">{compositeJob.error}</span>
          ) : null}
        </Placeholder>
      )
    }
    return (
      <Placeholder>
        <FileVideo className="h-6 w-6" />
        <span>Видеозаписи этой встречи нет.</span>
      </Placeholder>
    )
  }
  if (failed) {
    return (
      <Placeholder>
        <span className="text-destructive">Не удалось загрузить запись.</span>
      </Placeholder>
    )
  }
  if (!url) {
    return (
      <Placeholder>
        <Spinner />
        <span>Загрузка записи…</span>
      </Placeholder>
    )
  }
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <video
        controls
        src={url}
        className="aspect-video max-h-[70vh] w-full rounded-xl bg-black object-contain"
      />
      <a
        href={url}
        download
        className={cn(buttonVariants({ variant: 'secondary', size: 'sm' }), 'self-start')}
      >
        <Download className="h-4 w-4" />
        Скачать видео
      </a>
    </div>
  )
}

function Placeholder({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex aspect-video max-h-[70vh] w-full min-w-0 flex-col items-center justify-center gap-2 rounded-xl border border-border bg-card text-sm text-muted-foreground">
      {children}
    </div>
  )
}

function stageLabel(job?: CompositeJob): string {
  switch (job?.stage) {
    case 'waiting_for_captures':
      return 'Ждём, пока запись завершится…'
    case 'downloading':
      return 'Скачиваем дорожки…'
    case 'rendering':
      return 'Собираем видео…'
    case 'uploading':
      return 'Загружаем в хранилище…'
    default:
      return 'Запись обрабатывается…'
  }
}

function ProgressBar({ pct }: { pct: number }) {
  const clamped = Math.max(0, Math.min(100, pct))
  return (
    <div className="mt-1 h-1 w-40 overflow-hidden rounded-full bg-muted">
      <div
        className="h-full rounded-full bg-primary transition-[width] duration-500"
        style={{ width: `${clamped}%` }}
      />
    </div>
  )
}
