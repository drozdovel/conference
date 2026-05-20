import { useEffect, useState } from 'react'
import { FileVideo } from 'lucide-react'
import { api } from '@/lib/api'
import type { RecordingFile } from '@/lib/types'
import { Spinner } from '@/components/ui/spinner'

interface Props {
  /** The completed composite-video file, or undefined when none was captured. */
  file?: RecordingFile
}

/** SessionVideo presigns and plays a meeting's composite recording. */
export function SessionVideo({ file }: Props) {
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
    return (
      <Placeholder>
        <FileVideo className="h-6 w-6" />
        <span>No video recording for this meeting.</span>
      </Placeholder>
    )
  }
  if (failed) {
    return (
      <Placeholder>
        <span className="text-destructive">Could not load the recording.</span>
      </Placeholder>
    )
  }
  if (!url) {
    return (
      <Placeholder>
        <Spinner />
        <span>Loading recording…</span>
      </Placeholder>
    )
  }
  return <video controls src={url} className="aspect-video w-full rounded-xl bg-black" />
}

function Placeholder({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex aspect-video w-full flex-col items-center justify-center gap-2 rounded-xl border border-border bg-card text-sm text-muted-foreground">
      {children}
    </div>
  )
}
