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
import type { RequestRecord, RequestRecordBody } from '../../../types'

export function recordBody(
  overrides: Partial<RequestRecordBody> = {}
): RequestRecordBody {
  return { size: 0, ...overrides }
}

export function buildRequestRecord(
  overrides: Partial<RequestRecord> = {}
): RequestRecord {
  return {
    version: 1,
    overview: {
      request_id: 'req_abc',
      node: 'node-1',
      started_at: 1_700_000_000_000,
      finished_at: 1_700_000_001_500,
      duration_ms: 1500,
      method: 'POST',
      path: '/v1/chat/completions',
      client_ip: '203.0.113.7',
      user_id: 9,
      token_id: 4,
      token_name: 'prod-key',
      model: 'gpt-test',
      group: 'default',
      status: 200,
      is_stream: false,
      retry_count: 1,
    },
    client_request: {
      headers: { Authorization: ['Bearer sk-***'] },
      query: 'a=1',
      body: recordBody({
        text: '{"model":"gpt-test","stream":false}',
        content_type: 'application/json',
        size: 35,
      }),
    },
    upstream_attempts: [
      {
        attempt: 1,
        channel_id: 11,
        channel_name: 'ch-a',
        url: 'https://a.example/v1/chat/completions',
        method: 'POST',
        started_at: 1_700_000_000_100,
        duration_ms: 300,
        request_headers: {},
        request_body: recordBody({ text: '{}', size: 2 }),
        status: 502,
        response_body: recordBody({ text: 'bad gateway', size: 11 }),
      },
      {
        attempt: 2,
        channel_id: 12,
        channel_name: 'ch-b',
        url: 'https://b.example/v1/chat/completions',
        method: 'POST',
        started_at: 1_700_000_000_500,
        duration_ms: 900,
        request_headers: {},
        request_body: recordBody({ text: '{}', size: 2 }),
        status: 200,
        response_body: recordBody({ text: '{"ok":true}', size: 11 }),
      },
    ],
    client_response: {
      status: 200,
      headers: { 'Content-Type': ['application/json'] },
      body: recordBody({ text: '{"ok":true}', size: 11 }),
      written_bytes: 11,
    },
    redacted: true,
    ...overrides,
  }
}
