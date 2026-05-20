import { useState } from 'react'
import {
  LiveKitRoom,
  RoomAudioRenderer,
  useTracks,
} from '@livekit/components-react'
import { Track } from 'livekit-client'
import { Circle } from 'lucide-react'
import type { JoinResponse } from '@/lib/types'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { VideoTile } from '@/components/room/VideoTile'
import { ControlBar } from '@/components/room/ControlBar'
import { ChatPanel } from '@/components/room/ChatPanel'
import { HostPanel } from '@/components/room/HostPanel'
import { useRecordingState } from '@/components/room/useRecordingState'
import { useRoomChat } from '@/components/room/useRoomChat'
import type { JoinOptions } from '@/components/room/PreJoin'

interface Props {
  session: JoinResponse
  options: JoinOptions
  hostRoomId: string | null
  onLeave: () => void
}

export function Conference({ session, options, hostRoomId, onLeave }: Props) {
  const [left, setLeft] = useState(false)

  if (left) {
    return (
      <div className="flex min-h-screen flex-col items-center justify-center gap-4 px-6 text-center">
        <h1 className="text-xl font-semibold tracking-tight">You left the room</h1>
        <p className="max-w-sm text-sm text-muted-foreground">
          Thanks for joining “{session.roomTitle}”.
        </p>
        <Button onClick={onLeave}>Back to lobby</Button>
      </div>
    )
  }

  return (
    <LiveKitRoom
      token={session.token}
      serverUrl={session.wsUrl}
      connect
      audio={options.microphone}
      video={options.camera}
      onDisconnected={() => setLeft(true)}
      className="flex h-screen flex-col bg-background"
    >
      <Stage session={session} hostRoomId={hostRoomId} />
      <RoomAudioRenderer />
    </LiveKitRoom>
  )
}

function Stage({
  session,
  hostRoomId,
}: {
  session: JoinResponse
  hostRoomId: string | null
}) {
  const [hostPanelOpen, setHostPanelOpen] = useState(false)
  const [chatOpen, setChatOpen] = useState(false)
  const recording = useRecordingState()
  // Mounted unconditionally so incoming chat is never missed while the panel
  // is closed — it only counts unread messages and toasts a preview instead.
  const chat = useRoomChat(chatOpen, () => setChatOpen(true))

  const tracks = useTracks(
    [
      { source: Track.Source.Camera, withPlaceholder: true },
      { source: Track.Source.ScreenShare, withPlaceholder: false },
    ],
    { onlySubscribed: false },
  )

  return (
    <>
      <header className="flex items-center justify-between gap-3 border-b border-border px-4 py-3">
        <div className="min-w-0">
          <h1 className="truncate text-sm font-medium">{session.roomTitle}</h1>
          <p className="text-xs text-muted-foreground">
            {tracks.length} {tracks.length === 1 ? 'participant' : 'participants'}
          </p>
        </div>
        {recording ? (
          <span className="flex items-center gap-1.5 rounded-full bg-destructive/15 px-2.5 py-1 text-xs font-medium text-destructive">
            <Circle className="h-2 w-2 animate-pulse fill-current" />
            Recording
          </span>
        ) : null}
      </header>

      <main className="flex min-h-0 flex-1">
        <VideoGrid count={tracks.length}>
          {tracks.map((track) => (
            <VideoTile
              key={`${track.participant.identity}:${track.source}:${track.publication?.trackSid ?? 'cam'}`}
              trackRef={track}
            />
          ))}
        </VideoGrid>
        {session.isHost && hostRoomId ? (
          <HostPanel
            roomId={hostRoomId}
            open={hostPanelOpen}
            onClose={() => setHostPanelOpen(false)}
          />
        ) : null}
        {chatOpen ? (
          <ChatPanel
            slug={session.roomName}
            identity={session.identity}
            displayName={session.displayName}
            chat={chat}
            onClose={() => setChatOpen(false)}
          />
        ) : null}
      </main>

      <ControlBar
        isHost={session.isHost}
        showHostToggle={session.isHost && hostRoomId !== null}
        chatOpen={chatOpen}
        unreadCount={chat.unreadCount}
        onToggleChat={() => setChatOpen((v) => !v)}
        onToggleHostPanel={() => setHostPanelOpen((v) => !v)}
      />
    </>
  )
}

/** VideoGrid lays tiles out in a responsive grid sized to the participant count. */
function VideoGrid({ count, children }: { count: number; children: React.ReactNode }) {
  const columns = count <= 1 ? 1 : count <= 4 ? 2 : count <= 9 ? 3 : 4
  return (
    <div className="min-h-0 flex-1 overflow-y-auto p-4">
      <div
        className={cn('grid h-full content-center gap-3', {
          'grid-cols-1': columns === 1,
          'grid-cols-1 sm:grid-cols-2': columns === 2,
          'grid-cols-2 sm:grid-cols-3': columns === 3,
          'grid-cols-2 sm:grid-cols-4': columns === 4,
        })}
      >
        {children}
      </div>
    </div>
  )
}
