import type { Transcript } from '@/lib/types'
import { formatClock } from '@/lib/utils'

const HEADERS = ['Начало', 'Конец', 'Участник', 'Текст'] as const

/** csvCell quotes a value when it contains a comma, quote or newline,
 *  doubling any embedded quotes — per RFC 4180. */
function csvCell(value: string): string {
  return /[",\r\n]/.test(value) ? `"${value.replace(/"/g, '""')}"` : value
}

/** BOM is a UTF-8 byte-order mark — prepended so spreadsheet apps (Excel)
 *  decode the Cyrillic text as UTF-8 instead of a local code page. */
const BOM = '﻿'

/** buildTranscriptCsv renders a transcript as RFC 4180 CSV text, prefixed
 *  with a UTF-8 BOM so spreadsheet apps read the Cyrillic text correctly. */
export function buildTranscriptCsv(transcript: Transcript): string {
  const rows = transcript.segments.map((seg) =>
    [
      formatClock(seg.startMs),
      formatClock(seg.endMs),
      seg.name || seg.identity || 'Неизвестно',
      seg.text,
    ]
      .map(csvCell)
      .join(','),
  )
  return BOM + [HEADERS.join(','), ...rows].join('\r\n')
}

/** csvFileName derives a safe download name from the meeting's name,
 *  stripping characters that filesystems reject. */
function csvFileName(meetingName: string): string {
  const base = meetingName.trim() || 'Расшифровка'
  return `${base.replace(/[\\/:*?"<>|]+/g, '_').slice(0, 80)}.csv`
}

/** downloadTranscriptCsv builds the transcript CSV and prompts the browser
 *  to save it under a name derived from the meeting. */
export function downloadTranscriptCsv(transcript: Transcript, meetingName: string): void {
  const blob = new Blob([buildTranscriptCsv(transcript)], {
    type: 'text/csv;charset=utf-8',
  })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = csvFileName(meetingName)
  document.body.appendChild(link)
  link.click()
  link.remove()
  URL.revokeObjectURL(url)
}
