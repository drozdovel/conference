import { VideoTrack, isTrackReference } from '@livekit/components-react'
import type { TrackReferenceOrPlaceholder } from '@livekit/components-react'
import { Track } from 'livekit-client'
import { MicOff, MonitorUp } from 'lucide-react'
import { cn } from '@/lib/utils'
import { useParticipantFlags } from '@/components/room/useParticipantFlags'

function initials(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean)
  if (parts.length === 0) return '?'
  if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase()
  return (parts[0][0] + parts[parts.length - 1][0]).toUpperCase()
}

export function VideoTile({ trackRef }: { trackRef: TrackReferenceOrPlaceholder }) {
  const { participant, source } = trackRef
  const { micEnabled, speaking } = useParticipantFlags(participant)

  const isScreenShare = source === Track.Source.ScreenShare
  const hasVideo = isTrackReference(trackRef) && !trackRef.publication.isMuted
  const name = participant.name || participant.identity
  const isLocal = participant.isLocal

  return (
    <div
      className={cn(
        'relative flex h-full w-full min-h-0 min-w-0 items-center justify-center overflow-hidden rounded-xl border bg-secondary',
        speaking && !isScreenShare ? 'border-primary' : 'border-border',
      )}
    >
      {hasVideo ? (
        <VideoTrack
          trackRef={trackRef}
          className={cn(
            'h-full w-full',
            isScreenShare ? 'object-contain' : 'object-cover',
            !isScreenShare && isLocal && 'scale-x-[-1]',
          )}
        />
      ) : (
        <div className="flex h-16 w-16 items-center justify-center rounded-full bg-primary/20 text-lg font-semibold text-primary">
          {initials(name)}
        </div>
      )}

      <div className="absolute bottom-2 left-2 flex items-center gap-1.5 rounded-md bg-black/60 px-2 py-1 text-xs text-white">
        {isScreenShare ? <MonitorUp className="h-3 w-3" /> : null}
        {!isScreenShare && !micEnabled ? <MicOff className="h-3 w-3 text-destructive" /> : null}
        <span className="max-w-[12rem] truncate">
          {name}
          {isLocal ? ' (вы)' : ''}
          {isScreenShare ? ' — экран' : ''}
        </span>
      </div>
    </div>
  )
}
