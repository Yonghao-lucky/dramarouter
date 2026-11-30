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
import { Search } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { RequestRecordViewer } from './dialogs/request-record-viewer'

/**
 * Root-only box that opens the request record of a request ID. It is the way
 * to inspect requests that never reach the usage logs (for example 401s).
 */
export function RequestRecordLookup() {
  const { t } = useTranslation()
  const isRoot = useAuthStore(
    (state) => state.auth.user?.role === ROLE.SUPER_ADMIN
  )
  const [input, setInput] = useState('')
  const [requestId, setRequestId] = useState('')
  const [open, setOpen] = useState(false)

  if (!isRoot) return null

  const handleSubmit = (event: React.FormEvent) => {
    event.preventDefault()
    const trimmed = input.trim()
    if (trimmed === '') return
    setRequestId(trimmed)
    setOpen(true)
  }

  return (
    <>
      <form className='flex items-center gap-1.5' onSubmit={handleSubmit}>
        <Input
          value={input}
          onChange={(event) => setInput(event.target.value)}
          placeholder={t('Request ID')}
          aria-label={t('Look up request record by request ID')}
          className='h-8 w-44 font-mono text-xs'
        />
        <Button type='submit' variant='outline' size='sm'>
          <Search aria-hidden='true' />
          {t('View record')}
        </Button>
      </form>
      <RequestRecordViewer
        requestId={requestId}
        open={open}
        onOpenChange={setOpen}
      />
    </>
  )
}
