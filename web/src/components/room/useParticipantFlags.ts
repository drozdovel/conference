import { useEffect, useState } from 'react'
import { ParticipantEvent } from 'livekit-client'
import type { Participant } from 'livekit-client'

/** ParticipantFlags is the live mute / speaking state of one participant. */
export interface ParticipantFlags {
  micEnabled: boolean
  speaking: boolean
}

/** useParticipantFlags subscribes to one participant's mute / speaking changes
 *  and re-renders the caller whenever they change. It works for both remote and
 *  local participants, so a server-side mute initiated elsewhere is reflected
 *  the moment LiveKit reports it. */
export function useParticipantFlags(participant: Participant): ParticipantFlags {
  const [flags, setFlags] = useState<ParticipantFlags>({
    micEnabled: participant.isMicrophoneEnabled,
    speaking: participant.isSpeaking,
  })

  useEffect(() => {
    const sync = () =>
      setFlags({
        micEnabled: participant.isMicrophoneEnabled,
        speaking: participant.isSpeaking,
      })
    sync()
    participant
      .on(ParticipantEvent.TrackMuted, sync)
      .on(ParticipantEvent.TrackUnmuted, sync)
      .on(ParticipantEvent.TrackPublished, sync)
      .on(ParticipantEvent.TrackUnpublished, sync)
      .on(ParticipantEvent.IsSpeakingChanged, sync)
    return () => {
      participant
        .off(ParticipantEvent.TrackMuted, sync)
        .off(ParticipantEvent.TrackUnmuted, sync)
        .off(ParticipantEvent.TrackPublished, sync)
        .off(ParticipantEvent.TrackUnpublished, sync)
        .off(ParticipantEvent.IsSpeakingChanged, sync)
    }
  }, [participant])

  return flags
}
