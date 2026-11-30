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

import { getRequestRecord } from '../../api'
import { RequestRecordLookup } from '../request-record-lookup'

vi.mock('../../api', () => ({
  getRequestRecord: vi.fn(),
  downloadRequestRecord: vi.fn(),
}))

function renderLookup() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <RequestRecordLookup />
    </QueryClientProvider>
  )
}

describe('RequestRecordLookup', () => {
  beforeEach(() => {
    vi.mocked(getRequestRecord).mockReset()
    vi.mocked(getRequestRecord).mockResolvedValue({ kind: 'not_found' })
  })
  afterEach(() => useAuthStore.getState().auth.setUser(null))

  test('renders nothing for users who are not root', () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 1, username: 'a', role: ROLE.ADMIN })

    const { container } = renderLookup()

    expect(container).toBeEmptyDOMElement()
  })

  test('opens the record of the trimmed request ID when root submits the form', async () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })

    renderLookup()
    const input = screen.getByRole('textbox', {
      name: 'Look up request record by request ID',
    })
    fireEvent.change(input, { target: { value: '  req_401  ' } })
    fireEvent.submit(input)

    expect(await screen.findByText(/may have expired/)).toBeVisible()
    expect(getRequestRecord).toHaveBeenCalledWith('req_401')
  })

  test('does nothing when root submits an empty request ID', () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })

    renderLookup()
    const input = screen.getByRole('textbox', {
      name: 'Look up request record by request ID',
    })
    fireEvent.change(input, { target: { value: '   ' } })
    fireEvent.submit(input)

    expect(getRequestRecord).not.toHaveBeenCalled()
  })
})
