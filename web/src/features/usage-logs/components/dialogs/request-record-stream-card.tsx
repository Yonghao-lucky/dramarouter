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

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { cn } from '@/lib/utils'

import { isStreamEndAbnormal } from '../../lib/request-record'
import type { RequestRecordStream } from '../../types'
import { RequestRecordField } from './request-record-field'

function getEndReasonLabel(t: (key: string) => string, reason: string): string {
  switch (reason) {
    case 'done':
      return t('Completed normally')
    case 'eof':
      return t('Upstream closed the stream normally')
    case 'timeout':
      return t('Timed out')
    case 'client_gone':
      return t('Client disconnected first')
    case 'scanner_error':
      return t('Read error')
    case 'handler_stop':
      return t('Stopped by the handler')
    case 'panic':
      return t('Internal panic')
    case 'ping_fail':
      return t('Keep-alive ping failed')
    default:
      return reason
  }
}

function formatMs(value?: number): string {
  return value ? `${value} ms` : '-'
}

export function RequestRecordStreamCard(props: {
  stream: RequestRecordStream
}) {
  const { t } = useTranslation()
  const stream = props.stream
  const abnormal = isStreamEndAbnormal(stream)

  return (
    <div
      className={cn(
        'min-w-0 space-y-2 rounded-md border p-3',
        abnormal && 'border-warning/50 bg-warning/10'
      )}
    >
      <h4 className='text-sm font-semibold'>{t('Stream')}</h4>
      {abnormal && (
        <Alert className='border-warning/50'>
          <AlertTriangle className='text-warning' aria-hidden='true' />
          <AlertTitle>{t('The response may have been cut off')}</AlertTitle>
          <AlertDescription>
            {t(
              'No normal end marker was seen, or the stream did not end normally.'
            )}
          </AlertDescription>
        </Alert>
      )}
      <RequestRecordField
        label={t('End reason')}
        value={`${getEndReasonLabel(t, stream.end_reason)} (${stream.end_reason})`}
      />
      {stream.end_error && (
        <RequestRecordField
          label={t('End error')}
          value={stream.end_error}
          mono
        />
      )}
      <RequestRecordField
        label={t('Terminator seen')}
        value={stream.saw_terminator ? t('Yes') : t('No')}
      />
      <RequestRecordField
        label={t('Chunks')}
        value={String(stream.chunk_count)}
        mono
      />
      <RequestRecordField
        label={t('First chunk')}
        value={formatMs(stream.first_chunk_ms)}
        mono
      />
      <RequestRecordField
        label={t('Last chunk')}
        value={formatMs(stream.last_chunk_ms)}
        mono
      />
      <RequestRecordField
        label={t('Client disconnected')}
        value={stream.client_disconnected ? t('Yes') : t('No')}
      />
    </div>
  )
}
