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
  onToggleChat: () => void
  onToggleHostPanel: () => void
}

export function ControlBar({
  isHost,
  showHostToggle,
  chatOpen,
  unreadCount,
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
      toast.error(err instanceof Error ? err.message : 'Device action failed')
    } finally {
      setBusy(false)
    }
  }

  return (
    <footer className="flex items-center justify-center gap-2 border-t border-border px-4 py-3">
      <Button
        variant={isMicrophoneEnabled ? 'secondary' : 'destructive'}
        size="icon"
        disabled={busy}
        onClick={() => guard(() => localParticipant.setMicrophoneEnabled(!isMicrophoneEnabled))}
        title={isMicrophoneEnabled ? 'Mute' : 'Unmute'}
      >
        {isMicrophoneEnabled ? <Mic className="h-4 w-4" /> : <MicOff className="h-4 w-4" />}
      </Button>

      <Button
        variant={isCameraEnabled ? 'secondary' : 'destructive'}
        size="icon"
        disabled={busy}
        onClick={() => guard(() => localParticipant.setCameraEnabled(!isCameraEnabled))}
        title={isCameraEnabled ? 'Stop camera' : 'Start camera'}
      >
        {isCameraEnabled ? <Video className="h-4 w-4" /> : <VideoOff className="h-4 w-4" />}
      </Button>

      <Button
        variant={isScreenShareEnabled ? 'default' : 'secondary'}
        size="icon"
        disabled={busy}
        onClick={() => guard(() => localParticipant.setScreenShareEnabled(!isScreenShareEnabled))}
        title={isScreenShareEnabled ? 'Stop sharing' : 'Share screen'}
      >
        <MonitorUp className="h-4 w-4" />
      </Button>

      <div className="relative">
        <Button
          variant={chatOpen ? 'default' : 'secondary'}
          size="icon"
          onClick={onToggleChat}
          title="Chat"
        >
          <MessageSquare className="h-4 w-4" />
        </Button>
        {unreadCount > 0 && !chatOpen ? (
          <span
            className="absolute -right-1.5 -top-1.5 flex h-5 min-w-5 items-center justify-center rounded-full bg-destructive px-1 text-[10px] font-semibold text-destructive-foreground"
            aria-label={`${unreadCount} unread messages`}
          >
            {unreadCount > 9 ? '9+' : unreadCount}
          </span>
        ) : null}
      </div>

      {showHostToggle ? (
        <Button variant="secondary" size="icon" onClick={onToggleHostPanel} title="Host panel">
          <Users className="h-4 w-4" />
        </Button>
      ) : null}

      <Button
        variant="destructive"
        onClick={() => room.disconnect()}
        title="Leave"
        className="ml-2"
      >
        <PhoneOff className="h-4 w-4" />
        {isHost ? 'End for me' : 'Leave'}
      </Button>
    </footer>
  )
}
