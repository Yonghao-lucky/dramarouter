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
import { describe, expect, test } from 'vitest'

import { mergeStream } from '../stream-merge'

function sse(...events: Array<[string | null, string]>): string {
  return events
    .map(([event, data]) =>
      event ? `event: ${event}\ndata: ${data}\n\n` : `data: ${data}\n\n`
    )
    .join('')
}

describe('mergeStream', () => {
  test('merges OpenAI Chat deltas, tool call arguments by index, finish reason and usage', () => {
    const raw = sse(
      [
        null,
        '{"choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"think "}}]}',
      ],
      [
        null,
        '{"choices":[{"index":0,"delta":{"reasoning_content":"hard","content":"Hel"}}]}',
      ],
      [null, '{"choices":[{"index":0,"delta":{"content":"lo"}}]}'],
      [
        null,
        '{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","function":{"name":"get_weather","arguments":"{\\"city\\":"}}]}}]}',
      ],
      [
        null,
        '{"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_b","function":{"name":"get_time","arguments":"{}"}}]}}]}',
      ],
      [
        null,
        '{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\\"Paris\\"}"}}]}}]}',
      ],
      [
        null,
        '{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}',
      ],
      [
        null,
        '{"choices":[],"usage":{"prompt_tokens":5,"completion_tokens":7}}',
      ],
      [null, '[DONE]']
    )

    const merged = mergeStream(raw)

    expect(merged.format).toBe('openai-chat')
    expect(merged.text).toBe('Hello')
    expect(merged.reasoning).toBe('think hard')
    expect(merged.toolCalls).toEqual([
      {
        index: 0,
        id: 'call_a',
        name: 'get_weather',
        arguments: '{"city":"Paris"}',
        argumentsValidJson: true,
      },
      {
        index: 1,
        id: 'call_b',
        name: 'get_time',
        arguments: '{}',
        argumentsValidJson: true,
      },
    ])
    expect(merged.finishReason).toBe('tool_calls')
    expect(merged.usage).toEqual({ prompt_tokens: 5, completion_tokens: 7 })
    expect(merged.sawTerminator).toBe(true)
  })

  test('merges Claude Messages text, thinking and input_json deltas with stop reason', () => {
    const raw = sse(
      [
        'message_start',
        '{"type":"message_start","message":{"usage":{"input_tokens":12,"output_tokens":1}}}',
      ],
      [
        'content_block_start',
        '{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}',
      ],
      [
        'content_block_delta',
        '{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hmm"}}',
      ],
      [
        'content_block_start',
        '{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}',
      ],
      [
        'content_block_delta',
        '{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Hi "}}',
      ],
      [
        'content_block_delta',
        '{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"there"}}',
      ],
      [
        'content_block_start',
        '{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_1","name":"search","input":{}}}',
      ],
      [
        'content_block_delta',
        '{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\\"q\\":"}}',
      ],
      [
        'content_block_delta',
        '{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\\"cats\\"}"}}',
      ],
      [
        'content_block_start',
        '{"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"toolu_2","name":"now","input":{}}}',
      ],
      ['content_block_stop', '{"type":"content_block_stop","index":3}'],
      [
        'message_delta',
        '{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":30}}',
      ],
      ['message_stop', '{"type":"message_stop"}']
    )

    const merged = mergeStream(raw)

    expect(merged.format).toBe('claude-messages')
    expect(merged.text).toBe('Hi there')
    expect(merged.reasoning).toBe('hmm')
    expect(merged.toolCalls).toEqual([
      {
        index: 2,
        id: 'toolu_1',
        name: 'search',
        arguments: '{"q":"cats"}',
        argumentsValidJson: true,
      },
      {
        index: 3,
        id: 'toolu_2',
        name: 'now',
        arguments: '{}',
        argumentsValidJson: true,
      },
    ])
    expect(merged.finishReason).toBe('tool_use')
    expect(merged.usage).toEqual({ input_tokens: 12, output_tokens: 30 })
    expect(merged.sawTerminator).toBe(true)
  })

  test('merges OpenAI Responses text, reasoning summary and function call arguments', () => {
    const raw = sse(
      [
        'response.created',
        '{"type":"response.created","response":{"status":"in_progress"}}',
      ],
      [
        'response.reasoning_summary_text.delta',
        '{"type":"response.reasoning_summary_text.delta","delta":"plan"}',
      ],
      [
        'response.output_text.delta',
        '{"type":"response.output_text.delta","delta":"Sure"}',
      ],
      [
        'response.output_text.delta',
        '{"type":"response.output_text.delta","delta":"!"}',
      ],
      [
        'response.output_item.added',
        '{"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","call_id":"call_1","name":"run","arguments":""}}',
      ],
      [
        'response.function_call_arguments.delta',
        '{"type":"response.function_call_arguments.delta","output_index":1,"delta":"{\\"cmd\\":"}',
      ],
      [
        'response.function_call_arguments.delta',
        '{"type":"response.function_call_arguments.delta","output_index":1,"delta":"\\"ls\\"}"}',
      ],
      [
        'response.completed',
        '{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":3,"output_tokens":4}}}',
      ]
    )

    const merged = mergeStream(raw)

    expect(merged.format).toBe('openai-responses')
    expect(merged.text).toBe('Sure!')
    expect(merged.reasoning).toBe('plan')
    expect(merged.toolCalls).toEqual([
      {
        index: 1,
        id: 'call_1',
        name: 'run',
        arguments: '{"cmd":"ls"}',
        argumentsValidJson: true,
      },
    ])
    expect(merged.finishReason).toBe('completed')
    expect(merged.usage).toEqual({ input_tokens: 3, output_tokens: 4 })
    expect(merged.sawTerminator).toBe(true)
  })

  test('flags tool call arguments cut off mid-JSON and reports the missing terminator', () => {
    const raw = sse([
      null,
      '{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","function":{"name":"write_file","arguments":"{\\"path\\":\\"a.txt\\",\\"content\\":\\"hel"}}]}}]}',
    ])

    const merged = mergeStream(raw)

    expect(merged.toolCalls).toHaveLength(1)
    expect(merged.toolCalls[0].arguments).toBe('{"path":"a.txt","content":"hel')
    expect(merged.toolCalls[0].argumentsValidJson).toBe(false)
    expect(merged.sawTerminator).toBe(false)
    expect(merged.finishReason).toBeUndefined()
  })

  test('skips cut-off lines from a truncated body and counts them', () => {
    const head =
      'data: {"choices":[{"index":0,"delta":{"content":"ab"}}]}\n\ndata: {"choices":[{"index":0,"del'
    const tail =
      'lta":{"content":"zz"}}]}\n\ndata: {"choices":[{"index":0,"delta":{"content":"yz"}}]}\n\ndata: [DONE]\n\n'

    const merged = mergeStream(`${head}\n${tail}`)

    expect(merged.text).toBe('abyz')
    expect(merged.skippedCount).toBe(1)
    expect(merged.sawTerminator).toBe(true)
  })

  test('returns an empty unknown result for empty input and non-SSE bodies', () => {
    const empty = mergeStream('')
    const plain = mergeStream('{"error":{"message":"bad key"}}')

    expect(empty).toEqual({
      format: 'unknown',
      text: '',
      reasoning: '',
      toolCalls: [],
      sawTerminator: false,
      eventCount: 0,
      skippedCount: 0,
    })
    expect(plain.format).toBe('unknown')
    expect(plain.eventCount).toBe(0)
  })
})
