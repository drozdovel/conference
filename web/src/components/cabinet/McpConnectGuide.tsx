import { useState, type ReactNode } from 'react'
import { Check, ChevronRight, Copy, ExternalLink } from 'lucide-react'
import { toast } from 'sonner'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'

// The MCP binary calls the Conference API directly, so it needs a reachable
// base URL. A dev build serves the SPA from Vite while the API listens on
// :8080; a production build is served from the API's own origin.
const apiBaseUrl = import.meta.env.DEV
  ? 'http://localhost:8080'
  : window.location.origin

const docsUrl = `${apiBaseUrl}/api/v1/docs`

// The .mcp.json Claude Code reads to launch the server. Built from an object so
// the literal ${CONFERENCE_API_TOKEN} placeholder survives untouched — the
// secret stays in the environment, never in the file.
const mcpConfig = JSON.stringify(
  {
    mcpServers: {
      conference: {
        command: './bin/mcp',
        env: {
          CONFERENCE_API_URL: apiBaseUrl,
          CONFERENCE_API_TOKEN: '${CONFERENCE_API_TOKEN}',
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

/** McpConnectGuide is a collapsible cheat-sheet: how to point Claude Code's MCP
 *  server at this company with a token minted above, plus the API address and a
 *  link to the Swagger reference. */
export function McpConnectGuide() {
  const [open, setOpen] = useState(false)
  const [copied, setCopied] = useState(false)

  async function copyConfig() {
    try {
      await navigator.clipboard.writeText(mcpConfig)
      setCopied(true)
      toast.success('.mcp.json snippet copied')
    } catch {
      toast.error('Could not copy — select the snippet and copy it manually')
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
        Connecting from Claude Code
      </button>

      {open ? (
        <div className="mt-3 flex flex-col gap-3 pl-6 text-sm text-muted-foreground">
          <p>
            Build the MCP server once with <Code>make mcp-build</Code>, then register it
            for Claude Code in a <Code>.mcp.json</Code> at your repository root:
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
            Export a token created above as <Code>CONFERENCE_API_TOKEN</Code> in your
            shell, then restart Claude Code — the <Code>conference</Code> tools load
            automatically.
          </p>

          <p className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span>MCP reaches this server at</span>
            <Code>{apiBaseUrl}</Code>
          </p>

          <a
            href={docsUrl}
            target="_blank"
            rel="noreferrer"
            className="inline-flex w-fit items-center gap-1.5 text-primary transition-colors hover:underline"
          >
            <ExternalLink className="h-3.5 w-3.5" />
            Open the API reference (Swagger)
          </a>
        </div>
      ) : null}
    </div>
  )
}
