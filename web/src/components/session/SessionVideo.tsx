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
          <span>Запись обрабатывается…</span>
          <span className="text-xs">Готовое видео появится здесь по окончании рендера.</span>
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
