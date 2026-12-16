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
import { Check, Pencil } from 'lucide-react'
import { useFormContext, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  MAX_SIDEBAR_LABEL_LENGTH,
  type SidebarLinkSection,
  type SidebarModulesAdminConfig,
} from '@/lib/sidebar-modules'

type SidebarModuleLabelProps = {
  name: `moduleLabels.${SidebarLinkSection}.${string}`
  title: string
  standalone?: boolean
  editing: string | null
  onEdit: (name: string | null) => void
}

export function SidebarModuleLabel(props: SidebarModuleLabelProps) {
  const { t } = useTranslation()
  const { control } = useFormContext<SidebarModulesAdminConfig>()
  const label = useWatch({ control, name: props.name })?.trim()
  const editing = props.editing === props.name
  const action = editing ? t('Done') : t('Rename')
  const Title = props.standalone ? 'span' : FormLabel

  return (
    <>
      <div className='flex min-w-0 items-center gap-1'>
        <Title className='min-w-0 truncate text-sm font-medium'>
          {label || props.title}
        </Title>
        {label && label !== props.title && (
          <span className='text-muted-foreground truncate text-xs'>
            ({props.title})
          </span>
        )}
        <Button
          type='button'
          size='icon-xs'
          variant='ghost'
          className='text-muted-foreground hover:text-foreground'
          aria-label={`${action} ${props.title}`}
          aria-expanded={editing}
          title={action}
          onClick={() => props.onEdit(editing ? null : props.name)}
        >
          {editing ? <Check /> : <Pencil />}
        </Button>
      </div>
      {editing && (
        <FormField
          control={control}
          name={props.name}
          defaultValue=''
          render={({ field }) => (
            <FormItem className='max-w-sm gap-1 py-1'>
              <FormLabel className='sr-only'>
                {t('Display name')} {props.title}
              </FormLabel>
              <FormControl>
                <Input
                  {...field}
                  autoFocus
                  maxLength={MAX_SIDEBAR_LABEL_LENGTH}
                  placeholder={props.title}
                  onKeyDown={(event) => {
                    if (
                      event.key === 'Enter' &&
                      !event.nativeEvent.isComposing
                    ) {
                      event.preventDefault()
                      props.onEdit(null)
                    }
                  }}
                />
              </FormControl>
              <FormMessage />
              <FormDescription className='text-xs'>
                {t('Leave empty to use default')}
              </FormDescription>
            </FormItem>
          )}
        />
      )}
    </>
  )
}
