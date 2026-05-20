import type { ChatMessage } from '@/lib/types'
import { formatDateTime } from '@/lib/utils'

interface Props {
  chat: ChatMessage[]
}

/** SessionChat renders a meeting's in-room chat log, read-only. */
export function SessionChat({ chat }: Props) {
  if (chat.length === 0) {
    return <p className="text-sm text-muted-foreground">No chat messages were sent.</p>
  }
  return (
    <ul className="flex flex-col gap-3">
      {chat.map((m) => (
        <li key={m.id} className="text-sm">
          <span className="text-xs text-muted-foreground">
            {(m.name || m.identity || 'Guest') + ' · ' + formatDateTime(m.createdAt)}
          </span>
          <p className="break-words">{m.body}</p>
        </li>
      ))}
    </ul>
  )
}
