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
import { HugeiconsIcon } from '@hugeicons/react'
import { RotateCcw } from 'lucide-react'
import { useEffect, useId, useState } from 'react'
import {
  useWatch,
  type FieldPath,
  type FieldPathByValue,
  type UseFormReturn,
} from 'react-hook-form'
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
import { Slider } from '@/components/ui/slider'
import { Switch } from '@/components/ui/switch'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import {
  BANNER_EFFECT_PRESETS,
  BANNER_EMOJI_THEMES,
  BannerEffect,
  MARKETING_BANNER_ICON_NAMES,
  MARKETING_BANNER_ICON_OPTIONS,
  MAX_EMOJI_DENSITY,
  MIN_EMOJI_DENSITY,
  MarketingBannerIcon,
  getBannerEffectColors,
  getReadableTextColor,
  safeHexColor,
} from '@/features/global-banner'
import { getCountdownParts } from '@/features/global-banner/countdown'
import { cn } from '@/lib/utils'

import {
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import type { NoticeFormValues } from './notice-section'

type BannerFieldNames = {
  enabled: FieldPath<NoticeFormValues>
  content: FieldPath<NoticeFormValues>
  backgroundColor: FieldPath<NoticeFormValues>
  textColor: FieldPath<NoticeFormValues>
  icon: FieldPath<NoticeFormValues>
  effectEnabled: FieldPath<NoticeFormValues>
  effectPreset: FieldPath<NoticeFormValues>
  effectEmojiTheme: FieldPath<NoticeFormValues>
  effectEmojiDensity: FieldPath<NoticeFormValues>
  effectColor: FieldPath<NoticeFormValues>
  effectHighlightColor: FieldPath<NoticeFormValues>
  countdownEnabled: FieldPath<NoticeFormValues>
  countdownEndAt: FieldPath<NoticeFormValues>
  linkURL: FieldPath<NoticeFormValues>
  buttonText: FieldPath<NoticeFormValues>
  buttonColor: FieldPath<NoticeFormValues>
}

const globalBannerFields = {
  enabled: 'GlobalBannerEnabled',
  content: 'GlobalBannerContent',
  backgroundColor: 'GlobalBannerBackgroundColor',
  textColor: 'GlobalBannerTextColor',
  icon: 'GlobalBannerIcon',
  effectEnabled: 'GlobalBannerEffectEnabled',
  effectPreset: 'GlobalBannerEffectPreset',
  effectEmojiTheme: 'GlobalBannerEffectEmojiTheme',
  effectEmojiDensity: 'GlobalBannerEffectEmojiDensity',
  effectColor: 'GlobalBannerEffectColor',
  effectHighlightColor: 'GlobalBannerEffectHighlightColor',
  countdownEnabled: 'GlobalBannerCountdownEnabled',
  countdownEndAt: 'GlobalBannerCountdownEndAt',
  linkURL: 'GlobalBannerLinkURL',
  buttonText: 'GlobalBannerButtonText',
  buttonColor: 'GlobalBannerButtonColor',
} as const satisfies BannerFieldNames

const marketingBannerFields = {
  enabled: 'MarketingBannerEnabled',
  content: 'MarketingBannerContent',
  backgroundColor: 'MarketingBannerBackgroundColor',
  textColor: 'MarketingBannerTextColor',
  icon: 'MarketingBannerIcon',
  effectEnabled: 'MarketingBannerEffectEnabled',
  effectPreset: 'MarketingBannerEffectPreset',
  effectEmojiTheme: 'MarketingBannerEffectEmojiTheme',
  effectEmojiDensity: 'MarketingBannerEffectEmojiDensity',
  effectColor: 'MarketingBannerEffectColor',
  effectHighlightColor: 'MarketingBannerEffectHighlightColor',
  countdownEnabled: 'MarketingBannerCountdownEnabled',
  countdownEndAt: 'MarketingBannerCountdownEndAt',
  linkURL: 'MarketingBannerLinkURL',
  buttonText: 'MarketingBannerButtonText',
  buttonColor: 'MarketingBannerButtonColor',
} as const satisfies BannerFieldNames

function formatDateTimeLocal(timestamp: number): string {
  if (!timestamp) return ''
  const date = new Date(timestamp * 1000)
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60_000)
  return local.toISOString().slice(0, 16)
}

function parseDateTimeLocal(value: string): number {
  if (!value) return 0
  const timestamp = new Date(value).getTime()
  return Number.isFinite(timestamp) ? Math.floor(timestamp / 1000) : 0
}

type BannerColorFieldProps = {
  control: UseFormReturn<NoticeFormValues>['control']
  name: FieldPathByValue<NoticeFormValues, string>
  label: string
  fallback: string
  optional?: boolean
}

function BannerColorField(props: BannerColorFieldProps) {
  return (
    <FormField
      control={props.control}
      name={props.name}
      render={({ field }) => (
        <FormItem>
          <FormLabel>{props.label}</FormLabel>
          <div className='flex min-w-0 items-center gap-2'>
            <input
              type='color'
              value={safeHexColor(field.value, props.fallback)}
              onChange={(event) => field.onChange(event.target.value)}
              className='border-input h-8 w-10 shrink-0 cursor-pointer rounded-md border bg-transparent p-0.5'
              aria-label={props.label}
            />
            <FormControl>
              <Input
                {...field}
                placeholder={props.optional ? props.fallback : undefined}
                maxLength={7}
              />
            </FormControl>
          </div>
          <FormMessage />
        </FormItem>
      )}
    />
  )
}

type BannerEmojiFieldsProps = {
  control: UseFormReturn<NoticeFormValues>['control']
  fields: typeof globalBannerFields | typeof marketingBannerFields
}

function BannerEmojiFields(props: BannerEmojiFieldsProps) {
  const { t } = useTranslation()
  const emojiDensityLabelId = useId()
  const themes = {
    funny: { icon: '🤪', label: t('Funny faces') },
    pets: { icon: '🐱', label: t('Pets') },
    robots: { icon: '🤖', label: t('Robots') },
    fruit: { icon: '🍓', label: t('Fruit') },
    snacks: { icon: '🍩', label: t('Snacks') },
    space: { icon: '🚀', label: t('Outer space') },
    mixed: { icon: '🎲', label: t('Random mix') },
  }

  return (
    <>
      <FormField
        control={props.control}
        name={props.fields.effectEmojiTheme}
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('Emoji theme')}</FormLabel>
            <FormControl>
              <ToggleGroup
                value={[field.value]}
                onValueChange={(values) => {
                  if (values.length) field.onChange(values[0])
                }}
                variant='outline'
                size='sm'
                spacing={2}
                className='flex-wrap justify-start'
                aria-label={t('Emoji theme')}
              >
                {BANNER_EMOJI_THEMES.map((theme) => (
                  <ToggleGroupItem key={theme} value={theme}>
                    <span aria-hidden='true'>{themes[theme].icon}</span>
                    {themes[theme].label}
                  </ToggleGroupItem>
                ))}
              </ToggleGroup>
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      <FormField
        control={props.control}
        name={props.fields.effectEmojiDensity}
        render={({ field }) => (
          <FormItem>
            <div className='flex items-center justify-between gap-2'>
              <FormLabel id={emojiDensityLabelId}>
                {t('Emoji density')}
              </FormLabel>
              <output className='text-muted-foreground text-sm tabular-nums'>
                {field.value}
              </output>
            </div>
            <FormControl>
              <Slider
                aria-labelledby={emojiDensityLabelId}
                className='py-1.5'
                name={field.name}
                min={MIN_EMOJI_DENSITY}
                max={MAX_EMOJI_DENSITY}
                step={1}
                value={[field.value]}
                onValueChange={(value) =>
                  field.onChange(typeof value === 'number' ? value : value[0])
                }
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
    </>
  )
}

type BannerFieldsProps = {
  form: UseFormReturn<NoticeFormValues>
  kind: 'global' | 'free-model'
}

export function BannerFields(props: BannerFieldsProps) {
  const { t } = useTranslation()
  const isGlobal = props.kind === 'global'
  const fields = isGlobal ? globalBannerFields : marketingBannerFields
  const effectColorFields = [fields.effectColor, fields.effectHighlightColor]
  const [
    enabled,
    content,
    backgroundColor,
    textColor,
    rawIcon,
    buttonText,
    buttonColor,
    countdownEnabled,
    countdownEndAt,
    linkURL,
    effectEnabled,
    effectPreset,
    effectEmojiTheme,
    effectEmojiDensity,
    effectColor,
    effectHighlightColor,
  ] = useWatch({
    control: props.form.control,
    name: [
      fields.enabled,
      fields.content,
      fields.backgroundColor,
      fields.textColor,
      fields.icon,
      fields.buttonText,
      fields.buttonColor,
      fields.countdownEnabled,
      fields.countdownEndAt,
      fields.linkURL,
      fields.effectEnabled,
      fields.effectPreset,
      fields.effectEmojiTheme,
      fields.effectEmojiDensity,
      fields.effectColor,
      fields.effectHighlightColor,
    ],
  })
  const matchedIcon = MARKETING_BANNER_ICON_NAMES.find(
    (iconName) => iconName === rawIcon
  )
  const customIcon = matchedIcon ? '' : rawIcon
  const customIconLength = [...customIcon].length
  const presetLabels = {
    'glyph-ember': t('Glyph embers'),
    aurora: t('Aurora'),
    meteors: t('Meteor shower'),
    'rising-lines': t('Rising lines'),
    'emoji-pop': t('Emoji pop'),
  }
  const fallbackBackgroundColor = isGlobal ? '#0EA5E9' : '#A3E635'
  const fallbackTextColor = isGlobal ? '#082F49' : '#1A2E05'
  const fallbackButtonColor = '#FFFFFF'
  const previewBackgroundColor = safeHexColor(
    backgroundColor,
    fallbackBackgroundColor
  )
  const previewTextColor = safeHexColor(textColor, fallbackTextColor)
  const previewButtonColor = safeHexColor(buttonColor, fallbackButtonColor)
  const emojiEnabled = effectEnabled && effectPreset === 'emoji-pop'
  const presetColors = getBannerEffectColors(
    effectPreset,
    previewBackgroundColor
  )
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!isGlobal || !countdownEnabled || !countdownEndAt) return
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [isGlobal, countdownEnabled, countdownEndAt])
  const remainingSeconds = Math.max(0, Math.ceil(countdownEndAt - now / 1000))
  const countdown = getCountdownParts(remainingSeconds)
  const countdownText = `${countdown.days}:${countdown.hours}:${countdown.minutes}:${countdown.seconds}`
  const sectionTitle = isGlobal
    ? t('Global announcement banner')
    : t('Limited-time model offer')
  const sectionDescription = isGlobal
    ? t('Display a fixed announcement at the top of every page.')
    : t(
        'Customize the icon, colors, and link used by scheduled model promotions. Content and countdown are generated automatically.'
      )
  const previewContent = isGlobal
    ? content.trim() || t('Planned maintenance on Friday at 22:00 UTC...')
    : t('{{model}} is {{percent}}% off', {
        model: 'Model A',
        percent: '20',
      })

  // Keep valid overrides when hiding the color fields, but discard unfinished input.
  function discardIncompleteColors() {
    for (const name of effectColorFields) {
      const value = props.form.getValues(name)
      if (value && !safeHexColor(value, '')) {
        props.form.resetField(name)
      }
    }
  }

  return (
    <section className={isGlobal ? 'space-y-6' : 'space-y-6 border-t pt-6'}>
      <div className='flex flex-col gap-1'>
        <h3 className='text-sm font-semibold'>{sectionTitle}</h3>
        <p className='text-muted-foreground text-xs'>{sectionDescription}</p>
      </div>

      {isGlobal && (
        <FormField
          control={props.form.control}
          name={fields.enabled}
          render={({ field }) => (
            <SettingsSwitchItem>
              <SettingsSwitchContent>
                <FormLabel>{t('Show global announcement banner')}</FormLabel>
                <FormDescription>
                  {t('The banner cannot be dismissed by users.')}
                </FormDescription>
              </SettingsSwitchContent>
              <FormControl>
                <Switch
                  checked={Boolean(field.value)}
                  onCheckedChange={field.onChange}
                />
              </FormControl>
            </SettingsSwitchItem>
          )}
        />
      )}

      {isGlobal && (
        <FormField
          control={props.form.control}
          name={fields.content}
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Banner content')}</FormLabel>
              <FormControl>
                <Input
                  name={field.name}
                  ref={field.ref}
                  onBlur={field.onBlur}
                  onChange={field.onChange}
                  value={String(field.value ?? '')}
                  maxLength={300}
                  placeholder={t(
                    'Planned maintenance on Friday at 22:00 UTC...'
                  )}
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
      )}

      <FormField
        control={props.form.control}
        name={fields.icon}
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('Banner icon')}</FormLabel>
            <FormControl>
              <ToggleGroup
                value={matchedIcon ? [matchedIcon] : []}
                onValueChange={(values) => {
                  field.onChange(values[0] ?? '')
                }}
                variant='outline'
                spacing={2}
                className='flex-wrap justify-start'
                aria-label={t('Banner icon')}
              >
                {MARKETING_BANNER_ICON_OPTIONS.map((option) => (
                  <Tooltip key={option.value}>
                    <TooltipTrigger
                      render={
                        <ToggleGroupItem
                          value={option.value}
                          aria-label={t(option.labelKey)}
                        />
                      }
                    >
                      <HugeiconsIcon
                        icon={option.icon}
                        strokeWidth={2}
                        aria-hidden='true'
                      />
                    </TooltipTrigger>
                    <TooltipContent>{t(option.labelKey)}</TooltipContent>
                  </Tooltip>
                ))}
              </ToggleGroup>
            </FormControl>
            <div className='relative max-w-xl'>
              <Input
                name={field.name}
                ref={field.ref}
                onBlur={field.onBlur}
                onChange={(event) => {
                  field.onChange([...event.target.value].slice(0, 100).join(''))
                }}
                value={customIcon}
                aria-label={t('Custom characters or emoji')}
                placeholder={t('Enter custom characters or emoji')}
                className='pr-16'
              />
              <span className='text-muted-foreground pointer-events-none absolute inset-y-0 right-3 flex items-center text-xs tabular-nums'>
                {customIconLength}/100
              </span>
            </div>
            <FormDescription>
              {t(
                'Custom characters replace the selected preset icon and are displayed as plain text.'
              )}
            </FormDescription>
            <FormMessage />
          </FormItem>
        )}
      />

      {isGlobal && (
        <FormField
          control={props.form.control}
          name={fields.countdownEnabled}
          render={({ field }) => (
            <SettingsSwitchItem>
              <SettingsSwitchContent>
                <FormLabel>{t('Enable countdown')}</FormLabel>
                <FormDescription>
                  {t(
                    'Hide the global announcement banner when the countdown ends.'
                  )}
                </FormDescription>
              </SettingsSwitchContent>
              <FormControl>
                <Switch
                  checked={Boolean(field.value)}
                  onCheckedChange={field.onChange}
                />
              </FormControl>
            </SettingsSwitchItem>
          )}
        />
      )}

      {isGlobal && countdownEnabled && (
        <FormField
          control={props.form.control}
          name={fields.countdownEndAt}
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Countdown end time')}</FormLabel>
              <FormControl>
                <Input
                  type='datetime-local'
                  value={formatDateTimeLocal(Number(field.value) || 0)}
                  onChange={(event) =>
                    field.onChange(parseDateTimeLocal(event.target.value))
                  }
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
      )}

      <FormField
        control={props.form.control}
        name={fields.linkURL}
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('Jump link')}</FormLabel>
            <FormControl>
              <Input
                name={field.name}
                ref={field.ref}
                onBlur={field.onBlur}
                onChange={field.onChange}
                value={String(field.value ?? '')}
                type='text'
                inputMode='url'
                maxLength={2048}
                placeholder='https://example.com/promotion'
              />
            </FormControl>
            <FormDescription>
              {isGlobal
                ? t('Leave blank to disable banner navigation.')
                : t('Leave blank to open Model Square.')}
            </FormDescription>
            <FormMessage />
          </FormItem>
        )}
      />

      <div className='grid gap-4 sm:grid-cols-2'>
        <FormField
          control={props.form.control}
          name={fields.buttonText}
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Button text')}</FormLabel>
              <FormControl>
                <Input
                  name={field.name}
                  ref={field.ref}
                  onBlur={field.onBlur}
                  onChange={field.onChange}
                  value={String(field.value ?? '')}
                  maxLength={50}
                  placeholder={t('Click to view')}
                />
              </FormControl>
              <FormDescription>
                {t('Leave blank to use the default button text.')}
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />

        <BannerColorField
          control={props.form.control}
          name={fields.buttonColor}
          label={t('Button color')}
          fallback={fallbackButtonColor}
        />
      </div>

      <div className='grid gap-4 sm:grid-cols-2'>
        <BannerColorField
          control={props.form.control}
          name={fields.backgroundColor}
          label={t('Background color')}
          fallback={fallbackBackgroundColor}
        />
        <BannerColorField
          control={props.form.control}
          name={fields.textColor}
          label={t('Text color')}
          fallback={fallbackTextColor}
        />
      </div>

      <FormField
        control={props.form.control}
        name={fields.effectEnabled}
        render={({ field }) => (
          <SettingsSwitchItem>
            <SettingsSwitchContent>
              <FormLabel>{t('Enable banner effects')}</FormLabel>
            </SettingsSwitchContent>
            <FormControl>
              <Switch
                aria-label={t('Enable banner effects')}
                checked={field.value}
                onCheckedChange={(checked) => {
                  if (!checked) discardIncompleteColors()
                  field.onChange(checked)
                }}
              />
            </FormControl>
          </SettingsSwitchItem>
        )}
      />

      {effectEnabled && (
        <div className='space-y-4'>
          <FormField
            control={props.form.control}
            name={fields.effectPreset}
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Effect preset')}</FormLabel>
                <FormControl>
                  <ToggleGroup
                    value={[field.value]}
                    onValueChange={(values) => {
                      const nextPreset = values[0]
                      if (!nextPreset) return
                      if (nextPreset === 'emoji-pop') discardIncompleteColors()
                      field.onChange(nextPreset)
                    }}
                    variant='outline'
                    spacing={2}
                    className='flex-wrap justify-start'
                    aria-label={t('Effect preset')}
                  >
                    {BANNER_EFFECT_PRESETS.map((preset) => (
                      <ToggleGroupItem key={preset} value={preset}>
                        {presetLabels[preset]}
                      </ToggleGroupItem>
                    ))}
                  </ToggleGroup>
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          {emojiEnabled ? (
            <BannerEmojiFields control={props.form.control} fields={fields} />
          ) : (
            <>
              <div className='grid gap-4 sm:grid-cols-2'>
                <BannerColorField
                  control={props.form.control}
                  name={fields.effectColor}
                  label={t('Effect color')}
                  fallback={presetColors.color}
                  optional
                />
                <BannerColorField
                  control={props.form.control}
                  name={fields.effectHighlightColor}
                  label={t('Highlight color')}
                  fallback={presetColors.highlightColor}
                  optional
                />
              </div>
              <Button
                type='button'
                variant='outline'
                size='sm'
                disabled={!effectColor && !effectHighlightColor}
                onClick={() => {
                  for (const name of effectColorFields) {
                    props.form.setValue(name, '', {
                      shouldDirty: true,
                      shouldValidate: true,
                    })
                  }
                }}
              >
                <RotateCcw data-icon='inline-start' />
                {t('Reset effect colors')}
              </Button>
            </>
          )}
        </div>
      )}

      <div className='flex flex-col gap-2'>
        <FormLabel>{t('Banner preview')}</FormLabel>
        <div
          className={cn(
            'relative isolate flex h-10 min-w-0 items-center justify-center overflow-hidden',
            emojiEnabled ? 'px-4 sm:px-5' : 'px-3'
          )}
          style={{
            backgroundColor: previewBackgroundColor,
            color: previewTextColor,
            opacity: isGlobal && !enabled ? 0.55 : 1,
          }}
          aria-label={t('Banner preview')}
        >
          {effectEnabled && (
            <BannerEffect
              preset={effectPreset}
              emojiTheme={effectEmojiTheme}
              emojiDensity={effectEmojiDensity}
              backgroundColor={previewBackgroundColor}
              color={effectColor}
              highlightColor={effectHighlightColor}
            />
          )}
          <div
            data-banner-content
            className={cn(
              'flex min-w-0 items-center justify-center',
              emojiEnabled ? 'gap-1 sm:gap-2' : 'gap-2'
            )}
          >
            <MarketingBannerIcon name={rawIcon} className='size-4 shrink-0' />
            <span className='truncate text-xs font-semibold'>
              {previewContent}
            </span>
            {(isGlobal ? countdownEnabled : true) && (
              <span className='shrink-0 rounded bg-white/90 px-2 py-1 font-mono text-xs font-semibold text-black/80 tabular-nums'>
                {isGlobal ? countdownText : '00:01:23:45'}
              </span>
            )}
            {(!isGlobal || linkURL.trim()) && (
              <Button
                type='button'
                size='xs'
                className='max-w-20 px-2 sm:max-w-36'
                style={{
                  backgroundColor: previewButtonColor,
                  color: getReadableTextColor(previewButtonColor),
                }}
              >
                <span className='truncate'>
                  {buttonText.trim() || t('Click to view')}
                </span>
              </Button>
            )}
          </div>
        </div>
      </div>
    </section>
  )
}
