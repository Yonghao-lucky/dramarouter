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
import { useTranslation } from 'react-i18next'

import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

import type { RequestRecordHeaders } from '../../types'

export function RequestRecordHeadersTable(props: {
  title: string
  headers?: RequestRecordHeaders
}) {
  const { t } = useTranslation()
  const entries = Object.entries(props.headers ?? {})

  return (
    <div className='min-w-0 space-y-2'>
      <h4 className='text-sm font-semibold'>
        {props.title} ({entries.length})
      </h4>
      {entries.length === 0 ? (
        <p className='text-muted-foreground text-xs'>{t('No headers')}</p>
      ) : (
        <div className='max-h-72 overflow-auto rounded-md border'>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className='w-1/3'>{t('Header')}</TableHead>
                <TableHead>{t('Value')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {entries.map(([name, values]) => (
                <TableRow key={name}>
                  <TableCell className='align-top font-mono text-xs break-all whitespace-normal'>
                    {name}
                  </TableCell>
                  <TableCell className='font-mono text-xs break-all whitespace-normal'>
                    {values.join(', ')}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  )
}
