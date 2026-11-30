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
import { api } from '@/lib/api'

import { buildQueryParams } from './lib/query-params'
import type {
  GetLogsParams,
  GetLogsResponse,
  GetLogStatsParams,
  GetLogStatsResponse,
  GetMidjourneyLogsParams,
  GetTaskLogsParams,
  RequestRecord,
  RequestRecordLookupResult,
  UserInfo,
} from './types'

// ============================================================================
// Generic API Helpers
// ============================================================================

function buildApiPath(endpoint: string, isAdmin: boolean): string {
  return isAdmin ? endpoint : `${endpoint}/self`
}

async function fetchLogs<T>(
  endpoint: string,
  params: T,
  isAdmin: boolean
): Promise<GetLogsResponse> {
  const paramRecord = params as unknown as Record<string, unknown>
  const queryParams = buildQueryParams({
    p: paramRecord.p || 1,
    page_size: paramRecord.page_size || 20,
    ...params,
  })
  const path = buildApiPath(endpoint, isAdmin)
  const res = await api.get(`${path}?${queryParams}`)
  return res.data
}

async function fetchLogStats<T>(
  endpoint: string,
  params: T,
  isAdmin: boolean
): Promise<GetLogStatsResponse> {
  const queryParams = buildQueryParams(
    params as unknown as Record<string, unknown>
  )
  const path = buildApiPath(endpoint, isAdmin)
  const res = await api.get(`${path}/stat?${queryParams}`)
  return res.data
}

// ============================================================================
// Common Log APIs
// ============================================================================

export const getAllLogs = (params: GetLogsParams = {}) =>
  fetchLogs('/api/log', params, true)

export const getUserLogs = (
  params: Omit<GetLogsParams, 'username' | 'channel'> = {}
) => fetchLogs('/api/log', params, false)

export const getLogStats = (params: GetLogStatsParams = {}) =>
  fetchLogStats('/api/log', params, true)

export const getUserLogStats = (
  params: Omit<GetLogStatsParams, 'username' | 'channel'> = {}
) => fetchLogStats('/api/log', params, false)

/**
 * CSV download URL for the current log filters. It points at the same reader the
 * list uses, so the file obeys the caller's scope: an administrator exports all
 * users, everyone else exports only what they may already see.
 */
export function buildLogsExportUrl(
  params: GetLogsParams,
  isAdmin: boolean
): string {
  const paramRecord = params as unknown as Record<string, unknown>
  const queryParams = buildQueryParams({
    p: 1,
    page_size: 5000,
    ...params,
  })
  void paramRecord
  return `${buildApiPath('/api/log', isAdmin)}/export?${queryParams}`
}

export async function getUserInfo(
  userId: number
): Promise<{ success: boolean; message?: string; data?: UserInfo }> {
  const res = await api.get(`/api/user/${userId}`)
  return res.data
}

// ============================================================================
// MjProxy (Drawing) Logs API
// ============================================================================

export const getAllMidjourneyLogs = (params: GetMidjourneyLogsParams) =>
  fetchLogs('/api/mj', params, true)

export const getUserMidjourneyLogs = (params: GetMidjourneyLogsParams) =>
  fetchLogs('/api/mj', params, false)

// ============================================================================
// Task Logs API
// ============================================================================

export const getAllTaskLogs = (params: GetTaskLogsParams) =>
  fetchLogs('/api/task', params, true)

export const getUserTaskLogs = (params: GetTaskLogsParams) =>
  fetchLogs('/api/task', params, false)

// ============================================================================
// Request Record API (root only)
// ============================================================================

/**
 * Loads one on-disk request record. A missing record (disabled, expired or
 * cleaned up) resolves to `not_found` instead of throwing so the viewer can
 * show a friendly explanation; every other failure throws.
 */
export async function getRequestRecord(
  requestId: string
): Promise<RequestRecordLookupResult> {
  const res = await api.get<{
    success: boolean
    message?: string
    data?: RequestRecord
  }>('/api/request-record/record', {
    params: { request_id: requestId },
    disableDuplicate: true,
    skipBusinessError: true,
    skipErrorHandler: true,
    validateStatus: (status) =>
      (status >= 200 && status < 300) || status === 404,
  })
  if (res.status === 404) return { kind: 'not_found' }
  if (!res.data.success || !res.data.data) {
    throw new Error(res.data.message || 'Request failed')
  }
  return { kind: 'found', record: res.data.data }
}

/**
 * Downloads the complete record JSON. Goes through the authenticated client
 * (bearer token) instead of a bare link so it works for every sign-in method.
 */
export async function downloadRequestRecord(requestId: string): Promise<void> {
  const res = await api.get<Blob>('/api/request-record/record', {
    params: { request_id: requestId, download: 1 },
    responseType: 'blob',
    disableDuplicate: true,
    skipBusinessError: true,
  })
  const blobUrl = URL.createObjectURL(res.data)
  try {
    const anchor = document.createElement('a')
    anchor.href = blobUrl
    anchor.download = `${requestId}.json`
    anchor.click()
  } finally {
    URL.revokeObjectURL(blobUrl)
  }
}
