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
import { useMemo } from 'react'
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import {
  ASYNC_IMAGE_PROTOCOLS,
  type AsyncImageProvider,
  type ChannelFormValues,
} from '../../lib/channel-form'

export function AsyncImageProtocolField(props: { disabled?: boolean }) {
  const { t } = useTranslation()
  const form = useFormContext<ChannelFormValues>()
  const labels = useMemo<Record<AsyncImageProvider, string>>(
    () => ({
      ali: t('Ali native'),
      new_api: t('New API compatible'),
      fluxport: t('FluxPort'),
    }),
    [t]
  )

  return (
    <FormField
      control={form.control}
      name='async_image_provider'
      render={({ field }) => {
        let description = t(
          'Choose the upstream submission and polling protocol used by this channel'
        )
        if (!field.value) {
          description = t(
            'Choose a supported protocol or disable asynchronous image generation.'
          )
        } else if (field.value === 'fluxport') {
          description = t(
            'Use https://api.ai-media.vip for midjourney-v8.2. For /v1/tripo3d/*, use https://api.uselg.top and a Tripo3D group key.'
          )
        }

        return (
          <FormItem className='px-4 py-3'>
            <FormLabel>{t('Asynchronous image protocol')}</FormLabel>
            <Select<AsyncImageProvider>
              disabled={props.disabled}
              items={labels}
              value={field.value ?? null}
              onValueChange={(value) => {
                if (!value) return
                field.onChange(value)
                form.setValue('async_image_provider_explicit', true, {
                  shouldDirty: true,
                })
              }}
            >
              <FormControl>
                <SelectTrigger>
                  <SelectValue placeholder={t('Select')} />
                </SelectTrigger>
              </FormControl>
              <SelectContent alignItemWithTrigger={false} className='w-max'>
                <SelectGroup>
                  {ASYNC_IMAGE_PROTOCOLS.map((protocol) => (
                    <SelectItem key={protocol} value={protocol}>
                      {labels[protocol]}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            <FormDescription>{description}</FormDescription>
            <FormMessage />
          </FormItem>
        )
      }}
    />
  )
}
