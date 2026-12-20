/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as published by
the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { zodResolver } from '@hookform/resolvers/zod'
import { type ChangeEvent, useMemo } from 'react'
import type { Resolver } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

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
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { formatQuota } from '@/lib/format'

import { FormDirtyIndicator } from '../components/form-dirty-indicator'
import { FormNavigationGuard } from '../components/form-navigation-guard'
import {
  SettingsForm,
  SettingsFormGrid,
  SettingsFormGridItem,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useSettingsForm } from '../hooks/use-settings-form'
import { useUpdateOption } from '../hooks/use-update-option'
import { InvitationSettingsTab } from './invitation-settings-tab'
import {
  createQuotaSchema,
  type QuotaFormValues,
  type QuotaInputValue,
} from './quota-settings-schema'

function formatQuotaInputValue(value: QuotaInputValue): string {
  return formatQuota(value === '' ? 0 : value)
}

type QuotaSettingsSectionProps = {
  defaultValues: QuotaFormValues
  complianceConfirmed?: boolean
}

export function QuotaSettingsSection(props: QuotaSettingsSectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const quotaSchema = useMemo(
    () =>
      createQuotaSchema(
        t('Rebate percentage can have at most two decimal places')
      ),
    [t]
  )
  const handleNumberChange =
    (onChange: (value: QuotaInputValue) => void) =>
    (event: ChangeEvent<HTMLInputElement>) => {
      const value = event.currentTarget.valueAsNumber
      onChange(Number.isNaN(value) ? '' : value)
    }

  const { form, handleSubmit, isDirty, isSubmitting } =
    useSettingsForm<QuotaFormValues>({
      resolver: zodResolver(quotaSchema) as Resolver<
        QuotaFormValues,
        unknown,
        QuotaFormValues
      >,
      defaultValues: props.defaultValues,
      onSubmit: async (_data, changedFields) => {
        for (const [key, value] of Object.entries(changedFields)) {
          await updateOption.mutateAsync({
            key,
            value: value as string | number | boolean,
          })
        }
      },
    })

  const settingsPending = updateOption.isPending || isSubmitting

  return (
    <SettingsSection title={t('Quota & Referrals')}>
      <FormNavigationGuard when={isDirty} />

      <Form {...form}>
        <SettingsForm onSubmit={handleSubmit}>
          <SettingsPageFormActions
            onSave={handleSubmit}
            isSaving={settingsPending}
          />
          <FormDirtyIndicator isDirty={isDirty} />

          <Tabs defaultValue='quota' className='min-w-0 gap-6'>
            <TabsList className='grid w-full max-w-sm grid-cols-2'>
              <TabsTrigger value='quota'>{t('Quota')}</TabsTrigger>
              <TabsTrigger value='referrals'>{t('Referrals')}</TabsTrigger>
            </TabsList>

            <TabsContent value='quota'>
              <SettingsFormGrid>
                <FormField
                  control={form.control}
                  name='QuotaForNewUser'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('New User Quota')}</FormLabel>
                      <FormControl>
                        <Input
                          type='number'
                          min={0}
                          value={field.value ?? ''}
                          onChange={handleNumberChange(field.onChange)}
                          name={field.name}
                          onBlur={field.onBlur}
                          ref={field.ref}
                        />
                      </FormControl>
                      <FormDescription>
                        {t(
                          'Initial quota given to new users ({{formattedQuota}})',
                          {
                            formattedQuota: formatQuotaInputValue(field.value),
                          }
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='quota_setting.trust_quota_usd'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>
                        {t('Wallet pre-consume bypass threshold (USD)')}
                      </FormLabel>
                      <FormControl>
                        <Input
                          type='number'
                          min={0}
                          step='any'
                          value={field.value ?? ''}
                          onChange={field.onChange}
                          name={field.name}
                          onBlur={field.onBlur}
                          ref={field.ref}
                        />
                      </FormControl>
                      <FormDescription>
                        {t(
                          'Skip pre-consumption when the wallet balance and limited API key balance both exceed this amount. Set to 0 to always pre-consume. Subscriptions and asynchronous tasks always reserve quota.'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='quota_setting.pre_consume_multiplier'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Input pre-consume multiplier')}</FormLabel>
                      <FormControl>
                        <Input
                          type='number'
                          min={0}
                          step='any'
                          value={field.value ?? ''}
                          onChange={field.onChange}
                          name={field.name}
                          onBlur={field.onBlur}
                          ref={field.ref}
                        />
                      </FormControl>
                      <FormDescription>
                        {t(
                          'Reserve the estimated input cost multiplied by this value, without estimating output tokens. Defaults to 1; positive decimals such as 0.5 and 1.5 are supported. Final charges use actual usage. Per-request and task prices are unaffected.'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <SettingsFormGridItem span='full'>
                  <FormField
                    control={form.control}
                    name='quota_setting.enable_free_model_pre_consume'
                    render={({ field }) => (
                      <SettingsSwitchItem>
                        <SettingsSwitchContent>
                          <FormLabel>
                            {t('Pre-Consume for Free Models')}
                          </FormLabel>
                          <FormDescription>
                            {t(
                              'When enabled, zero-cost models also pre-consume quota before final settlement.'
                            )}
                          </FormDescription>
                        </SettingsSwitchContent>
                        <FormControl>
                          <Switch
                            checked={field.value}
                            onCheckedChange={field.onChange}
                            disabled={settingsPending}
                          />
                        </FormControl>
                      </SettingsSwitchItem>
                    )}
                  />
                </SettingsFormGridItem>

                <FormField
                  control={form.control}
                  name='TopUpLink'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Top-Up Link')}</FormLabel>
                      <FormControl>
                        <Input
                          placeholder={t('https://example.com/topup')}
                          {...field}
                        />
                      </FormControl>
                      <FormDescription>
                        {t('External link for users to purchase quota')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </SettingsFormGrid>
            </TabsContent>

            <TabsContent value='referrals'>
              <InvitationSettingsTab
                control={form.control}
                complianceConfirmed={props.complianceConfirmed ?? true}
                settingsPending={settingsPending}
              />
            </TabsContent>
          </Tabs>
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
