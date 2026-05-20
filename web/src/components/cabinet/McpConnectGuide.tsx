import { useState, type ReactNode } from 'react'
import { Check, ChevronRight, Copy, ExternalLink } from 'lucide-react'
import { toast } from 'sonner'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'

// The MCP endpoint and the HTTP API share one server: in dev that is :8080, in
// production the app's own origin. The MCP service is reachable at /mcp and the
// Swagger reference at /api/v1/docs on that same origin.
const apiBaseUrl = import.meta.env.DEV
  ? 'http://localhost:8080'
  : window.location.origin

const mcpUrl = `${apiBaseUrl}/mcp`
const docsUrl = `${apiBaseUrl}/api/v1/docs`

// The .mcp.json fragment Claude Code reads to reach the MCP service. The token
// is a literal placeholder the user replaces — it rides in the Authorization
// header on every request and is never stored on the server.
const mcpConfig = JSON.stringify(
  {
    mcpServers: {
      conference: {
        type: 'http',
        url: mcpUrl,
        headers: {
          Authorization: 'Bearer cft_ВАШ_ТОКЕН',
        },
      },
    },
  },
  null,
  2,
)

/** Code is an inline monospace token used throughout the guide. */
function Code({ children }: { children: ReactNode }) {
  return (
    <code className="rounded bg-secondary px-1 py-0.5 font-mono text-xs text-foreground">
      {children}
    </code>
  )
}

/** McpConnectGuide is a collapsible cheat-sheet: how to point Claude Code at
 *  the MCP service with a token minted above, plus a link to the API reference. */
export function McpConnectGuide() {
  const [open, setOpen] = useState(false)
  const [copied, setCopied] = useState(false)

  async function copyConfig() {
    try {
      await navigator.clipboard.writeText(mcpConfig)
      setCopied(true)
      toast.success('Фрагмент .mcp.json скопирован')
    } catch {
      toast.error('Не удалось скопировать — выделите фрагмент и скопируйте вручную')
    }
  }

  return (
    <div className="mt-4 border-t border-border pt-4">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
        className="flex w-full items-center gap-2 text-sm font-medium text-muted-foreground transition-colors hover:text-foreground"
      >
        <ChevronRight
          className={cn('h-4 w-4 transition-transform', open && 'rotate-90')}
        />
        Подключение из Claude Code
      </button>

      {open ? (
        <div className="mt-3 flex flex-col gap-3 pl-6 text-sm text-muted-foreground">
          <p>
            MCP-сервер работает как HTTP-сервис — ничего собирать или запускать
            локально не нужно. Добавьте его в конфигурацию MCP Claude Code —
            файл <Code>.mcp.json</Code> в корне проекта:
          </p>

          <div className="relative">
            <pre className="overflow-x-auto rounded-md border border-border bg-secondary py-3 pl-3 pr-12 font-mono text-xs text-foreground">
              {mcpConfig}
            </pre>
            <Button
              type="button"
              size="icon"
              variant="outline"
              className="absolute right-2 top-2 h-7 w-7"
              onClick={copyConfig}
            >
              {copied ? <Check className="text-success" /> : <Copy />}
            </Button>
          </div>

          <p>
            Замените <Code>cft_ВАШ_ТОКЕН</Code> на токен, созданный выше. Токен
            передаётся в заголовке каждого запроса и на сервере не хранится — не
            сохраняйте файл с реальным токеном в репозитории.
          </p>

          <p>
            После этого перезапустите Claude Code — инструменты
            <Code>conference</Code> загрузятся автоматически.
          </p>

          <p className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span>MCP-сервис доступен по адресу</span>
            <Code>{mcpUrl}</Code>
          </p>

          <a
            href={docsUrl}
            target="_blank"
            rel="noreferrer"
            className="inline-flex w-fit items-center gap-1.5 text-primary transition-colors hover:underline"
          >
            <ExternalLink className="h-3.5 w-3.5" />
            Открыть справочник API (Swagger)
          </a>
        </div>
      ) : null}
    </div>
  )
}
