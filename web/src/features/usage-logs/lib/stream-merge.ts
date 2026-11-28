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
export type StreamFormat =
  | 'openai-chat'
  | 'claude-messages'
  | 'openai-responses'
  | 'unknown'

export interface MergedToolCall {
  index: number
  id?: string
  name?: string
  arguments: string
  /** False when the arguments are empty or cut off mid-JSON. */
  argumentsValidJson: boolean
}

export interface MergedStream {
  format: StreamFormat
  text: string
  reasoning: string
  toolCalls: MergedToolCall[]
  finishReason?: string
  usage?: Record<string, unknown>
  /** Whether the protocol's normal end marker was seen. */
  sawTerminator: boolean
  /** Error message carried by the stream itself, if any. */
  error?: string
  /** Number of SSE data payloads that parsed as JSON objects. */
  eventCount: number
  /** Number of data payloads that could not be parsed (e.g. cut lines). */
  skippedCount: number
}

type JsonObject = Record<string, unknown>

type ToolCallDraft = {
  id?: string
  name?: string
  arguments: string
}

type MergeState = {
  result: MergedStream
  toolDrafts: Map<number, ToolCallDraft>
  claudeStoppedBlocks: Set<number>
}

const CLAUDE_EVENT_TYPES = new Set([
  'message_start',
  'content_block_start',
  'content_block_delta',
  'content_block_stop',
  'message_delta',
  'message_stop',
  'ping',
])

function isObject(value: unknown): value is JsonObject {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function asString(value: unknown): string | undefined {
  return typeof value === 'string' ? value : undefined
}

function asNumber(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) ? value : undefined
}

function isValidJson(text: string): boolean {
  if (text.trim() === '') return false
  try {
    JSON.parse(text)
    return true
  } catch {
    return false
  }
}

function extractErrorMessage(value: unknown): string | undefined {
  if (typeof value === 'string') return value
  if (!isObject(value)) return undefined
  return asString(value.message) ?? JSON.stringify(value)
}

function toolDraftAt(state: MergeState, index: number): ToolCallDraft {
  const existing = state.toolDrafts.get(index)
  if (existing) return existing
  const created: ToolCallDraft = { arguments: '' }
  state.toolDrafts.set(index, created)
  return created
}

function mergeUsage(state: MergeState, usage: unknown) {
  if (isObject(usage)) {
    state.result.usage = { ...state.result.usage, ...usage }
  }
}

function applyChatEvent(state: MergeState, event: JsonObject) {
  const result = state.result
  if (event.error !== undefined) result.error = extractErrorMessage(event.error)
  mergeUsage(state, event.usage)
  const choices = Array.isArray(event.choices) ? event.choices : []
  for (const choice of choices) {
    // Only the first choice is merged; n > 1 streams would interleave.
    if (!isObject(choice) || (asNumber(choice.index) ?? 0) !== 0) continue
    const finish = asString(choice.finish_reason)
    if (finish) result.finishReason = finish
    const delta = choice.delta
    if (!isObject(delta)) continue
    result.text += asString(delta.content) ?? ''
    result.reasoning +=
      asString(delta.reasoning_content) ?? asString(delta.reasoning) ?? ''
    const calls = Array.isArray(delta.tool_calls) ? delta.tool_calls : []
    for (const call of calls) {
      if (!isObject(call)) continue
      const draft = toolDraftAt(state, asNumber(call.index) ?? 0)
      const fn = isObject(call.function) ? call.function : {}
      draft.id ??= asString(call.id)
      draft.name ??= asString(fn.name)
      draft.arguments += asString(fn.arguments) ?? ''
    }
  }
}

function applyClaudeEvent(state: MergeState, event: JsonObject) {
  const result = state.result
  const type = asString(event.type)
  const index = asNumber(event.index) ?? 0
  const delta = isObject(event.delta) ? event.delta : {}
  if (type === 'message_start' && isObject(event.message)) {
    mergeUsage(state, event.message.usage)
  } else if (type === 'content_block_start') {
    const block = isObject(event.content_block) ? event.content_block : {}
    if (block.type !== 'tool_use' && block.type !== 'server_tool_use') return
    const draft = toolDraftAt(state, index)
    draft.id ??= asString(block.id)
    draft.name ??= asString(block.name)
  } else if (type === 'content_block_delta') {
    if (delta.type === 'text_delta') result.text += asString(delta.text) ?? ''
    if (delta.type === 'thinking_delta') {
      result.reasoning += asString(delta.thinking) ?? ''
    }
    if (delta.type === 'input_json_delta') {
      toolDraftAt(state, index).arguments += asString(delta.partial_json) ?? ''
    }
  } else if (type === 'content_block_stop') {
    state.claudeStoppedBlocks.add(index)
  } else if (type === 'message_delta') {
    const stopReason = asString(delta.stop_reason)
    if (stopReason) result.finishReason = stopReason
    mergeUsage(state, event.usage)
  } else if (type === 'message_stop') {
    result.sawTerminator = true
  }
}

function applyResponsesEvent(state: MergeState, event: JsonObject) {
  const result = state.result
  const type = asString(event.type)
  const index = asNumber(event.output_index) ?? 0
  const delta = asString(event.delta) ?? ''
  if (type === 'response.output_text.delta') {
    result.text += delta
  } else if (
    type === 'response.reasoning_summary_text.delta' ||
    type === 'response.reasoning_text.delta'
  ) {
    result.reasoning += delta
  } else if (
    type === 'response.function_call_arguments.delta' ||
    type === 'response.custom_tool_call_input.delta'
  ) {
    toolDraftAt(state, index).arguments += delta
  } else if (
    type === 'response.output_item.added' ||
    type === 'response.output_item.done'
  ) {
    const item = isObject(event.item) ? event.item : {}
    if (item.type !== 'function_call' && item.type !== 'custom_tool_call') {
      return
    }
    const draft = toolDraftAt(state, index)
    draft.id ??= asString(item.call_id) ?? asString(item.id)
    draft.name ??= asString(item.name)
    if (type === 'response.output_item.done' && draft.arguments === '') {
      draft.arguments = asString(item.arguments) ?? asString(item.input) ?? ''
    }
  } else if (type === 'response.function_call_arguments.done') {
    const draft = toolDraftAt(state, index)
    if (draft.arguments === '') {
      draft.arguments = asString(event.arguments) ?? ''
    }
  } else if (
    type === 'response.completed' ||
    type === 'response.incomplete' ||
    type === 'response.failed'
  ) {
    const response = isObject(event.response) ? event.response : {}
    mergeUsage(state, response.usage)
    if (type === 'response.completed') {
      result.sawTerminator = true
      result.finishReason = asString(response.status) ?? 'completed'
    } else if (type === 'response.incomplete') {
      const details = isObject(response.incomplete_details)
        ? response.incomplete_details
        : {}
      result.finishReason = asString(details.reason) ?? 'incomplete'
    } else {
      result.finishReason = 'failed'
      result.error = extractErrorMessage(response.error)
    }
  }
}

/**
 * Merges raw SSE chunks of an LLM streaming response into the final text,
 * reasoning and tool calls. Supports OpenAI Chat, Claude Messages and OpenAI
 * Responses streams and auto-detects which one it is. Payloads that are not
 * valid JSON (for example the cut edges of a truncated body) are skipped and
 * counted in `skippedCount`.
 */
export function mergeStream(raw: string): MergedStream {
  const state: MergeState = {
    result: {
      format: 'unknown',
      text: '',
      reasoning: '',
      toolCalls: [],
      sawTerminator: false,
      eventCount: 0,
      skippedCount: 0,
    },
    toolDrafts: new Map(),
    claudeStoppedBlocks: new Set(),
  }
  const result = state.result

  for (const line of raw.split(/\r?\n/)) {
    if (!line.startsWith('data:')) continue
    const payload = line.slice(5).trim()
    if (payload === '') continue
    if (payload === '[DONE]') {
      result.sawTerminator = true
      continue
    }
    let event: unknown
    try {
      event = JSON.parse(payload)
    } catch {
      result.skippedCount += 1
      continue
    }
    if (!isObject(event)) {
      result.skippedCount += 1
      continue
    }
    result.eventCount += 1

    const type = asString(event.type)
    let format: StreamFormat = 'unknown'
    if (type?.startsWith('response.')) {
      format = 'openai-responses'
    } else if (type && CLAUDE_EVENT_TYPES.has(type)) {
      format = 'claude-messages'
    } else if (
      Array.isArray(event.choices) ||
      event.object === 'chat.completion.chunk'
    ) {
      format = 'openai-chat'
    }
    if (result.format === 'unknown') result.format = format

    if (format === 'openai-chat') applyChatEvent(state, event)
    if (format === 'claude-messages') applyClaudeEvent(state, event)
    if (format === 'openai-responses') applyResponsesEvent(state, event)
    // Claude and Responses streams report failures as a bare `error` event.
    if (format === 'unknown' && event.error !== undefined) {
      result.error ??= extractErrorMessage(event.error)
    }
  }

  result.toolCalls = [...state.toolDrafts.entries()]
    .sort((a, b) => a[0] - b[0])
    .map(([index, draft]) => {
      // Claude sends no input_json_delta for tools called without arguments.
      const noArguments =
        draft.arguments === '' && state.claudeStoppedBlocks.has(index)
      const argumentsText = noArguments ? '{}' : draft.arguments
      return {
        index,
        id: draft.id,
        name: draft.name,
        arguments: argumentsText,
        argumentsValidJson: isValidJson(argumentsText),
      }
    })
  return result
}
