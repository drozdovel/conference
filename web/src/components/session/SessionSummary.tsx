import { useMemo } from 'react'
import { Sparkles } from 'lucide-react'
import type { MeetingSummary, TranscriptStatus } from '@/lib/types'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'

interface Props {
  /** The summary record, when one was enqueued. Absent before the first
   *  transcription completes. */
  summary?: MeetingSummary
  /** Transcript status — drives the placeholder when no summary row exists
   *  yet but a transcript is in flight. */
  transcriptStatus?: TranscriptStatus
  /** Whether the summarize button is currently busy. */
  summarizing: boolean
  /** Manually (re-)enqueue summarization. */
  onSummarize: () => void
}

/** SessionSummary renders the AI-generated meeting summary as a Markdown
 *  block under the video. It surfaces every lifecycle state — pending,
 *  processing, complete, failed — so a viewer always knows what to expect. */
export function SessionSummary({ summary, transcriptStatus, summarizing, onSummarize }: Props) {
  const blocks = useMemo(
    () => (summary?.status === 'complete' ? renderMarkdown(summary.content) : null),
    [summary?.status, summary?.content],
  )

  const transcriptReady = transcriptStatus === 'complete'

  return (
    <section className="rounded-xl border border-border bg-card">
      <header className="flex flex-wrap items-center justify-between gap-3 border-b border-border px-4 py-3">
        <div className="flex items-center gap-2">
          <Sparkles className="h-4 w-4 text-muted-foreground" />
          <h2 className="text-sm font-semibold">Резюме встречи</h2>
        </div>
        {transcriptReady ? (
          <Button
            size="sm"
            variant="outline"
            onClick={onSummarize}
            disabled={summarizing || summary?.status === 'pending' || summary?.status === 'processing'}
          >
            {summarizing ? <Spinner /> : <Sparkles className="h-4 w-4" />}
            {summary && summary.status === 'complete' ? 'Пересоздать' : 'Сгенерировать'}
          </Button>
        ) : null}
      </header>

      <div className="px-4 py-4 text-sm">
        <Body
          summary={summary}
          transcriptStatus={transcriptStatus}
          blocks={blocks}
        />
      </div>
    </section>
  )
}

function Body({
  summary,
  transcriptStatus,
  blocks,
}: {
  summary?: MeetingSummary
  transcriptStatus?: TranscriptStatus
  blocks: React.ReactNode[] | null
}) {
  if (!summary) {
    if (transcriptStatus === 'pending' || transcriptStatus === 'processing') {
      return (
        <Placeholder>
          <Spinner />
          <span>Дождёмся расшифровки, затем сделаем резюме автоматически.</span>
        </Placeholder>
      )
    }
    if (transcriptStatus === 'complete') {
      return (
        <Placeholder>
          <span>Резюме ещё не сгенерировано. Нажмите «Сгенерировать», чтобы запустить.</span>
        </Placeholder>
      )
    }
    return (
      <Placeholder>
        <span>Резюме появится здесь после расшифровки встречи.</span>
      </Placeholder>
    )
  }

  if (summary.status === 'pending' || summary.status === 'processing') {
    return (
      <Placeholder>
        <Spinner />
        <span>Готовим резюме встречи…</span>
      </Placeholder>
    )
  }
  if (summary.status === 'failed') {
    return (
      <Placeholder>
        <span className="text-destructive">Не удалось собрать резюме.</span>
        {summary.error ? <span className="text-xs">{summary.error}</span> : null}
      </Placeholder>
    )
  }
  if (!summary.content.trim()) {
    return (
      <Placeholder>
        <span>В расшифровке не оказалось речи для резюме.</span>
      </Placeholder>
    )
  }
  return <div className="prose prose-invert max-w-none">{blocks}</div>
}

function Placeholder({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex flex-col items-center justify-center gap-2 py-8 text-center text-sm text-muted-foreground">
      {children}
    </div>
  )
}

/** renderMarkdown is a minimal Markdown -> React renderer: headings (#, ##,
 *  ###), unordered list items (- / * /  — at the start of a line), bold
 *  (**text**), and paragraph breaks on blank lines. We intentionally avoid
 *  pulling in a Markdown library — the summary content is server-generated
 *  with a constrained format and HTML in the output is escaped here. */
function renderMarkdown(src: string): React.ReactNode[] {
  const lines = src.replace(/\r\n/g, '\n').split('\n')
  const out: React.ReactNode[] = []
  let listBuffer: string[] = []
  let paragraphBuffer: string[] = []

  const flushList = () => {
    if (listBuffer.length === 0) return
    out.push(
      <ul key={`ul-${out.length}`} className="my-2 list-disc space-y-1 pl-5">
        {listBuffer.map((line, i) => (
          <li key={i}>{renderInline(line)}</li>
        ))}
      </ul>,
    )
    listBuffer = []
  }
  const flushParagraph = () => {
    if (paragraphBuffer.length === 0) return
    const text = paragraphBuffer.join(' ').trim()
    if (text) {
      out.push(
        <p key={`p-${out.length}`} className="my-2 leading-relaxed">
          {renderInline(text)}
        </p>,
      )
    }
    paragraphBuffer = []
  }
  const flushAll = () => {
    flushList()
    flushParagraph()
  }

  for (const rawLine of lines) {
    const line = rawLine.trimEnd()
    if (line.trim() === '') {
      flushAll()
      continue
    }
    const heading = /^(#{1,3})\s+(.*)$/.exec(line)
    if (heading) {
      flushAll()
      const level = heading[1].length
      const text = heading[2].trim()
      const className =
        level === 1
          ? 'mt-3 mb-2 text-base font-semibold'
          : level === 2
          ? 'mt-3 mb-1.5 text-sm font-semibold uppercase tracking-wide text-muted-foreground'
          : 'mt-2 mb-1 text-sm font-semibold'
      const key = `h-${out.length}`
      const Tag = level === 1 ? 'h2' : level === 2 ? 'h3' : 'h4'
      out.push(
        <Tag key={key} className={className}>
          {renderInline(text)}
        </Tag>,
      )
      continue
    }
    const listItem = /^\s*(?:[-*•—]|\d+\.)\s+(.*)$/.exec(line)
    if (listItem) {
      flushParagraph()
      listBuffer.push(listItem[1])
      continue
    }
    flushList()
    paragraphBuffer.push(line.trim())
  }
  flushAll()
  return out
}

/** renderInline expands inline Markdown markers: **bold** and `code`. Other
 *  characters are emitted verbatim — React already escapes them. */
function renderInline(text: string): React.ReactNode[] {
  const out: React.ReactNode[] = []
  const re = /(\*\*([^*]+)\*\*|`([^`]+)`)/g
  let last = 0
  let m: RegExpExecArray | null
  let i = 0
  while ((m = re.exec(text)) !== null) {
    if (m.index > last) {
      out.push(text.slice(last, m.index))
    }
    if (m[2] !== undefined) {
      out.push(<strong key={i++}>{m[2]}</strong>)
    } else if (m[3] !== undefined) {
      out.push(
        <code key={i++} className="rounded bg-muted px-1 py-0.5 text-xs">
          {m[3]}
        </code>,
      )
    }
    last = m.index + m[0].length
  }
  if (last < text.length) {
    out.push(text.slice(last))
  }
  return out
}
