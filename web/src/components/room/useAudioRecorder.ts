import { useEffect } from 'react'

// CHUNK_MS is how often MediaRecorder emits a chunk. Smaller chunks bound how
// much trailing audio is lost if a tab is closed before the last upload.
const CHUNK_MS = 8000

const UPLOAD_ATTEMPTS = 3

/** pickMimeType returns the first audio container MediaRecorder supports. */
function pickMimeType(): string {
  const candidates = ['audio/webm;codecs=opus', 'audio/webm', 'audio/mp4']
  for (const candidate of candidates) {
    if (MediaRecorder.isTypeSupported(candidate)) {
      return candidate
    }
  }
  return ''
}

/**
 * useAudioRecorder records the local participant's microphone in the browser
 * and streams it to the backend in ordered chunks. Post-meeting transcription
 * concatenates a participant's chunks per meeting — so audio capture never
 * touches the LiveKit egress worker (it never competes with the composite
 * video), and a participant's speech is captured from the moment they join.
 */
export function useAudioRecorder(slug: string, chatToken: string | undefined) {
  useEffect(() => {
    if (!chatToken || typeof MediaRecorder === 'undefined') {
      return
    }

    let recorder: MediaRecorder | null = null
    let stream: MediaStream | null = null
    let seq = 0
    let stopped = false

    async function upload(chunk: Blob, index: number) {
      for (let attempt = 0; attempt < UPLOAD_ATTEMPTS; attempt++) {
        try {
          const res = await fetch(`/api/v1/rooms/${slug}/audio?seq=${index}`, {
            method: 'POST',
            headers: { Authorization: `Bearer ${chatToken}` },
            body: chunk,
          })
          if (res.ok) return
          // Recording disabled or credentials rejected — retrying cannot help.
          if (res.status === 501 || res.status === 401) return
        } catch {
          // Network error — fall through to retry.
        }
        await new Promise((resolve) => setTimeout(resolve, 1000 * (attempt + 1)))
      }
      console.warn(`audio recording: chunk ${index} failed to upload`)
    }

    async function start() {
      try {
        stream = await navigator.mediaDevices.getUserMedia({ audio: true })
      } catch (err) {
        console.error('audio recording: microphone unavailable', err)
        return
      }
      if (stopped) {
        stream.getTracks().forEach((track) => track.stop())
        return
      }
      const mimeType = pickMimeType()
      recorder = new MediaRecorder(stream, mimeType ? { mimeType } : undefined)
      recorder.ondataavailable = (event) => {
        if (event.data.size > 0) {
          void upload(event.data, seq++)
        }
      }
      recorder.start(CHUNK_MS)
    }

    void start()

    return () => {
      stopped = true
      // stop() flushes one final dataavailable with the buffered tail.
      if (recorder && recorder.state !== 'inactive') {
        recorder.stop()
      }
      stream?.getTracks().forEach((track) => track.stop())
    }
  }, [slug, chatToken])
}
