import { VideoTrack, isTrackReference } from '@livekit/components-react'
import type { TrackReferenceOrPlaceholder } from '@livekit/components-react'
import { Track } from 'livekit-client'
import { Maximize2, MicOff, Minimize2, MonitorUp } from 'lucide-react'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { useParticipantFlags } from '@/components/room/useParticipantFlags'

function initials(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean)
  if (parts.length === 0) return '?'
  if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase()
  return (parts[0][0] + parts[parts.length - 1][0]).toUpperCase()
}

interface Props {
  trackRef: TrackReferenceOrPlaceholder
  compact?: boolean
  focused?: boolean
  onFocus?: () => void
  onClearFocus?: () => void
}

export function VideoTile({ trackRef, compact, focused, onFocus, onClearFocus }: Props) {
  const { participant, source } = trackRef
  const { micEnabled, speaking } = useParticipantFlags(participant)

  const isScreenShare = source === Track.Source.ScreenShare
  const hasVideo = isTrackReference(trackRef) && !trackRef.publication.isMuted
  const name = participant.name || participant.identity
  const isLocal = participant.isLocal
  const focusAction = focused && onClearFocus ? onClearFocus : onFocus

  return (
    <div
      onDoubleClick={focusAction}
      className={cn(
        'relative flex h-full w-full min-h-0 min-w-0 items-center justify-center overflow-hidden rounded-xl border bg-secondary',
        focusAction && 'cursor-pointer',
        focused ? 'border-primary ring-1 ring-primary' : speaking && !isScreenShare ? 'border-primary' : 'border-border',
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
        <div
          className={cn(
            'flex items-center justify-center rounded-full bg-primary/20 font-semibold text-primary',
            compact ? 'h-10 w-10 text-sm' : 'h-16 w-16 text-lg',
          )}
        >
          {initials(name)}
        </div>
      )}

      {focusAction ? (
        <Button
          variant="secondary"
          size="icon"
          className={cn(
            'absolute right-2 top-2 bg-black/60 text-white hover:bg-black/75 hover:text-white',
            compact && 'size-7 [&_svg]:size-3.5',
          )}
          onClick={(event) => {
            event.stopPropagation()
            focusAction()
          }}
          title={focused && onClearFocus ? 'Вернуть сетку' : 'Вывести крупно'}
          aria-label={focused && onClearFocus ? 'Вернуть сетку' : 'Вывести крупно'}
        >
          {focused && onClearFocus ? <Minimize2 /> : <Maximize2 />}
        </Button>
      ) : null}

      <div className="absolute bottom-2 left-2 flex max-w-[calc(100%-1rem)] items-center gap-1.5 rounded-md bg-black/60 px-2 py-1 text-xs text-white">
        {isScreenShare ? <MonitorUp className="h-3 w-3" /> : null}
        {!isScreenShare && !micEnabled ? <MicOff className="h-3 w-3 text-destructive" /> : null}
        <span className={cn('truncate', compact ? 'max-w-[6rem]' : 'max-w-[12rem]')}>
          {name}
          {isLocal ? ' (вы)' : ''}
          {isScreenShare ? ' — экран' : ''}
        </span>
      </div>
    </div>
  )
}
