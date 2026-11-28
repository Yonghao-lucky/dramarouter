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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { Progress } from '@/components/ui/progress'
import { formatByteSize, formatTimestampToDate } from '@/lib/format'
import { cn } from '@/lib/utils'

import { clearRequestRecords, getRequestRecordStatus } from '../api'

const STATUS_QUERY_KEY = ['request-record-status']
const STATUS_REFRESH_INTERVAL_MS = 10_000
const BYTES_PER_GB = 1024 ** 3

function StatusItem(props: {
  label: string
  value: React.ReactNode
  tone?: 'warning' | 'danger'
}) {
  return (
    <div className='min-w-0 space-y-0.5'>
      <div className='text-muted-foreground text-xs'>{props.label}</div>
      <div
        className={cn(
          'text-sm font-medium break-all',
          props.tone === 'danger' && 'text-destructive',
          props.tone === 'warning' && 'text-warning'
        )}
      >
        {props.value}
      </div>
    </div>
  )
}

export function RequestRecordStatusPanel(props: { maxTotalGb: number }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const query = useQuery({
    queryKey: STATUS_QUERY_KEY,
    queryFn: getRequestRecordStatus,
    refetchInterval: STATUS_REFRESH_INTERVAL_MS,
    refetchIntervalInBackground: false,
    retry: false,
  })
  const clearMutation = useMutation({
    mutationFn: clearRequestRecords,
    onSuccess: (response) => {
      if (!response.success) {
        toast.error(response.message || t('Failed to clear request records'))
        return
      }
      toast.success(
        t('Cleared {{size}} of request records', {
          size: formatByteSize(response.data?.removed_bytes ?? 0),
        })
      )
      queryClient.invalidateQueries({ queryKey: STATUS_QUERY_KEY })
    },
    onError: () => toast.error(t('Failed to clear request records')),
  })

  const status = query.data?.success ? query.data.data : undefined
  const limitBytes = props.maxTotalGb * BYTES_PER_GB
  const usedPercent =
    status && limitBytes > 0
      ? Math.min(100, Math.round((status.used_bytes / limitBytes) * 100))
      : 0

  return (
    <div className='space-y-4'>
      <div className='flex flex-wrap items-center gap-2'>
        <h4 className='font-medium'>{t('Request Record Status')}</h4>
        {status && (
          <StatusBadge
            variant={status.enabled ? 'success' : 'neutral'}
            copyable={false}
          >
            {status.enabled ? t('Recording') : t('Disabled')}
          </StatusBadge>
        )}
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={() => query.refetch()}
        >
          {t('Refresh Stats')}
        </Button>
        <AlertDialog>
          <AlertDialogTrigger
            render={<Button type='button' variant='destructive' size='sm' />}
          >
            {t('Clear all records')}
          </AlertDialogTrigger>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>
                {t('Clear all request records?')}
              </AlertDialogTitle>
              <AlertDialogDescription>
                {t(
                  'This permanently deletes every stored request record from disk. This cannot be undone.'
                )}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>{t('Cancel')}</AlertDialogCancel>
              <AlertDialogAction
                variant='destructive'
                onClick={() => clearMutation.mutate()}
              >
                {t('Clear all records')}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      </div>

      {query.isError && (
        <p className='text-destructive text-sm'>
          {t('Failed to load request record status')}
        </p>
      )}

      {status?.paused && (
        <Alert className='border-warning/50 bg-warning/10'>
          <AlertTriangle className='text-warning' aria-hidden='true' />
          <AlertDescription>
            {`${t('Recording is paused')}: ${status.paused_reason}`}
          </AlertDescription>
        </Alert>
      )}

      {status && (
        <>
          <div className='space-y-2 rounded-lg border p-4'>
            <p className='text-sm font-medium'>{t('Disk usage')}</p>
            <Progress value={usedPercent} />
            <div className='text-muted-foreground flex justify-between text-xs'>
              <span>
                {formatByteSize(status.used_bytes)} /{' '}
                {formatByteSize(limitBytes)}
              </span>
              <span>{usedPercent}%</span>
            </div>
          </div>

          <div className='grid grid-cols-2 gap-4 rounded-lg border p-4 md:grid-cols-4'>
            <StatusItem label={t('Files')} value={status.file_count} />
            <StatusItem
              label={t('Oldest record')}
              value={formatTimestampToDate(status.oldest_at)}
            />
            <StatusItem
              label={t('Disk free')}
              value={`${formatByteSize(status.disk_free_bytes)} / ${formatByteSize(status.disk_total_bytes)}`}
            />
            <StatusItem
              label={t('Memory in use')}
              value={formatByteSize(status.memory_used_bytes)}
            />
            <StatusItem label={t('Written')} value={status.written} />
            <StatusItem
              label={t('Dropped (queue or memory)')}
              value={status.dropped}
              tone={status.dropped > 0 ? 'warning' : undefined}
            />
            <StatusItem
              label={t('Write failures')}
              value={status.write_failures}
              tone={status.write_failures > 0 ? 'danger' : undefined}
            />
            <StatusItem label={t('Directory')} value={status.dir || '-'} />
          </div>

          {status.last_error && (
            <Alert variant='destructive'>
              <AlertTriangle aria-hidden='true' />
              <AlertDescription className='break-all'>
                {`${t('Last error')}: ${status.last_error}`}
              </AlertDescription>
            </Alert>
          )}
        </>
      )}
    </div>
  )
}
