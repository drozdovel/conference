import type {
  MeetingStatus,
  RoomStatus,
  TranscriptStatus,
  UserRole,
} from '@/lib/types'

/** Russian display labels for API enum values, so the UI never shows the raw
 *  English identifiers that the API returns. */

export const ROOM_STATUS_LABELS: Record<RoomStatus, string> = {
  active: 'Активна',
  archived: 'В архиве',
}

export const MEETING_STATUS_LABELS: Record<MeetingStatus, string> = {
  live: 'Идёт',
  ended: 'Завершена',
}

export const TRANSCRIPT_STATUS_LABELS: Record<TranscriptStatus, string> = {
  pending: 'В очереди',
  processing: 'Обработка',
  complete: 'Готово',
  failed: 'Ошибка',
}

export const USER_ROLE_LABELS: Record<UserRole, string> = {
  admin: 'Администратор',
  member: 'Участник',
}

/** transcriptStatus on a session summary is a plain string that may be empty;
 *  fall back to the raw value when it is not a known status. */
export function transcriptStatusLabel(status: string): string {
  return TRANSCRIPT_STATUS_LABELS[status as TranscriptStatus] ?? status
}
