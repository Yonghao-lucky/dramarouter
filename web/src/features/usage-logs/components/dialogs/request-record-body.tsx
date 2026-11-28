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
import type { TFunction } from 'i18next'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { formatByteSize } from '@/lib/format'

import {
  getRequestRecordBodyCopyText,
  prettyPrintJson,
} from '../../lib/request-record'
import { mergeStream } from '../../lib/stream-merge'
import type { RequestRecordBody } from '../../types'
import { RequestRecordStreamMergeView } from './request-record-stream-merge-view'

const PREVIEW_LINES = 40
const PREVIEW_CHARACTERS = 8000

function getSkippedMessage(t: TFunction, reason: string): string {
  switch (reason) {
    case 'memory_budget':
      return t(
        'Not stored: the memory budget for request records was exhausted at that moment.'
      )
    case 'multipart':
      return t('Not stored: multipart/form-data uploads are not recorded.')
    case 'disabled':
      return t('Not stored: recording of this body is disabled in settings.')
    case 'not_read':
      return t(
        'Not stored: the body was never read (for example the request was rejected first).'
      )
    default:
      return `${t('Not stored')}: ${reason}`
  }
}

function CollapsibleText(props: { text: string }) {
  const { t } = useTranslation()
  const [expanded, setExpanded] = useState(false)
  const lines = props.text.split('\n')
  const isLong =
    lines.length > PREVIEW_LINES || props.text.length > PREVIEW_CHARACTERS
  let shown = props.text
  if (isLong && !expanded) {
    shown = lines
      .slice(0, PREVIEW_LINES)
      .join('\n')
      .slice(0, PREVIEW_CHARACTERS)
  }

  return (
    <div className='min-w-0 space-y-1'>
      <pre className='bg-muted/30 max-h-[32rem] overflow-auto rounded-md border p-2.5 font-mono text-xs leading-relaxed wrap-break-word whitespace-pre-wrap'>
        {shown}
      </pre>
      {isLong && (
        <Button
          type='button'
          variant='ghost'
          size='sm'
          aria-expanded={expanded}
          onClick={() => setExpanded(!expanded)}
        >
          {expanded
            ? t('Collapse')
            : t('Expand ({{size}} in total)', {
                size: formatByteSize(props.text.length),
              })}
        </Button>
      )}
    </div>
  )
}

function BodyContent(props: { body: RequestRecordBody }) {
  const { t } = useTranslation()
  const body = props.body
  const head = body.text ?? ''
  const prettyHead = useMemo(
    () => (body.truncated ? head : prettyPrintJson(head)),
    [body.truncated, head]
  )

  if (body.skipped) {
    return (
      <Alert>
        <AlertDescription>
          {getSkippedMessage(t, body.skipped)}
        </AlertDescription>
      </Alert>
    )
  }
  if (body.binary) {
    return (
      <Alert>
        <AlertDescription>
          {t('Binary content ({{type}}, {{size}}) is not stored.', {
            type: body.content_type || t('unknown type'),
            size: formatByteSize(body.size),
          })}
        </AlertDescription>
      </Alert>
    )
  }
  if (head === '' && !body.tail) {
    return <p className='text-muted-foreground text-xs'>{t('Empty body')}</p>
  }
  if (!body.truncated) return <CollapsibleText text={prettyHead} />

  return (
    <div className='space-y-2'>
      <CollapsibleText text={head} />
      <div className='text-warning border-warning/50 bg-warning/10 rounded-md border border-dashed px-2 py-1 text-center text-xs'>
        {t('{{size}} omitted in the middle', {
          size: formatByteSize(body.omitted_bytes ?? 0),
        })}
      </div>
      <CollapsibleText text={body.tail ?? ''} />
    </div>
  )
}

export function RequestRecordBodyView(props: {
  title: string
  body: RequestRecordBody
  /** Offers the raw/merged switch for SSE response bodies. */
  stream?: boolean
}) {
  const { t } = useTranslation()
  const [view, setView] = useState<'raw' | 'merged'>('raw')
  const body = props.body
  const hasText =
    !body.skipped && !body.binary && Boolean(body.text || body.tail)
  const showSwitch = Boolean(props.stream) && hasText
  const merged = useMemo(() => {
    if (!showSwitch || view !== 'merged') return null
    return mergeStream(`${body.text ?? ''}\n${body.tail ?? ''}`)
  }, [showSwitch, view, body.text, body.tail])

  return (
    <div className='min-w-0 space-y-2'>
      <div className='flex flex-wrap items-center gap-2'>
        <h4 className='text-sm font-semibold'>{props.title}</h4>
        <StatusBadge variant='neutral' copyable={false}>
          {formatByteSize(body.size)}
        </StatusBadge>
        {body.content_type && (
          <span className='text-muted-foreground font-mono text-xs'>
            {body.content_type}
          </span>
        )}
        {body.truncated && (
          <StatusBadge variant='warning' copyable={false}>
            {t('Truncated')}
          </StatusBadge>
        )}
        <div className='ms-auto flex items-center gap-1'>
          {showSwitch && (
            <Tabs
              value={view}
              onValueChange={(value) => setView(value as 'raw' | 'merged')}
            >
              <TabsList>
                <TabsTrigger value='raw'>{t('Raw chunks')}</TabsTrigger>
                <TabsTrigger value='merged'>{t('Merged result')}</TabsTrigger>
              </TabsList>
            </Tabs>
          )}
          {hasText && (
            <CopyButton
              value={getRequestRecordBodyCopyText(body)}
              aria-label={`${t('Copy')} ${props.title}`}
            />
          )}
        </div>
      </div>
      {merged ? (
        <RequestRecordStreamMergeView
          merged={merged}
          truncated={Boolean(body.truncated)}
        />
      ) : (
        <BodyContent body={body} />
      )}
    </div>
  )
}
