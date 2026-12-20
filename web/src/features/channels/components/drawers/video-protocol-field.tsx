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
  VIDEO_PROTOCOLS,
  type VideoProtocol,
  type ChannelFormValues,
} from '../../lib/channel-form'

export function VideoProtocolField(props: { disabled?: boolean }) {
  const { t } = useTranslation()
  const form = useFormContext<ChannelFormValues>()
  const labels = useMemo<Record<VideoProtocol, string>>(
    () => ({
      openai: t('OpenAI Compatible'),
      fluxport: t('FluxPort'),
    }),
    [t]
  )

  return (
    <FormField
      control={form.control}
      name='video_protocol'
      render={({ field }) => (
        <FormItem className='px-4 py-3'>
          <FormLabel>{t('Video protocol')}</FormLabel>
          <Select<VideoProtocol>
            disabled={props.disabled}
            items={labels}
            value={field.value ?? null}
            onValueChange={(value) => {
              if (value) field.onChange(value)
            }}
          >
            <FormControl>
              <SelectTrigger>
                <SelectValue placeholder={t('Select')} />
              </SelectTrigger>
            </FormControl>
            <SelectContent alignItemWithTrigger={false} className='w-max'>
              <SelectGroup>
                {VIDEO_PROTOCOLS.map((protocol) => (
                  <SelectItem key={protocol} value={protocol}>
                    {labels[protocol]}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
          <FormDescription>
            {field.value === 'fluxport'
              ? t(
                  'Use https://api.ai-media.vip with a group key for {{model}}. Set per-second prices for 768p and 1080p and enable “{{setting}}”.',
                  {
                    model: 'minimax-h3-满血',
                    setting: t('Multiply fixed video price by duration'),
                  }
                )
              : t(
                  'Choose the upstream video submission and polling protocol used by this channel'
                )}
          </FormDescription>
          <FormMessage />
        </FormItem>
      )}
    />
  )
}
