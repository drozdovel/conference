import type { ChatMessage } from '@/lib/types'
import { formatDateTime } from '@/lib/utils'

interface Props {
  chat: ChatMessage[]
}

/** SessionChat renders a meeting's in-room chat log, read-only. */
export function SessionChat({ chat }: Props) {
  if (chat.length === 0) {
    return <p className="text-sm text-muted-foreground">Сообщений в чате не было.</p>
  }
  return (
    <ul className="flex flex-col gap-3">
      {chat.map((m) => (
        <li key={m.id} className="text-sm">
          <span className="text-xs text-muted-foreground">
            {(m.name || m.identity || 'Гость') + ' · ' + formatDateTime(m.createdAt)}
          </span>
          <p className="break-words">{m.body}</p>
        </li>
      ))}
    </ul>
  )
}
