import { useEffect, useRef } from 'react'
import { useLocalParticipant } from '@livekit/components-react'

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
 *
 * The recording mirrors the LiveKit mute state: while the mic is muted the
 * recording track is disabled, so it captures silence and what is said while
 * muted is not transcribed. Recording silence (rather than pausing) keeps the
 * track's clock aligned with wall time, so the transcript timeline stays exact.
 */
export function useAudioRecorder(
  slug: string,
  chatToken: string | undefined,
  enabled: boolean,
) {
  const { isMicrophoneEnabled } = useLocalParticipant()
  const streamRef = useRef<MediaStream | null>(null)
  // Latest mute state, readable from the async start() below without re-running.
  const micEnabledRef = useRef(isMicrophoneEnabled)
  micEnabledRef.current = isMicrophoneEnabled

  useEffect(() => {
    if (!enabled || !chatToken || typeof MediaRecorder === 'undefined') {
      return
    }

    let recorder: MediaRecorder | null = null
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
      let stream: MediaStream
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
      streamRef.current = stream
      // Apply the current mute state immediately — the participant may have
      // joined muted, or toggled mute while getUserMedia was resolving.
      stream.getAudioTracks().forEach((track) => {
        track.enabled = micEnabledRef.current
      })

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
      streamRef.current?.getTracks().forEach((track) => track.stop())
      streamRef.current = null
    }
  }, [slug, chatToken, enabled])

  // Mirror LiveKit mute onto the recording track as it changes.
  useEffect(() => {
    streamRef.current?.getAudioTracks().forEach((track) => {
      track.enabled = isMicrophoneEnabled
    })
  }, [isMicrophoneEnabled])
}
