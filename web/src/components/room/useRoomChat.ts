import { useEffect, useRef, useState } from 'react'
import { useChat } from '@livekit/components-react'
import { toast } from 'sonner'

type ChatState = ReturnType<typeof useChat>

/** RoomChat is the in-room chat state shared by the panel and the control bar. */
export interface RoomChat {
  chatMessages: ChatState['chatMessages']
  send: ChatState['send']
  isSending: boolean
  /** Messages received while the chat panel was closed. */
  unreadCount: number
}

/**
 * useRoomChat wraps LiveKit's useChat so chat keeps working whether or not the
 * chat panel is open. It MUST be mounted at all times — at the Stage level, not
 * inside the panel. That is the fix for the bug where a closed panel unmounts
 * useChat and silently drops every message until the panel is reopened.
 *
 * While the panel is closed it counts unread messages and pops a toast preview
 * (sender + text) for each incoming one; opening the panel clears the count.
 */
export function useRoomChat(panelOpen: boolean, onOpenPanel: () => void): RoomChat {
  const { chatMessages, send, isSending } = useChat()
  const [unreadCount, setUnreadCount] = useState(0)

  // How many messages have already been counted/toasted, so re-renders never
  // reprocess the same message.
  const processedRef = useRef(0)
  // Keep the latest open-panel callback without making it an effect dependency.
  const openRef = useRef(onOpenPanel)
  openRef.current = onOpenPanel

  useEffect(() => {
    if (panelOpen) {
      // The open panel already shows every message — nothing is unread.
      processedRef.current = chatMessages.length
      setUnreadCount(0)
      return
    }

    const fresh = chatMessages.slice(processedRef.current)
    processedRef.current = chatMessages.length

    const incoming = fresh.filter((m) => !(m.from?.isLocal ?? false))
    if (incoming.length === 0) return

    setUnreadCount((n) => n + incoming.length)
    for (const m of incoming) {
      const who = m.from?.name || m.from?.identity || 'Гость'
      toast.message(who, {
        description: m.message,
        action: { label: 'Открыть чат', onClick: () => openRef.current() },
      })
    }
  }, [chatMessages, panelOpen])

  return { chatMessages, send, isSending, unreadCount }
}
