import { useEffect, useRef, useState } from 'react'
import { Send, X } from 'lucide-react'
import { toast } from 'sonner'
import { api } from '@/lib/api'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import type { RoomChat } from '@/components/room/useRoomChat'

interface Props {
  slug: string
  identity: string
  displayName: string
  chatToken: string
  chat: RoomChat
  onClose: () => void
}

/**
 * ChatPanel renders the in-room chat. The chat state itself lives in useRoomChat
 * one level up (always mounted), so the panel is purely a view — closing it no
 * longer drops incoming messages. Messages travel over LiveKit data channels for
 * realtime delivery; each is also POSTed to the backend by its sender so the
 * conversation survives in the meeting's session history. Only the sender
 * persists its own message, which keeps the stored chat free of duplicates.
 */
export function ChatPanel({ slug, identity, displayName, chatToken, chat, onClose }: Props) {
  const { chatMessages, send, isSending } = chat
  const [draft, setDraft] = useState('')
  const scrollRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    const el = scrollRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [chatMessages])

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    const body = draft.trim()
    if (!body || isSending) return
    setDraft('')
    try {
      await send(body)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось отправить сообщение')
      return
    }
    try {
      await api.postMessage(slug, { identity, name: displayName, body }, chatToken)
    } catch {
      // Non-fatal: the message was delivered live, it just won't be archived.
    }
  }

  return (
    <aside className="absolute inset-0 z-40 flex w-full flex-col border-l border-border bg-card sm:static sm:z-auto sm:w-80 sm:shrink-0">
      <div className="flex items-center justify-between border-b border-border px-4 py-3">
        <h2 className="text-sm font-semibold">Чат</h2>
        <Button variant="ghost" size="icon" onClick={onClose} title="Закрыть чат">
          <X className="h-4 w-4" />
        </Button>
      </div>

      <div ref={scrollRef} className="flex-1 space-y-3 overflow-y-auto px-4 py-3">
        {chatMessages.length === 0 ? (
          <p className="pt-6 text-center text-xs text-muted-foreground">
            Сообщений пока нет. Поздоровайтесь.
          </p>
        ) : (
          chatMessages.map((msg) => {
            const mine = msg.from?.isLocal ?? false
            const sender = msg.from?.name || msg.from?.identity || 'Гость'
            return (
              <div key={msg.id} className={cn('flex flex-col', mine && 'items-end')}>
                <span className="text-xs text-muted-foreground">
                  {mine ? 'Вы' : sender} ·{' '}
                  {new Date(msg.timestamp).toLocaleTimeString([], {
                    hour: '2-digit',
                    minute: '2-digit',
                  })}
                </span>
                <span
                  className={cn(
                    'mt-0.5 max-w-[15rem] break-words rounded-lg px-3 py-1.5 text-sm',
                    mine ? 'bg-primary text-primary-foreground' : 'bg-secondary',
                  )}
                >
                  {msg.message}
                </span>
              </div>
            )
          })
        )}
      </div>

      <form onSubmit={submit} className="flex items-center gap-2 border-t border-border px-3 py-3">
        <Input
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          placeholder="Введите сообщение"
          maxLength={2000}
          aria-label="Сообщение в чат"
        />
        <Button type="submit" size="icon" disabled={isSending || draft.trim() === ''} title="Отправить">
          <Send className="h-4 w-4" />
        </Button>
      </form>
    </aside>
  )
}
