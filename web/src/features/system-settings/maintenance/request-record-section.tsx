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
import { zodResolver } from '@hookform/resolvers/zod'
import type { TFunction } from 'i18next'
import { useEffect, useMemo, useRef } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import { Alert, AlertDescription } from '@/components/ui/alert'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Separator } from '@/components/ui/separator'
import { Switch } from '@/components/ui/switch'

import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'
import { safeNumberFieldProps } from '../utils/numeric-field'
import { RequestRecordStatusPanel } from './request-record-status-panel'

/**
 * Settings are stored under the `request_record_setting.` option prefix. The
 * form models them as a nested `request_record_setting` object because
 * react-hook-form 7 treats dotted names as nested paths (see the note in
 * performance-section.tsx); the prefix is re-added when saving.
 */
const OPTION_PREFIX = 'request_record_setting.'

export type RequestRecordSettingValues = {
  enabled: boolean
  record_response_body: boolean
  retention_days: number
  max_total_gb: number
  min_free_disk_gb: number
  max_body_mb: number
  memory_budget_mb: number
  redact_headers: boolean
}

type NumericSettingKey =
  | 'retention_days'
  | 'max_total_gb'
  | 'min_free_disk_gb'
  | 'max_body_mb'
  | 'memory_budget_mb'

const NUMERIC_FIELDS: Array<{
  key: NumericSettingKey
  labelKey: string
  descriptionKey: string
  min: number
  max: number
}> = [
  {
    key: 'retention_days',
    labelKey: 'Retention (days)',
    descriptionKey: 'Records older than this are deleted automatically.',
    min: 1,
    max: 90,
  },
  {
    key: 'max_total_gb',
    labelKey: 'Max total size (GB)',
    descriptionKey:
      'Upper limit of disk space used by all records; the oldest are deleted first.',
    min: 1,
    max: 10240,
  },
  {
    key: 'min_free_disk_gb',
    labelKey: 'Min free disk (GB)',
    descriptionKey:
      'Recording pauses while the disk has less free space than this. 0 disables the check.',
    min: 0,
    max: 2048,
  },
  {
    key: 'max_body_mb',
    labelKey: 'Max body size (MB)',
    descriptionKey:
      'Larger bodies keep only their head and tail; the middle is omitted.',
    min: 1,
    max: 64,
  },
  {
    key: 'memory_budget_mb',
    labelKey: 'Memory budget (MB)',
    descriptionKey:
      'Memory reserved for records waiting to be written; bodies are skipped when it is exhausted.',
    min: 64,
    max: 8192,
  },
]

function createRangeSchema(t: TFunction, min: number, max: number) {
  const rangeMessage = t('Enter a whole number between {{min}} and {{max}}', {
    min,
    max,
  })
  return z.coerce
    .number<unknown>(rangeMessage)
    .int(rangeMessage)
    .min(min, rangeMessage)
    .max(max, rangeMessage)
}

function createRequestRecordSchema(t: TFunction) {
  return z.object({
    request_record_setting: z.object({
      enabled: z.boolean(),
      record_response_body: z.boolean(),
      retention_days: createRangeSchema(t, 1, 90),
      max_total_gb: createRangeSchema(t, 1, 10240),
      min_free_disk_gb: createRangeSchema(t, 0, 2048),
      max_body_mb: createRangeSchema(t, 1, 64),
      memory_budget_mb: createRangeSchema(t, 64, 8192),
      redact_headers: z.boolean(),
    }),
  })
}

type RequestRecordFormInput = z.input<
  ReturnType<typeof createRequestRecordSchema>
>
type RequestRecordFormValues = z.output<
  ReturnType<typeof createRequestRecordSchema>
>

export function RequestRecordSection(props: {
  defaultValues: RequestRecordSettingValues
}) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const schema = useMemo(() => createRequestRecordSchema(t), [t])

  const form = useForm<
    RequestRecordFormInput,
    unknown,
    RequestRecordFormValues
  >({
    resolver: zodResolver(schema),
    defaultValues: { request_record_setting: props.defaultValues },
  })

  const baselineRef = useRef<RequestRecordSettingValues>(props.defaultValues)
  const baselineSerializedRef = useRef(JSON.stringify(props.defaultValues))

  useEffect(() => {
    const serialized = JSON.stringify(props.defaultValues)
    if (serialized === baselineSerializedRef.current) return
    baselineRef.current = props.defaultValues
    baselineSerializedRef.current = serialized
    form.reset({ request_record_setting: props.defaultValues })
  }, [props.defaultValues, form])

  const onSubmit = async (values: RequestRecordFormValues) => {
    const next = values.request_record_setting
    const changedKeys = (
      Object.keys(next) as Array<keyof RequestRecordSettingValues>
    ).filter((key) => next[key] !== baselineRef.current[key])

    if (changedKeys.length === 0) {
      toast.info(t('No changes to save'))
      return
    }

    for (const key of changedKeys) {
      await updateOption.mutateAsync({
        key: `${OPTION_PREFIX}${key}`,
        value: next[key],
      })
    }

    baselineRef.current = next
    baselineSerializedRef.current = JSON.stringify(next)
    form.reset({ request_record_setting: next })
  }

  const enabled = form.watch('request_record_setting.enabled')
  const redactHeaders = form.watch('request_record_setting.redact_headers')

  return (
    <SettingsSection title={t('Request Records')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
          />
          <div>
            <h4 className='font-medium'>{t('Request Records')}</h4>
            <p className='text-muted-foreground mt-1 text-xs'>
              {t(
                'Store every relayed POST request, its upstream round trips and the response on disk as compressed JSON, so a request can be inspected later by its request ID.'
              )}
            </p>
          </div>

          <div className='grid grid-cols-1 gap-4 md:grid-cols-3'>
            <FormField
              control={form.control}
              name='request_record_setting.enabled'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Enable request records')}</FormLabel>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
            <FormField
              control={form.control}
              name='request_record_setting.record_response_body'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Record response bodies')}</FormLabel>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
            <FormField
              control={form.control}
              name='request_record_setting.redact_headers'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Redact sensitive headers')}</FormLabel>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
          </div>

          {enabled && (
            <Alert>
              <AlertDescription>
                {t(
                  'Complete client requests and responses will be recorded. Make sure this meets your privacy and compliance requirements.'
                )}
              </AlertDescription>
            </Alert>
          )}
          {!redactHeaders && (
            <Alert variant='destructive'>
              <AlertDescription>
                {t(
                  'Header redaction is off: API keys and cookies in request headers will be stored in clear text. Anyone with access to the record files or the viewer can read them.'
                )}
              </AlertDescription>
            </Alert>
          )}

          <div className='grid grid-cols-1 gap-4 md:grid-cols-3'>
            {NUMERIC_FIELDS.map((item) => (
              <FormField
                key={item.key}
                control={form.control}
                name={`request_record_setting.${item.key}`}
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t(item.labelKey)}</FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={item.min}
                        max={item.max}
                        step={1}
                        {...safeNumberFieldProps(field)}
                      />
                    </FormControl>
                    <FormDescription>
                      {`${t(item.descriptionKey)} (${item.min}-${item.max})`}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            ))}
          </div>
        </SettingsForm>
      </Form>

      <Separator />

      <RequestRecordStatusPanel maxTotalGb={props.defaultValues.max_total_gb} />
    </SettingsSection>
  )
}
