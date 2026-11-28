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
import { useQuery } from '@tanstack/react-query'
import { AlertTriangle, Download } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { downloadRequestRecord, getRequestRecord } from '../../api'
import { getHttpStatusVariant } from '../../lib/request-record'
import { formatTaskRequestDuration } from '../../lib/task-request-metrics-format'
import type { RequestRecord } from '../../types'
import {
  RequestRecordClientRequestPanel,
  RequestRecordOverviewPanel,
  RequestRecordResponsePanel,
  RequestRecordUpstreamPanel,
} from './request-record-panels'

function RequestRecordSummary(props: { record: RequestRecord }) {
  const { t } = useTranslation()
  const [downloading, setDownloading] = useState(false)
  const overview = props.record.overview
  const lastAttempt = props.record.upstream_attempts.at(-1)

  const handleDownload = async () => {
    setDownloading(true)
    try {
      await downloadRequestRecord(overview.request_id)
    } catch {
      toast.error(t('Failed to download the record'))
    } finally {
      setDownloading(false)
    }
  }

  return (
    <div className='flex flex-wrap items-center gap-2'>
      <StatusBadge
        variant={getHttpStatusVariant(overview.status)}
        copyable={false}
      >
        {overview.status}
      </StatusBadge>
      {overview.model && (
        <StatusBadge variant='info' copyable={false}>
          {overview.model}
        </StatusBadge>
      )}
      {lastAttempt && (
        <StatusBadge variant='neutral' copyable={false}>
          {`${t('Channel')}: ${lastAttempt.channel_name || `#${lastAttempt.channel_id}`}`}
        </StatusBadge>
      )}
      <StatusBadge variant='neutral' copyable={false}>
        {formatTaskRequestDuration(overview.duration_ms)}
      </StatusBadge>
      <StatusBadge
        variant={overview.retry_count > 0 ? 'warning' : 'neutral'}
        copyable={false}
      >
        {t('Retries')}: {overview.retry_count}
      </StatusBadge>
      <StatusBadge variant='neutral' copyable={false}>
        {overview.is_stream ? t('Streaming') : t('Non-streaming')}
      </StatusBadge>
      {overview.node && (
        <StatusBadge variant='neutral' copyable={false}>
          {`${t('Node')}: ${overview.node}`}
        </StatusBadge>
      )}
      <Button
        type='button'
        variant='outline'
        size='sm'
        className='ms-auto'
        disabled={downloading}
        onClick={handleDownload}
      >
        <Download aria-hidden='true' />
        {t('Download complete JSON')}
      </Button>
    </div>
  )
}

function RequestRecordContent(props: { record: RequestRecord }) {
  const { t } = useTranslation()

  return (
    <div className='space-y-3'>
      <RequestRecordSummary record={props.record} />
      <Tabs defaultValue='overview'>
        <TabsList>
          <TabsTrigger value='overview'>{t('Overview')}</TabsTrigger>
          <TabsTrigger value='client-request'>
            {t('Client Request')}
          </TabsTrigger>
          <TabsTrigger value='upstream'>{t('Upstream')}</TabsTrigger>
          <TabsTrigger value='response'>{t('Response')}</TabsTrigger>
        </TabsList>
        <TabsContent value='overview' className='min-w-0'>
          <RequestRecordOverviewPanel record={props.record} />
        </TabsContent>
        <TabsContent value='client-request' className='min-w-0'>
          <RequestRecordClientRequestPanel record={props.record} />
        </TabsContent>
        <TabsContent value='upstream' className='min-w-0'>
          <RequestRecordUpstreamPanel record={props.record} />
        </TabsContent>
        <TabsContent value='response' className='min-w-0'>
          <RequestRecordResponsePanel record={props.record} />
        </TabsContent>
      </Tabs>
    </div>
  )
}

export function RequestRecordViewer(props: {
  requestId: string | null | undefined
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation()
  const requestId = props.requestId?.trim() ?? ''
  const query = useQuery({
    queryKey: ['request-record', requestId],
    queryFn: () => getRequestRecord(requestId),
    enabled: props.open && requestId !== '',
    retry: false,
    staleTime: 30_000,
  })

  let content: React.ReactNode
  if (query.isPending) {
    content = (
      <div className='flex min-h-40 items-center justify-center'>
        <Spinner />
      </div>
    )
  } else if (query.isError) {
    content = (
      <Alert variant='destructive'>
        <AlertTriangle aria-hidden='true' />
        <AlertDescription className='flex flex-wrap items-center gap-2'>
          {query.error.message || t('Failed to load the request record')}
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => query.refetch()}
          >
            {t('Retry')}
          </Button>
        </AlertDescription>
      </Alert>
    )
  } else if (query.data.kind === 'not_found') {
    content = (
      <Alert>
        <AlertTriangle aria-hidden='true' />
        <AlertDescription>
          {t(
            'Record not found. Request records may not have been enabled, may have expired, or may have been cleaned up.'
          )}
        </AlertDescription>
      </Alert>
    )
  } else {
    content = <RequestRecordContent record={query.data.record} />
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Request Record')}
      description={requestId}
      contentClassName='min-w-0 sm:max-w-5xl lg:max-w-6xl'
      titleClassName='text-base'
      descriptionClassName='font-mono text-xs break-all'
      contentHeight='min(78dvh, 840px)'
    >
      {content}
    </Dialog>
  )
}
