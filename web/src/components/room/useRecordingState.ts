import { useEffect, useState } from 'react'
import { useRoomContext } from '@livekit/components-react'
import { RoomEvent } from 'livekit-client'

/** useRecordingState tracks the LiveKit room's server-side recording flag. */
export function useRecordingState(): boolean {
  const room = useRoomContext()
  const [recording, setRecording] = useState(room.isRecording)

  useEffect(() => {
    const update = () => setRecording(room.isRecording)
    update()
    room.on(RoomEvent.RecordingStatusChanged, update)
    return () => {
      room.off(RoomEvent.RecordingStatusChanged, update)
    }
  }, [room])

  return recording
}
