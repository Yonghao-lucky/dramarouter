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
import { AlertTriangle } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { formatByteSize, formatTimestampToDate } from '@/lib/format'
import { cn } from '@/lib/utils'

import {
  getHttpStatusVariant,
  isUpstreamAttemptFailed,
} from '../../lib/request-record'
import { formatTaskRequestDuration } from '../../lib/task-request-metrics-format'
import type { RequestRecord, RequestRecordUpstreamAttempt } from '../../types'
import { RequestRecordBodyView } from './request-record-body'
import { RequestRecordField } from './request-record-field'
import { RequestRecordHeadersTable } from './request-record-headers'
import { RequestRecordStreamCard } from './request-record-stream-card'

export function RequestRecordOverviewPanel(props: { record: RequestRecord }) {
  const { t } = useTranslation()
  const record = props.record
  const overview = record.overview

  return (
    <div className='space-y-3'>
      {overview.any_body_truncated && (
        <Alert className='border-warning/50 bg-warning/10'>
          <AlertTriangle className='text-warning' aria-hidden='true' />
          <AlertDescription>
            {t(
              'Some bodies in this record were truncated to fit the size limit.'
            )}
          </AlertDescription>
        </Alert>
      )}
      <div className='space-y-1.5 rounded-md border p-3'>
        <RequestRecordField
          label={t('Request ID')}
          value={overview.request_id}
          mono
        />
        <RequestRecordField label={t('Node')} value={overview.node} mono />
        <RequestRecordField
          label={t('Started at')}
          value={formatTimestampToDate(overview.started_at, 'milliseconds')}
          mono
        />
        <RequestRecordField
          label={t('Finished at')}
          value={formatTimestampToDate(overview.finished_at, 'milliseconds')}
          mono
        />
        <RequestRecordField
          label={t('Duration')}
          value={formatTaskRequestDuration(overview.duration_ms)}
          mono
        />
        <RequestRecordField
          label={t('Request')}
          value={`${overview.method} ${overview.path}`}
          mono
        />
        <RequestRecordField
          label={t('Client IP')}
          value={overview.client_ip}
          mono
        />
        <RequestRecordField
          label={t('User ID')}
          value={overview.user_id ? String(overview.user_id) : '-'}
          mono
        />
        <RequestRecordField
          label={t('Token')}
          value={
            overview.token_id
              ? `#${overview.token_id}${overview.token_name ? ` (${overview.token_name})` : ''}`
              : '-'
          }
          mono
        />
        <RequestRecordField
          label={t('Model')}
          value={overview.model || '-'}
          mono
        />
        <RequestRecordField
          label={t('Group')}
          value={overview.group || '-'}
          mono
        />
        <RequestRecordField
          label={t('Status')}
          value={String(overview.status)}
          mono
        />
        <RequestRecordField
          label={t('Streaming')}
          value={overview.is_stream ? t('Yes') : t('No')}
        />
        <RequestRecordField
          label={t('Retries')}
          value={String(overview.retry_count)}
          mono
        />
        <RequestRecordField
          label={t('Headers redacted')}
          value={record.redacted ? t('Yes') : t('No')}
        />
      </div>
      {record.stream && <RequestRecordStreamCard stream={record.stream} />}
      {record.notes && record.notes.length > 0 && (
        <div className='space-y-1 rounded-md border p-3'>
          <h4 className='text-sm font-semibold'>{t('Notes')}</h4>
          <ul className='list-disc ps-4 text-xs'>
            {record.notes.map((note) => (
              <li key={note} className='break-all'>
                {note}
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  )
}

export function RequestRecordClientRequestPanel(props: {
  record: RequestRecord
}) {
  const { t } = useTranslation()
  const request = props.record.client_request
  const overview = props.record.overview

  return (
    <div className='space-y-4'>
      <div className='space-y-1.5 rounded-md border p-3'>
        <RequestRecordField
          label={t('Request')}
          value={`${overview.method} ${overview.path}`}
          mono
        />
        {request.query && (
          <RequestRecordField label={t('Query')} value={request.query} mono />
        )}
      </div>
      <RequestRecordHeadersTable
        title={t('Request headers')}
        headers={request.headers}
      />
      <RequestRecordBodyView title={t('Request body')} body={request.body} />
    </div>
  )
}

function UpstreamAttemptPanel(props: {
  attempt: RequestRecordUpstreamAttempt
  isStream: boolean
}) {
  const { t } = useTranslation()
  const attempt = props.attempt

  return (
    <div className='space-y-4'>
      {attempt.error && (
        <Alert variant='destructive'>
          <AlertTriangle aria-hidden='true' />
          <AlertDescription className='break-all'>
            {attempt.error}
          </AlertDescription>
        </Alert>
      )}
      <div className='space-y-1.5 rounded-md border p-3'>
        <RequestRecordField
          label={t('Channel')}
          value={`#${attempt.channel_id}${attempt.channel_name ? ` (${attempt.channel_name})` : ''}`}
          mono
        />
        <RequestRecordField
          label={t('Request')}
          value={`${attempt.method} ${attempt.url}`}
          mono
        />
        <RequestRecordField
          label={t('Started at')}
          value={formatTimestampToDate(attempt.started_at, 'milliseconds')}
          mono
        />
        <RequestRecordField
          label={t('First byte')}
          value={attempt.first_byte_ms ? `${attempt.first_byte_ms} ms` : '-'}
          mono
        />
        <RequestRecordField
          label={t('Duration')}
          value={formatTaskRequestDuration(attempt.duration_ms)}
          mono
        />
        <RequestRecordField
          label={t('Status')}
          value={
            attempt.status === 0 ? t('No response') : String(attempt.status)
          }
          mono
        />
        {attempt.proto && (
          <RequestRecordField
            label={t('Protocol')}
            value={attempt.proto}
            mono
          />
        )}
      </div>
      <RequestRecordHeadersTable
        title={t('Upstream request headers')}
        headers={attempt.request_headers}
      />
      <RequestRecordBodyView
        title={t('Upstream request body')}
        body={attempt.request_body}
      />
      <RequestRecordHeadersTable
        title={t('Upstream response headers')}
        headers={attempt.response_headers}
      />
      <RequestRecordBodyView
        title={t('Upstream response body')}
        body={attempt.response_body}
        stream={props.isStream}
      />
    </div>
  )
}

export function RequestRecordUpstreamPanel(props: { record: RequestRecord }) {
  const { t } = useTranslation()
  const attempts = props.record.upstream_attempts

  if (attempts.length === 0) {
    return (
      <p className='text-muted-foreground text-sm'>
        {t('No upstream request was made for this request.')}
      </p>
    )
  }

  return (
    <Tabs defaultValue={String(attempts[0].attempt)}>
      <TabsList className='max-w-full flex-wrap justify-start group-data-horizontal/tabs:h-auto'>
        {attempts.map((attempt) => (
          <TabsTrigger
            key={attempt.attempt}
            value={String(attempt.attempt)}
            className={cn(
              isUpstreamAttemptFailed(attempt) && 'text-destructive'
            )}
          >
            {`#${attempt.attempt} ${attempt.channel_name || `#${attempt.channel_id}`} · ${attempt.status === 0 ? t('No response') : attempt.status}`}
          </TabsTrigger>
        ))}
      </TabsList>
      {attempts.map((attempt) => (
        <TabsContent
          key={attempt.attempt}
          value={String(attempt.attempt)}
          className='min-w-0'
        >
          <UpstreamAttemptPanel
            attempt={attempt}
            isStream={props.record.overview.is_stream}
          />
        </TabsContent>
      ))}
    </Tabs>
  )
}

export function RequestRecordResponsePanel(props: { record: RequestRecord }) {
  const { t } = useTranslation()
  const response = props.record.client_response
  const lessThanBody = response.written_bytes < response.body.size

  return (
    <div className='space-y-4'>
      <div className='space-y-1.5 rounded-md border p-3'>
        <RequestRecordField
          label={t('Status')}
          value={
            <StatusBadge
              variant={getHttpStatusVariant(response.status)}
              copyable={false}
            >
              {response.status}
            </StatusBadge>
          }
        />
        <RequestRecordField
          label={t('Bytes written to client')}
          value={formatByteSize(response.written_bytes)}
          mono
        />
        {lessThanBody && (
          <p className='text-warning text-xs'>
            {t(
              'Fewer bytes were written to the client than the recorded body size.'
            )}
          </p>
        )}
      </div>
      <RequestRecordHeadersTable
        title={t('Response headers')}
        headers={response.headers}
      />
      <RequestRecordBodyView
        title={t('Response body')}
        body={response.body}
        stream={props.record.overview.is_stream}
      />
    </div>
  )
}
