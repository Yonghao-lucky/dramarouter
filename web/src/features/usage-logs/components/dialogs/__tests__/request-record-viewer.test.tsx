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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { downloadRequestRecord, getRequestRecord } from '../../../api'
import { RequestRecordViewer } from '../request-record-viewer'
import { buildRequestRecord, recordBody } from './request-record-fixtures'

vi.mock('../../../api', () => ({
  getRequestRecord: vi.fn(),
  downloadRequestRecord: vi.fn(),
}))

function renderViewer(requestId = 'req_abc') {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <RequestRecordViewer
        requestId={requestId}
        open
        onOpenChange={() => undefined}
      />
    </QueryClientProvider>
  )
}

describe('RequestRecordViewer', () => {
  beforeEach(() => {
    vi.mocked(getRequestRecord).mockReset()
    vi.mocked(downloadRequestRecord).mockReset()
  })

  test('explains a missing record as disabled, expired or cleaned up', async () => {
    vi.mocked(getRequestRecord).mockResolvedValue({ kind: 'not_found' })

    renderViewer()

    expect(
      await screen.findByText(/may not have been enabled, may have expired/)
    ).toBeVisible()
    expect(
      screen.queryByRole('tab', { name: 'Overview' })
    ).not.toBeInTheDocument()
  })

  test('shows the head, the omitted byte count and the tail of a truncated body', async () => {
    vi.mocked(getRequestRecord).mockResolvedValue({
      kind: 'found',
      record: buildRequestRecord({
        client_request: {
          headers: {},
          body: recordBody({
            text: 'HEAD-PART',
            tail: 'TAIL-PART',
            size: 5 * 1024 * 1024,
            truncated: true,
            omitted_bytes: 2 * 1024 * 1024,
          }),
        },
      }),
    })

    renderViewer()
    fireEvent.click(await screen.findByRole('tab', { name: 'Client Request' }))

    expect(await screen.findByText('HEAD-PART')).toBeVisible()
    expect(screen.getByText('TAIL-PART')).toBeVisible()
    expect(screen.getByText('2.0 MB omitted in the middle')).toBeVisible()
  })

  test('pretty-prints JSON bodies and keeps redacted header values as they are', async () => {
    vi.mocked(getRequestRecord).mockResolvedValue({
      kind: 'found',
      record: buildRequestRecord(),
    })

    renderViewer()
    fireEvent.click(await screen.findByRole('tab', { name: 'Client Request' }))

    expect(await screen.findByText('Bearer sk-***')).toBeVisible()
    expect(
      screen.getByText(
        (_, element) =>
          element?.tagName === 'PRE' &&
          element.textContent ===
            '{\n  "model": "gpt-test",\n  "stream": false\n}'
      )
    ).toBeVisible()
  })

  test('labels every upstream retry with its channel and status code', async () => {
    vi.mocked(getRequestRecord).mockResolvedValue({
      kind: 'found',
      record: buildRequestRecord(),
    })

    renderViewer()
    fireEvent.click(await screen.findByRole('tab', { name: 'Upstream' }))

    expect(
      await screen.findByRole('tab', { name: '#1 ch-a · 502' })
    ).toBeVisible()
    expect(screen.getByRole('tab', { name: '#2 ch-b · 200' })).toBeVisible()
    expect(screen.getByText('bad gateway')).toBeVisible()
  })

  test('warns that a stream without terminator may be cut off', async () => {
    vi.mocked(getRequestRecord).mockResolvedValue({
      kind: 'found',
      record: buildRequestRecord({
        overview: { ...buildRequestRecord().overview, is_stream: true },
        stream: {
          end_reason: 'client_gone',
          saw_terminator: false,
          chunk_count: 3,
          client_disconnected: true,
        },
      }),
    })

    renderViewer()

    expect(
      await screen.findByText('The response may have been cut off')
    ).toBeVisible()
    expect(
      screen.getByText('Client disconnected first (client_gone)')
    ).toBeVisible()
  })

  test('does not warn about a stream that ended normally with a terminator', async () => {
    vi.mocked(getRequestRecord).mockResolvedValue({
      kind: 'found',
      record: buildRequestRecord({
        stream: { end_reason: 'done', saw_terminator: true, chunk_count: 3 },
      }),
    })

    renderViewer()

    expect(await screen.findByText('Completed normally (done)')).toBeVisible()
    expect(
      screen.queryByText('The response may have been cut off')
    ).not.toBeInTheDocument()
  })

  test('switches a streaming response body between raw chunks and the merged result', async () => {
    const sse =
      'data: {"choices":[{"index":0,"delta":{"content":"Hel"}}]}\n\n' +
      'data: {"choices":[{"index":0,"delta":{"content":"lo"}}]}\n\n' +
      'data: [DONE]\n\n'
    vi.mocked(getRequestRecord).mockResolvedValue({
      kind: 'found',
      record: buildRequestRecord({
        overview: { ...buildRequestRecord().overview, is_stream: true },
        client_response: {
          status: 200,
          headers: {},
          body: recordBody({ text: sse, size: sse.length }),
          written_bytes: sse.length,
        },
      }),
    })

    renderViewer()
    fireEvent.click(await screen.findByRole('tab', { name: 'Response' }))
    fireEvent.click(await screen.findByRole('tab', { name: 'Merged result' }))

    expect(await screen.findByText('Hello')).toBeVisible()
    expect(screen.getByText('Terminator seen')).toBeVisible()
  })

  test('warns that the merged result is incomplete when the stream body was truncated', async () => {
    vi.mocked(getRequestRecord).mockResolvedValue({
      kind: 'found',
      record: buildRequestRecord({
        overview: { ...buildRequestRecord().overview, is_stream: true },
        client_response: {
          status: 200,
          headers: {},
          body: recordBody({
            text: 'data: {"choices":[{"index":0,"delta":{"content":"A"}}]}\n\n',
            tail: 'data: [DONE]\n\n',
            size: 9_000_000,
            truncated: true,
            omitted_bytes: 8_999_000,
          }),
          written_bytes: 9_000_000,
        },
      }),
    })

    renderViewer()
    fireEvent.click(await screen.findByRole('tab', { name: 'Response' }))
    fireEvent.click(await screen.findByRole('tab', { name: 'Merged result' }))

    expect(
      await screen.findByText(
        'The middle of this body was omitted, so the merged result is incomplete.'
      )
    ).toBeVisible()
  })

  test('explains why a body was not stored', async () => {
    vi.mocked(getRequestRecord).mockResolvedValue({
      kind: 'found',
      record: buildRequestRecord({
        client_request: {
          headers: {},
          body: recordBody({ skipped: 'multipart', size: 4096 }),
        },
      }),
    })

    renderViewer()
    fireEvent.click(await screen.findByRole('tab', { name: 'Client Request' }))

    expect(
      await screen.findByText(
        'Not stored: multipart/form-data uploads are not recorded.'
      )
    ).toBeVisible()
  })

  test('downloads the complete record by its request ID', async () => {
    vi.mocked(getRequestRecord).mockResolvedValue({
      kind: 'found',
      record: buildRequestRecord(),
    })
    vi.mocked(downloadRequestRecord).mockResolvedValue(undefined)

    renderViewer()
    fireEvent.click(
      await screen.findByRole('button', { name: 'Download complete JSON' })
    )

    expect(downloadRequestRecord).toHaveBeenCalledWith('req_abc')
  })
})
