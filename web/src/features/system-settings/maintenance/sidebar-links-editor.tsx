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
import { ArrowDown, ArrowUp, Plus, Trash2 } from 'lucide-react'
import { customAlphabet } from 'nanoid'
import { useFieldArray, useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import {
  MAX_SIDEBAR_LABEL_LENGTH,
  MAX_SIDEBAR_LINKS,
  type SidebarLinkSection,
  type SidebarModulesAdminConfig,
} from '@/lib/sidebar-modules'

const generateLinkId = customAlphabet('0123456789abcdef', 24)

type SidebarLinksEditorProps = {
  section: SidebarLinkSection
  title: string
  enabled: boolean
}

export function SidebarLinksEditor(props: SidebarLinksEditorProps) {
  const { t } = useTranslation()
  const { control } = useFormContext<SidebarModulesAdminConfig>()
  const name = `customLinks.${props.section}` as const
  const { fields, append, move, remove } = useFieldArray({ control, name })

  return (
    <fieldset aria-label={props.title} className='min-w-0 border-t pt-3'>
      <div className='flex items-center justify-between gap-3'>
        <span className='text-sm font-medium'>{t('Navigation links')}</span>
        <Button
          type='button'
          size='sm'
          variant='outline'
          disabled={!props.enabled || fields.length >= MAX_SIDEBAR_LINKS}
          onClick={() =>
            append(
              {
                key: `custom-${generateLinkId()}`,
                label: '',
                href: '',
                enabled: true,
              },
              { focusName: `${name}.${fields.length}.label` }
            )
          }
        >
          <Plus data-icon='inline-start' />
          {t('Add link')}
        </Button>
      </div>
      {fields.map((link, index) => (
        <fieldset
          key={link.id}
          aria-label={`${t('Custom link')} ${index + 1}`}
          className='grid min-w-0 items-start gap-3 py-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,2fr)] xl:grid-cols-[minmax(0,1fr)_minmax(0,2fr)_auto] [&+fieldset]:border-t'
        >
          <FormField
            control={control}
            name={`${name}.${index}.label`}
            render={({ field }) => (
              <FormItem className='min-w-0'>
                <FormLabel>{t('Button text')}</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    placeholder={t('Custom link')}
                    maxLength={MAX_SIDEBAR_LABEL_LENGTH}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={control}
            name={`${name}.${index}.href`}
            render={({ field }) => (
              <FormItem className='min-w-0'>
                <FormLabel>{t('URL')}</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    placeholder={t(
                      'Enter an HTTP(S) URL or a site path starting with /'
                    )}
                    maxLength={2048}
                    autoCapitalize='none'
                    spellCheck={false}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <div className='flex flex-wrap items-center justify-between gap-3 sm:col-span-2 xl:col-span-1 xl:mt-6'>
            <FormField
              control={control}
              name={`${name}.${index}.enabled`}
              render={({ field }) => (
                <FormItem className='flex items-center gap-2'>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                      disabled={!props.enabled}
                    />
                  </FormControl>
                  <FormLabel>{t('Visible')}</FormLabel>
                </FormItem>
              )}
            />
            <div className='flex gap-1'>
              <Button
                type='button'
                size='icon-sm'
                variant='ghost'
                title={t('Move up')}
                aria-label={t('Move up')}
                disabled={index === 0}
                onClick={() => move(index, index - 1)}
              >
                <ArrowUp />
              </Button>
              <Button
                type='button'
                size='icon-sm'
                variant='ghost'
                title={t('Move down')}
                aria-label={t('Move down')}
                disabled={index === fields.length - 1}
                onClick={() => move(index, index + 1)}
              >
                <ArrowDown />
              </Button>
              <Button
                type='button'
                size='icon-sm'
                variant='ghost'
                title={t('Remove')}
                aria-label={t('Remove')}
                onClick={() => remove(index)}
              >
                <Trash2 />
              </Button>
            </div>
          </div>
        </fieldset>
      ))}
    </fieldset>
  )
}
