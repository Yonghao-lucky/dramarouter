/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import type {
  RequestRecordBody,
  RequestRecordStream,
  RequestRecordUpstreamAttempt,
} from '../types'

/** Bodies above this size are shown as-is instead of being pretty-printed. */
const MAX_PRETTY_PRINT_CHARACTERS = 2_000_000

/**
 * A stream that did not end with a normal terminator, or whose end reason is
 * neither `done` nor `eof`, may have been cut short.
 */
export function isStreamEndAbnormal(stream: RequestRecordStream): boolean {
  if (!stream.saw_terminator) return true
  return stream.end_reason !== 'done' && stream.end_reason !== 'eof'
}

/**
 * Pretty-prints JSON text; anything that does not parse (or is too large to
 * format cheaply) is returned unchanged.
 */
export function prettyPrintJson(text: string): string {
  if (text.length > MAX_PRETTY_PRINT_CHARACTERS) return text
  const trimmed = text.trimStart()
  if (!trimmed.startsWith('{') && !trimmed.startsWith('[')) return text
  try {
    return JSON.stringify(JSON.parse(text), null, 2)
  } catch {
    return text
  }
}

/**
 * Text to copy for a body: the whole text, or head and tail joined by a
 * marker when the middle was omitted.
 */
export function getRequestRecordBodyCopyText(body: RequestRecordBody): string {
  const head = body.text ?? ''
  if (!body.truncated) return head
  return `${head}\n... [${body.omitted_bytes ?? 0} bytes omitted] ...\n${body.tail ?? ''}`
}

/** Maps an HTTP status code to a badge variant; 0 means no response. */
export function getHttpStatusVariant(
  status: number
): 'success' | 'warning' | 'danger' | 'neutral' {
  if (status >= 200 && status < 400) return 'success'
  if (status >= 400 && status < 500) return 'warning'
  if (status >= 500 || status === 0) return 'danger'
  return 'neutral'
}

/** An attempt failed when it got no response, an error status or a transport error. */
export function isUpstreamAttemptFailed(
  attempt: RequestRecordUpstreamAttempt
): boolean {
  return attempt.status === 0 || attempt.status >= 400 || Boolean(attempt.error)
}
