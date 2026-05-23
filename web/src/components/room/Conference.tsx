import { useEffect, useState } from 'react'
import {
  LiveKitRoom,
  RoomAudioRenderer,
  useTracks,
} from '@livekit/components-react'
import type { TrackReferenceOrPlaceholder } from '@livekit/components-react'
import { ScreenSharePresets, Track, VideoPresets } from 'livekit-client'
import { ChevronLeft, ChevronRight, Circle } from 'lucide-react'
import type { JoinResponse } from '@/lib/types'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { VideoTile } from '@/components/room/VideoTile'
import { ControlBar } from '@/components/room/ControlBar'
import { ChatPanel } from '@/components/room/ChatPanel'
import { HostPanel } from '@/components/room/HostPanel'
import { SessionLabelButton } from '@/components/room/SessionLabelButton'
import { useRecordingState } from '@/components/room/useRecordingState'
import { useRoomChat } from '@/components/room/useRoomChat'
import { useAudioRecorder } from '@/components/room/useAudioRecorder'
import { useLobby } from '@/components/room/useLobby'
import type { JoinOptions } from '@/components/room/PreJoin'

interface Props {
  session: JoinResponse
  options: JoinOptions
  onLeave: () => void
}

// Camera publishing: two simulcast layers — high (720p, ~1.5 Mbps) and mid
// (540p, ~600 kbps). Live viewers stay adaptive between the two — a phone on
// 3G drops to 540p, a desktop on cable gets 720p. Track egress (which can't
// signal a layer preference) ends up on the lowest published layer — 540p
// instead of the default low's ~180p — so the recording's camera tile is
// noticeably better than the LiveKit default. dynacast stays off so both
// layers are always being forwarded, regardless of who is watching.
//
// The genuine fix for "adaptive live AND 720p recording at the same time" is
// a Chrome-based egress (TrackComposite/RoomComposite) which can subscribe at
// high quality — at ~2-3 cores per recording, which defeats the whole point
// of moving off the live composite. The two-layer trade is the right balance
// for the MVP.
const roomOptions = {
  adaptiveStream: true,
  dynacast: false,
  publishDefaults: {
    videoEncoding: VideoPresets.h720.encoding,
    videoSimulcastLayers: [VideoPresets.h540],
    screenShareEncoding: ScreenSharePresets.h1080fps30.encoding,
  },
}

export function Conference({ session, options, onLeave }: Props) {
  const [left, setLeft] = useState(false)

  if (left) {
    return (
      <div className="flex min-h-screen flex-col items-center justify-center gap-4 px-6 text-center">
        <h1 className="text-xl font-semibold tracking-tight">Вы покинули комнату</h1>
        <p className="max-w-sm text-sm text-muted-foreground">
          Спасибо за участие в «{session.roomTitle}».
        </p>
        <Button onClick={onLeave}>Назад в зал ожидания</Button>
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
      options={roomOptions}
      onDisconnected={() => setLeft(true)}
      // h-dvh (not h-screen): the dynamic viewport height excludes the mobile
      // browser's address bar, so the control bar stays on-screen.
      className="flex h-dvh flex-col bg-background"
    >
      <Stage session={session} />
      <RoomAudioRenderer />
    </LiveKitRoom>
  )
}

function Stage({ session }: { session: JoinResponse }) {
  // A host carries a room-scoped token that authorizes the /host control API;
  // it is the single gate for the host panel and its toggle.
  const hostToken = session.isHost ? session.hostToken : undefined
  const [hostPanelOpen, setHostPanelOpen] = useState(false)
  const [chatOpen, setChatOpen] = useState(false)
  const [tilePage, setTilePage] = useState(0)
  const [focusedTrackKey, setFocusedTrackKey] = useState<string | null>(null)
  const recording = useRecordingState()
  // Mounted unconditionally so incoming chat is never missed while the panel
  // is closed — it only counts unread messages and toasts a preview instead.
  const chat = useRoomChat(chatOpen, () => setChatOpen(true))
  // Record this participant's microphone in the browser and stream it to the
  // backend in chunks — the audio source for "tracks"-mode transcription.
  // Disabled in "composite" mode, where the composite video is transcribed.
  useAudioRecorder(session.roomName, session.chatToken, session.recordAudio)
  // Mounted unconditionally too, so a guest's arrival chimes and the waiting
  // count updates even while the host panel is closed.
  const lobby = useLobby(hostToken)

  const tracks = useTracks(
    [
      { source: Track.Source.Camera, withPlaceholder: true },
      { source: Track.Source.ScreenShare, withPlaceholder: false },
    ],
    { onlySubscribed: false },
  )
  const focusedTrack = focusedTrackKey
    ? tracks.find((track) => trackKey(track) === focusedTrackKey)
    : undefined
  const tilesPerPage = 16
  const totalPages = Math.max(1, Math.ceil(tracks.length / tilesPerPage))
  const page = Math.min(tilePage, totalPages - 1)
  const visibleTracks = tracks.slice(page * tilesPerPage, (page + 1) * tilesPerPage)

  useEffect(() => {
    if (focusedTrackKey && !focusedTrack) {
      setFocusedTrackKey(null)
    }
  }, [focusedTrack, focusedTrackKey])

  return (
    <>
      <header className="flex items-center justify-between gap-2 border-b border-border px-3 py-3 sm:gap-3 sm:px-4">
        <div className="min-w-0">
          <h1 className="truncate text-sm font-medium">{session.roomTitle}</h1>
          <p className="text-xs text-muted-foreground">
            {tracks.length} {tracks.length === 1 ? 'участник' : 'участников'}
          </p>
        </div>
        <div className="flex shrink-0 items-center gap-1 sm:gap-2">
          {!focusedTrack && totalPages > 1 ? (
            <div className="flex items-center gap-1">
              <Button
                variant="ghost"
                size="icon"
                disabled={page === 0}
                onClick={() => setTilePage((v) => Math.max(0, v - 1))}
                title="Предыдущая страница участников"
              >
                <ChevronLeft className="h-4 w-4" />
              </Button>
              <span className="w-10 text-center text-xs text-muted-foreground">
                {page + 1}/{totalPages}
              </span>
              <Button
                variant="ghost"
                size="icon"
                disabled={page >= totalPages - 1}
                onClick={() => setTilePage((v) => Math.min(totalPages - 1, v + 1))}
                title="Следующая страница участников"
              >
                <ChevronRight className="h-4 w-4" />
              </Button>
            </div>
          ) : null}
          {recording ? (
            <span className="flex items-center gap-1.5 rounded-full bg-destructive/15 px-2 py-1 text-xs font-medium text-destructive sm:px-2.5">
              <Circle className="h-2 w-2 animate-pulse fill-current" />
              <span className="hidden sm:inline">Идёт запись…</span>
            </span>
          ) : null}
          {hostToken ? <SessionLabelButton hostToken={hostToken} /> : null}
        </div>
      </header>

      <main className="relative flex min-h-0 flex-1">
        {focusedTrack && focusedTrackKey ? (
          <FocusedVideoStage
            tracks={tracks}
            focusedTrack={focusedTrack}
            focusedTrackKey={focusedTrackKey}
            onFocusTrack={setFocusedTrackKey}
            onClearFocus={() => setFocusedTrackKey(null)}
          />
        ) : (
          <VideoGrid count={visibleTracks.length}>
            {visibleTracks.map((track) => {
              const key = trackKey(track)
              return (
                <VideoTile
                  key={key}
                  trackRef={track}
                  onFocus={() => setFocusedTrackKey(key)}
                />
              )
            })}
          </VideoGrid>
        )}
        {hostToken ? (
          <HostPanel
            hostToken={hostToken}
            lobby={lobby}
            open={hostPanelOpen}
            onClose={() => setHostPanelOpen(false)}
          />
        ) : null}
        {chatOpen ? (
          <ChatPanel
            slug={session.roomName}
            identity={session.identity}
            displayName={session.displayName}
            chatToken={session.chatToken}
            chat={chat}
            onClose={() => setChatOpen(false)}
          />
        ) : null}
      </main>

      <ControlBar
        isHost={session.isHost}
        showHostToggle={!!hostToken}
        chatOpen={chatOpen}
        unreadCount={chat.unreadCount}
        hostPanelOpen={hostPanelOpen}
        lobbyCount={lobby.requests.length}
        onToggleChat={() => setChatOpen((v) => !v)}
        onToggleHostPanel={() => setHostPanelOpen((v) => !v)}
      />
    </>
  )
}

function trackKey(track: TrackReferenceOrPlaceholder): string {
  return `${track.participant.identity}:${track.source}:${track.publication?.trackSid ?? 'cam'}`
}

function FocusedVideoStage({
  tracks,
  focusedTrack,
  focusedTrackKey,
  onFocusTrack,
  onClearFocus,
}: {
  tracks: TrackReferenceOrPlaceholder[]
  focusedTrack: TrackReferenceOrPlaceholder
  focusedTrackKey: string
  onFocusTrack: (key: string) => void
  onClearFocus: () => void
}) {
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3 p-4">
      <div className="min-h-0 flex-1">
        <VideoTile trackRef={focusedTrack} focused onClearFocus={onClearFocus} />
      </div>
      <div className="grid h-24 shrink-0 auto-cols-[minmax(7rem,10rem)] grid-flow-col gap-2 overflow-x-auto pb-1">
        {tracks.map((track) => {
          const key = trackKey(track)
          return (
            <VideoTile
              key={key}
              trackRef={track}
              compact
              focused={key === focusedTrackKey}
              onFocus={() => onFocusTrack(key)}
            />
          )
        })}
      </div>
    </div>
  )
}

/** VideoGrid lays tiles out in a grid that always fits within the stage: the
 *  column count tracks the participant count and auto-rows-fr splits the
 *  available height into equal rows, so tiles shrink to the window with even
 *  padding instead of overflowing it. */
function VideoGrid({ count, children }: { count: number; children: React.ReactNode }) {
  const columns = count <= 1 ? 1 : count <= 4 ? 2 : count <= 9 ? 3 : 4
  return (
    <div className="min-h-0 flex-1 overflow-hidden p-4">
      <div
        className={cn('grid h-full auto-rows-fr gap-3', {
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
