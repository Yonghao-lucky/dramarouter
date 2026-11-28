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

import type { MergedStream } from '../../lib/stream-merge'

function MergedSection(props: { title: string; children: React.ReactNode }) {
  return (
    <div className='min-w-0 space-y-1'>
      <div className='text-muted-foreground text-xs font-semibold'>
        {props.title}
      </div>
      {props.children}
    </div>
  )
}

function MergedText(props: { text: string }) {
  return (
    <pre className='bg-muted/30 max-h-96 overflow-auto rounded-md border p-2.5 font-mono text-xs leading-relaxed wrap-break-word whitespace-pre-wrap'>
      {props.text}
    </pre>
  )
}

export function RequestRecordStreamMergeView(props: {
  merged: MergedStream
  truncated: boolean
}) {
  const { t } = useTranslation()
  const merged = props.merged

  if (merged.eventCount === 0) {
    return (
      <Alert>
        <AlertDescription>
          {t(
            'No streaming events could be recognized in this body. Switch to the raw chunks view.'
          )}
        </AlertDescription>
      </Alert>
    )
  }

  return (
    <div className='space-y-3'>
      {props.truncated && (
        <Alert className='border-warning/50 bg-warning/10'>
          <AlertTriangle className='text-warning' aria-hidden='true' />
          <AlertDescription>
            {t(
              'The middle of this body was omitted, so the merged result is incomplete.'
            )}
          </AlertDescription>
        </Alert>
      )}
      <div className='flex flex-wrap items-center gap-2'>
        <StatusBadge variant='info' copyable={false}>
          {merged.format}
        </StatusBadge>
        {merged.finishReason && (
          <StatusBadge variant='neutral' copyable={false}>
            {t('Finish reason')}: {merged.finishReason}
          </StatusBadge>
        )}
        <StatusBadge
          variant={merged.sawTerminator ? 'success' : 'warning'}
          copyable={false}
        >
          {merged.sawTerminator
            ? t('Terminator seen')
            : t('No terminator seen')}
        </StatusBadge>
        {merged.skippedCount > 0 && (
          <StatusBadge variant='warning' copyable={false}>
            {t('{{count}} unparsable chunks skipped', {
              count: merged.skippedCount,
            })}
          </StatusBadge>
        )}
      </div>
      {merged.error && (
        <Alert variant='destructive'>
          <AlertDescription>{merged.error}</AlertDescription>
        </Alert>
      )}
      {merged.reasoning !== '' && (
        <MergedSection title={t('Reasoning')}>
          <MergedText text={merged.reasoning} />
        </MergedSection>
      )}
      {merged.text !== '' && (
        <MergedSection title={t('Text')}>
          <MergedText text={merged.text} />
        </MergedSection>
      )}
      {merged.toolCalls.map((call) => (
        <MergedSection
          key={call.index}
          title={`${t('Tool call')} #${call.index}${call.name ? ` · ${call.name}` : ''}`}
        >
          <div className='mb-1 flex flex-wrap items-center gap-2'>
            {call.id && (
              <span className='text-muted-foreground font-mono text-xs'>
                {call.id}
              </span>
            )}
            <StatusBadge
              variant={call.argumentsValidJson ? 'success' : 'danger'}
              copyable={false}
            >
              {call.argumentsValidJson
                ? t('Arguments are valid JSON')
                : t('Arguments are not valid JSON (possibly cut off)')}
            </StatusBadge>
          </div>
          <MergedText text={call.arguments} />
        </MergedSection>
      ))}
      {merged.usage && (
        <MergedSection title={t('Usage')}>
          <MergedText text={JSON.stringify(merged.usage, null, 2)} />
        </MergedSection>
      )}
    </div>
  )
}
