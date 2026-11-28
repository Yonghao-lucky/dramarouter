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
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { getRequestRecord } from '../../../api'
import type { UsageLog } from '../../../data/schema'
import { DetailsDialog } from '../details-dialog'

vi.mock('../../../api', () => ({
  getRequestRecord: vi.fn(),
  downloadRequestRecord: vi.fn(),
}))

const consumeLog: UsageLog = {
  id: 1,
  user_id: 2,
  created_at: 100,
  type: 2,
  content: 'ok',
  username: 'u',
  token_name: 'k',
  model_name: 'm',
  quota: 1,
  prompt_tokens: 1,
  completion_tokens: 1,
  use_time: 1,
  is_stream: false,
  channel: 3,
  channel_name: 'c',
  token_id: 4,
  group: 'default',
  ip: '',
  request_id: 'req_log',
  upstream_request_id: '',
  other: '{}',
}

function renderDialog(log: UsageLog = consumeLog) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <DetailsDialog isAdmin log={log} open onOpenChange={() => undefined} />
    </QueryClientProvider>
  )
}

function signInAs(role: number) {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'u', role })
}

describe('DetailsDialog request record entry', () => {
  beforeEach(() => {
    vi.mocked(getRequestRecord).mockReset()
    vi.mocked(getRequestRecord).mockResolvedValue({ kind: 'not_found' })
  })
  afterEach(() => useAuthStore.getState().auth.setUser(null))

  test('hides the request record button from administrators who are not root', () => {
    signInAs(ROLE.ADMIN)

    renderDialog()

    expect(
      screen.queryByRole('button', { name: 'View request record' })
    ).not.toBeInTheDocument()
    expect(getRequestRecord).not.toHaveBeenCalled()
  })

  test('hides the request record button for a root user when the log has no request ID', () => {
    signInAs(ROLE.SUPER_ADMIN)

    renderDialog({ ...consumeLog, request_id: '' })

    expect(
      screen.queryByRole('button', { name: 'View request record' })
    ).not.toBeInTheDocument()
  })

  test('opens the viewer for the log request ID when root clicks the button', async () => {
    signInAs(ROLE.SUPER_ADMIN)

    renderDialog()
    expect(getRequestRecord).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'View request record' }))

    expect(await screen.findByText(/may have expired/)).toBeVisible()
    expect(getRequestRecord).toHaveBeenCalledWith('req_log')
  })
})
