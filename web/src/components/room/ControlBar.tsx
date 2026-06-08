import { useState } from 'react'
import { useLocalParticipant, useRoomContext } from '@livekit/components-react'
import {
  MessageSquare,
  Mic,
  MicOff,
  MonitorUp,
  PhoneOff,
  Users,
  Video,
  VideoOff,
} from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'

interface Props {
  isHost: boolean
  showHostToggle: boolean
  chatOpen: boolean
  unreadCount: number
  hostPanelOpen: boolean
  /** Guests waiting in the lobby — badged on the host-panel toggle. */
  lobbyCount: number
  onToggleChat: () => void
  onToggleHostPanel: () => void
}

export function ControlBar({
  isHost,
  showHostToggle,
  chatOpen,
  unreadCount,
  hostPanelOpen,
  lobbyCount,
  onToggleChat,
  onToggleHostPanel,
}: Props) {
  const room = useRoomContext()
  const { localParticipant, isMicrophoneEnabled, isCameraEnabled, isScreenShareEnabled } =
    useLocalParticipant()
  const [busy, setBusy] = useState(false)

  async function guard(action: () => Promise<unknown>) {
    if (busy) return
    setBusy(true)
    try {
      await action()
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось выполнить действие с устройством')
    } finally {
      setBusy(false)
    }
  }

  return (
    <footer className="flex flex-wrap items-center justify-center gap-1.5 border-t border-border px-2 py-3 sm:gap-2 sm:px-4">
      <Button
        variant={isMicrophoneEnabled ? 'secondary' : 'destructive'}
        size="icon"
        disabled={busy}
        onClick={() => guard(() => localParticipant.setMicrophoneEnabled(!isMicrophoneEnabled))}
        title={isMicrophoneEnabled ? 'Выключить микрофон' : 'Включить микрофон'}
      >
        {isMicrophoneEnabled ? <Mic className="h-4 w-4" /> : <MicOff className="h-4 w-4" />}
      </Button>

      <Button
        variant={isCameraEnabled ? 'secondary' : 'destructive'}
        size="icon"
        disabled={busy}
        onClick={() => guard(() => localParticipant.setCameraEnabled(!isCameraEnabled))}
        title={isCameraEnabled ? 'Выключить камеру' : 'Включить камеру'}
      >
        {isCameraEnabled ? <Video className="h-4 w-4" /> : <VideoOff className="h-4 w-4" />}
      </Button>

      <Button
        variant={isScreenShareEnabled ? 'default' : 'secondary'}
        size="icon"
        disabled={busy}
        // audio: true requests the tab/system audio alongside the video, so a
        // user demoing a video or call shares its sound too — the browser shows
        // a "Share audio" checkbox in the picker. The captured track arrives as
        // Track.Source.ScreenShareAudio and is played by RoomAudioRenderer.
        onClick={() =>
          guard(() => localParticipant.setScreenShareEnabled(!isScreenShareEnabled, { audio: true }))
        }
        title={isScreenShareEnabled ? 'Остановить демонстрацию' : 'Демонстрация экрана'}
      >
        <MonitorUp className="h-4 w-4" />
      </Button>

      <div className="relative">
        <Button
          variant={chatOpen ? 'default' : 'secondary'}
          size="icon"
          onClick={onToggleChat}
          title="Чат"
        >
          <MessageSquare className="h-4 w-4" />
        </Button>
        {unreadCount > 0 && !chatOpen ? (
          <span
            className="absolute -right-1.5 -top-1.5 flex h-5 min-w-5 items-center justify-center rounded-full bg-destructive px-1 text-[10px] font-semibold text-destructive-foreground"
            aria-label={`Непрочитанных сообщений: ${unreadCount}`}
          >
            {unreadCount > 9 ? '9+' : unreadCount}
          </span>
        ) : null}
      </div>

      {showHostToggle ? (
        <div className="relative">
          <Button
            variant={hostPanelOpen ? 'default' : 'secondary'}
            size="icon"
            onClick={onToggleHostPanel}
            title="Панель ведущего"
          >
            <Users className="h-4 w-4" />
          </Button>
          {lobbyCount > 0 && !hostPanelOpen ? (
            <span
              className="absolute -right-1.5 -top-1.5 flex h-5 min-w-5 items-center justify-center rounded-full bg-destructive px-1 text-[10px] font-semibold text-destructive-foreground"
              aria-label={`Гостей в ожидании: ${lobbyCount}`}
            >
              {lobbyCount > 9 ? '9+' : lobbyCount}
            </span>
          ) : null}
        </div>
      ) : null}

      <Button
        variant="destructive"
        onClick={() => room.disconnect()}
        title={isHost ? 'Выйти' : 'Покинуть'}
        className="ml-1 sm:ml-2"
      >
        <PhoneOff className="h-4 w-4" />
        <span className="hidden sm:inline">{isHost ? 'Выйти' : 'Покинуть'}</span>
      </Button>
    </footer>
  )
}
