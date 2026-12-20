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

import { Button } from '@/components/ui/button'
import {
  builtInIconKeys,
  getBuiltInIconKey,
  getLobeIcon,
} from '@/lib/lobe-icon'

type BuiltInIconOptionsProps = {
  value?: string
  onChange: (value: string) => void
}

export function BuiltInIconOptions(props: BuiltInIconOptionsProps) {
  const { t } = useTranslation()
  const selected = getBuiltInIconKey(props.value)

  return (
    <div
      role='group'
      aria-label={t('Built-in')}
      className='flex flex-wrap items-center gap-1.5'
    >
      <span className='text-muted-foreground text-xs'>{t('Built-in')}</span>
      {builtInIconKeys.map((key) => (
        <Button
          key={key}
          type='button'
          variant='outline'
          size='sm'
          aria-pressed={selected === key}
          className='aria-pressed:border-primary aria-pressed:text-primary'
          onClick={() => props.onChange(key)}
        >
          <span aria-hidden='true'>{getLobeIcon(key, 14)}</span>
          {key === 'SandAI' ? `${t('Sand.ai')} · MAGI-2` : key}
        </Button>
      ))}
    </div>
  )
}
