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
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import {
  clearRequestRecords,
  getRequestRecordStatus,
  updateSystemOption,
} from '../../api'
import { SettingsPageProvider } from '../../components/settings-page-context'
import type { RequestRecordStatus } from '../../types'
import {
  RequestRecordSection,
  type RequestRecordSettingValues,
} from '../request-record-section'

vi.mock('../../api', () => ({
  getRequestRecordStatus: vi.fn(),
  clearRequestRecords: vi.fn(),
  updateSystemOption: vi.fn(),
}))
vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn(), info: vi.fn() },
}))

const defaults: RequestRecordSettingValues = {
  enabled: false,
  record_response_body: true,
  retention_days: 7,
  max_total_gb: 300,
  min_free_disk_gb: 50,
  max_body_mb: 5,
  memory_budget_mb: 512,
  redact_headers: true,
}

const baseStatus: RequestRecordStatus = {
  enabled: true,
  dir: '/data/request-records',
  used_bytes: 150 * 1024 ** 3,
  file_count: 1234,
  oldest_at: 1_700_000_000,
  written: 9000,
  dropped: 3,
  write_failures: 0,
  paused: false,
  paused_reason: '',
  memory_used_bytes: 1024 * 1024,
  disk_total_bytes: 1000 * 1024 ** 3,
  disk_free_bytes: 400 * 1024 ** 3,
  last_error: '',
  queue_length: 0,
  max_total_bytes: 300 * 1024 ** 3,
  retention_seconds: 7 * 24 * 3600,
}

let actionsContainer: HTMLDivElement

beforeEach(() => {
  actionsContainer = document.createElement('div')
  document.body.appendChild(actionsContainer)
  vi.mocked(getRequestRecordStatus).mockResolvedValue({
    success: true,
    data: baseStatus,
  })
  vi.mocked(clearRequestRecords).mockResolvedValue({
    success: true,
    data: { removed_bytes: 2048 },
  })
  vi.mocked(updateSystemOption).mockResolvedValue({
    success: true,
    message: '',
  })
})
afterEach(() => actionsContainer.remove())

function renderSection() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <SettingsPageProvider actionsContainer={actionsContainer}>
        <RequestRecordSection defaultValues={defaults} />
      </SettingsPageProvider>
    </QueryClientProvider>
  )
}

describe('RequestRecordSection settings form', () => {
  test('warns about privacy only while recording is switched on', () => {
    renderSection()
    expect(screen.queryByText(/privacy and compliance/)).not.toBeInTheDocument()

    fireEvent.click(
      screen.getByRole('switch', { name: 'Enable request records' })
    )

    expect(screen.getByText(/privacy and compliance/)).toBeVisible()
  })

  test('shows a clear-text risk alert when header redaction is switched off', () => {
    renderSection()
    expect(screen.queryByText(/stored in clear text/)).not.toBeInTheDocument()

    fireEvent.click(
      screen.getByRole('switch', { name: 'Redact sensitive headers' })
    )

    expect(screen.getByText(/stored in clear text/)).toBeVisible()
  })

  test('saves a changed number under the request_record_setting option key', async () => {
    renderSection()

    fireEvent.change(screen.getByLabelText('Retention (days)'), {
      target: { value: '14' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() =>
      expect(updateSystemOption).toHaveBeenCalledWith({
        key: 'request_record_setting.retention_days',
        value: 14,
      })
    )
    expect(updateSystemOption).toHaveBeenCalledTimes(1)
  })

  test('rejects a retention above 90 days without saving', async () => {
    renderSection()

    fireEvent.change(screen.getByLabelText('Retention (days)'), {
      target: { value: '100' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))

    expect(
      await screen.findByText('Enter a whole number between 1 and 90')
    ).toBeVisible()
    expect(updateSystemOption).not.toHaveBeenCalled()
  })
})

describe('RequestRecordStatusPanel', () => {
  test('shows usage against the limit and the write counters', async () => {
    renderSection()

    expect(await screen.findByText('150.0 GB / 300.0 GB')).toBeVisible()
    expect(screen.getByText('50%')).toBeVisible()
    expect(screen.getByText('1234')).toBeVisible()
    expect(screen.getByText('9000')).toBeVisible()
  })

  test('highlights a paused recorder with its reason and the last error', async () => {
    vi.mocked(getRequestRecordStatus).mockResolvedValue({
      success: true,
      data: {
        ...baseStatus,
        paused: true,
        paused_reason: 'free disk space below 50 GB',
        write_failures: 2,
        last_error: 'write /data: no space left',
      },
    })

    renderSection()

    expect(
      await screen.findByText(
        'Recording is paused: free disk space below 50 GB'
      )
    ).toBeVisible()
    expect(
      screen.getByText('Last error: write /data: no space left')
    ).toBeVisible()
  })

  test('asks for confirmation before clearing and does nothing on cancel', async () => {
    renderSection()
    await screen.findByText('1234')

    fireEvent.click(screen.getByRole('button', { name: 'Clear all records' }))
    const dialog = await screen.findByRole('alertdialog')
    expect(clearRequestRecords).not.toHaveBeenCalled()

    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))

    await waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    )
    expect(clearRequestRecords).not.toHaveBeenCalled()
  })

  test('clears every record only after the confirmation is accepted', async () => {
    renderSection()
    await screen.findByText('1234')

    fireEvent.click(screen.getByRole('button', { name: 'Clear all records' }))
    const dialog = await screen.findByRole('alertdialog')
    fireEvent.click(
      within(dialog).getByRole('button', { name: 'Clear all records' })
    )

    await waitFor(() => expect(clearRequestRecords).toHaveBeenCalledTimes(1))
  })
})
