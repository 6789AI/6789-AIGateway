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
import { t } from 'i18next'

import { combineBillingExpr } from '@/features/pricing/lib/billing-expr'
import { splitPluginBillingExprKey } from '@/features/pricing/lib/plugin-pricing'
import type { PricingModel } from '@/features/pricing/types'
import {
  usesTaskModelPricing,
  type ModelRatioData,
  type PriceSchedule,
} from '@/features/system-settings/models/model-pricing-core'
import {
  buildModelRow,
  buildModelSnapshots,
  type ModelPricingSnapshot,
  type ModelRow,
} from '@/features/system-settings/models/model-pricing-snapshots'
import { isVideoResolutionPricesMap } from '@/features/system-settings/models/video-resolution-prices'
import type { PricingSyncValues } from '@/features/system-settings/types'

import type { ModelPricingEntry } from './api'

export const PRICING_KEYS = [
  'ModelPrice',
  'ModelRatio',
  'CompletionRatio',
  'CacheRatio',
  'CreateCacheRatio',
  'ImageRatio',
  'AudioRatio',
  'AudioCompletionRatio',
  'billing_setting.billing_mode',
  'billing_setting.billing_expr',
  'billing_setting.plugin_billing_expr',
  'billing_setting.price_schedules',
  'billing_setting.video_resolution_prices',
  'billing_setting.task_duration_multiplier',
] as const
export type PricingKey = (typeof PRICING_KEYS)[number]
export type PricingValues = Partial<
  Record<
    Exclude<
      PricingKey,
      | 'billing_setting.plugin_billing_expr'
      | 'billing_setting.price_schedules'
      | 'billing_setting.video_resolution_prices'
      | 'billing_setting.task_duration_multiplier'
    >,
    number | string
  >
> & {
  'billing_setting.plugin_billing_expr'?: Record<string, string>
  'billing_setting.price_schedules'?: PriceSchedule[]
  'billing_setting.task_duration_multiplier'?: boolean
  'billing_setting.video_resolution_prices'?: Record<string, number>
}
export type PricingOptions = Record<PricingKey, string>

export type CacheWriteMode = 'none' | 'standard' | 'claude_ttl' | 'openai_ttl'

export type LegacyBillingDetails = {
  audio_input_price?: number
  audio_output_price?: number
  audio_text_branches?: boolean
  image_count?: boolean
  request_rules?: { condition: string; multiplier: number }[]
}

export function modelPricingDisplay(
  entry: Pick<ModelPricingEntry, 'model_name' | 'effective' | 'usage_schema'> &
    Partial<
      Pick<
        ModelPricingEntry,
        'configured' | 'cache_write_mode' | 'plugin_variants'
      >
    >
): PricingModel {
  const values = entry.effective
  return {
    id: 0,
    model_name: entry.model_name,
    enable_groups: [],
    quota_type:
      values.ModelPrice !== undefined &&
      values['billing_setting.billing_mode'] !== 'tiered_expr'
        ? 1
        : 0,
    model_ratio: Number(values.ModelRatio ?? Number.NaN),
    completion_ratio: Number(values.CompletionRatio ?? Number.NaN),
    model_price:
      values.ModelPrice === undefined ? undefined : Number(values.ModelPrice),
    cache_ratio:
      values.CacheRatio === undefined || Number(values.CacheRatio) === 1
        ? undefined
        : Number(values.CacheRatio),
    create_cache_ratio:
      values.CreateCacheRatio === undefined ||
      !(
        entry.cache_write_mode === 'standard' ||
        entry.cache_write_mode === 'claude_ttl' ||
        entry.cache_write_mode === 'openai_ttl' ||
        entry.configured?.CreateCacheRatio !== undefined
      )
        ? undefined
        : Number(values.CreateCacheRatio),
    image_ratio:
      values.ImageRatio === undefined || Number(values.ImageRatio) === 1
        ? undefined
        : Number(values.ImageRatio),
    audio_ratio:
      values.AudioRatio === undefined ? undefined : Number(values.AudioRatio),
    audio_completion_ratio:
      values.AudioCompletionRatio === undefined
        ? undefined
        : Number(values.AudioCompletionRatio),
    video_resolution_prices: values['billing_setting.video_resolution_prices'],
    billing_mode:
      typeof values['billing_setting.billing_mode'] === 'string'
        ? values['billing_setting.billing_mode']
        : undefined,
    billing_expr:
      typeof values['billing_setting.billing_expr'] === 'string'
        ? values['billing_setting.billing_expr']
        : undefined,
    billing_usage_schema: usesTaskModelPricing(
      pricingRow(entry.model_name, values),
      entry.usage_schema,
      entry.plugin_variants
    )
      ? entry.usage_schema
      : undefined,
  }
}

export const pricingFieldMap = {
  price: 'ModelPrice',
  ratio: 'ModelRatio',
  completionRatio: 'CompletionRatio',
  cacheRatio: 'CacheRatio',
  createCacheRatio: 'CreateCacheRatio',
  imageRatio: 'ImageRatio',
  audioRatio: 'AudioRatio',
  audioCompletionRatio: 'AudioCompletionRatio',
} as const

export function pricingOptions(
  values: Record<string, string | boolean>
): PricingOptions {
  return Object.fromEntries(
    PRICING_KEYS.map((key) => {
      // Form values also carry the raw option keys; the form field is the draft.
      let value = values[key]
      if (key === 'billing_setting.price_schedules') {
        value = values.PriceSchedules ?? value
      }
      if (key === 'billing_setting.video_resolution_prices') {
        value = values.VideoResolutionPrices ?? value
      }
      if (key === 'billing_setting.task_duration_multiplier') {
        value = values.TaskDurationMultiplier ?? value
      }
      if (key === 'billing_setting.billing_mode') {
        value = values.BillingMode ?? value
      }
      if (key === 'billing_setting.billing_expr') {
        value = values.BillingExpr ?? value
      }
      if (key === 'billing_setting.plugin_billing_expr') {
        value = values.PluginBillingExpr ?? value
      }
      return [key, typeof value === 'string' ? value : '{}']
    })
  ) as PricingOptions
}

export function pricingRows(options: PricingOptions): ModelPricingSnapshot[] {
  return buildModelSnapshots({
    modelPrice: options.ModelPrice,
    modelRatio: options.ModelRatio,
    completionRatio: options.CompletionRatio,
    cacheRatio: options.CacheRatio,
    createCacheRatio: options.CreateCacheRatio,
    imageRatio: options.ImageRatio,
    audioRatio: options.AudioRatio,
    audioCompletionRatio: options.AudioCompletionRatio,
    billingMode: options['billing_setting.billing_mode'],
    billingExpr: options['billing_setting.billing_expr'],
    pluginBillingExpr: options['billing_setting.plugin_billing_expr'],
    priceSchedules: options['billing_setting.price_schedules'],
    taskDurationMultiplier: options['billing_setting.task_duration_multiplier'],
    videoResolutionPrices: options['billing_setting.video_resolution_prices'],
  })
}

/** Models whose draft price differs from the saved one. */
export function buildPriceChangeRows(
  saved: PricingOptions,
  draft: PricingOptions
): ModelRow[] {
  const savedByName = new Map(pricingRows(saved).map((row) => [row.name, row]))
  const draftByName = new Map(pricingRows(draft).map((row) => [row.name, row]))
  return [...new Set([...savedByName.keys(), ...draftByName.keys()])]
    .map((name) =>
      buildModelRow(name, savedByName.get(name), draftByName.get(name))
    )
    .filter((row) => row.isDraftChanged)
    .sort((a, b) => a.name.localeCompare(b.name))
}

export function pricingRow(
  name: string,
  values: PricingValues
): ModelRatioData {
  const options = Object.fromEntries(
    PRICING_KEYS.map((key) => {
      if (key === 'billing_setting.plugin_billing_expr') {
        return [
          key,
          JSON.stringify(
            Object.fromEntries(
              Object.entries(values[key] ?? {}).map(([plugin, expression]) => [
                `${plugin}::${name}`,
                expression,
              ])
            )
          ),
        ]
      }
      return [
        key,
        JSON.stringify(
          values[key] === undefined ? {} : { [name]: values[key] }
        ),
      ]
    })
  ) as PricingOptions
  const row = pricingRows(options).find((entry) => entry.name === name)
  let billingMode: ModelRatioData['billingMode'] = 'per-token'
  if (row?.billingMode === 'tiered_expr') billingMode = 'tiered_expr'
  else if (row?.billingMode === 'per-request') billingMode = 'per-request'
  return {
    ...row,
    name,
    billingMode,
    pluginBillingExpr: values['billing_setting.plugin_billing_expr'],
  }
}

export function pricingFromDraft(data: ModelRatioData): PricingValues {
  const values: PricingValues = {
    ...(data.pluginBillingExpr === undefined
      ? {}
      : { 'billing_setting.plugin_billing_expr': data.pluginBillingExpr }),
    'billing_setting.billing_mode':
      data.billingMode === 'tiered_expr' ? 'tiered_expr' : 'ratio',
  }
  if (data.priceSchedules?.length) {
    values['billing_setting.price_schedules'] = data.priceSchedules
    if (data.billingMode === 'per-request') {
      values['billing_setting.billing_mode'] = 'scheduled_price'
    }
  }
  if (data.billingMode === 'per-request') {
    if (data.multiplyByDuration === false) {
      values['billing_setting.task_duration_multiplier'] = false
    }
    if (Object.keys(data.videoResolutionPrices ?? {}).length) {
      values['billing_setting.video_resolution_prices'] =
        data.videoResolutionPrices
    }
  }
  for (const [field, key] of Object.entries(pricingFieldMap)) {
    const value = data[field as keyof typeof pricingFieldMap]
    if (value === undefined || value === '') continue
    const number = Number(value)
    if (!Number.isFinite(number) || number < 0) {
      throw new Error(t('Enter a finite, non-negative price'))
    }
    if (
      data.billingMode === 'tiered_expr' ||
      (data.billingMode === 'per-request'
        ? key === 'ModelPrice'
        : key !== 'ModelPrice')
    ) {
      values[key] = number
    }
  }
  if (data.billingMode === 'tiered_expr') {
    values['billing_setting.billing_expr'] = combineBillingExpr(
      data.billingExpr || '',
      data.requestRuleExpr || ''
    )
  }
  return values
}

export function applyPricingDraft(
  options: PricingOptions,
  data: ModelRatioData,
  names: string[] = [data.name]
): PricingOptions {
  const values = pricingFromDraft(data)
  if (names.length === 1 && names[0] === data.name) {
    return applyPricingValues(options, values, names)
  }
  // Provider bindings belong to each model. Copy only the shared model price
  // to other models, while still committing the source provider draft.
  const copied = { ...values }
  delete copied['billing_setting.plugin_billing_expr']
  const next = applyPricingValues(options, copied, names)
  return names.includes(data.name)
    ? applyPricingValues(next, values, [data.name])
    : next
}

function applyPricingValues(
  options: PricingOptions,
  values: PricingValues,
  names: string[]
): PricingOptions {
  return Object.fromEntries(
    PRICING_KEYS.map((key) => {
      const map = JSON.parse(options[key] ?? '{}') as Record<
        string,
        number | string
      >
      if (key === 'billing_setting.plugin_billing_expr') {
        // Model-only imports and batch copies retain each target's provider prices.
        if (values[key] === undefined) return [key, JSON.stringify(map)]
        for (const name of names) {
          for (const variant of Object.keys(map)) {
            if (splitPluginBillingExprKey(variant)?.[1] === name) {
              delete map[variant]
            }
          }
          for (const [plugin, expression] of Object.entries(values[key])) {
            map[`${plugin}::${name}`] = expression
          }
        }
        return [key, JSON.stringify(map)]
      }
      for (const name of names) {
        delete map[name]
        if (values[key] !== undefined) {
          Object.defineProperty(map, name, {
            value: values[key],
            enumerable: true,
            writable: true,
            configurable: true,
          })
        }
      }
      return [key, JSON.stringify(map)]
    })
  ) as PricingOptions
}

export function pricingValuesByModel(
  options: PricingOptions
): Map<string, PricingValues> {
  const models = new Map<string, PricingValues>()
  for (const key of PRICING_KEYS) {
    const map: unknown = JSON.parse(options[key] ?? '{}')
    if (map === null || typeof map !== 'object' || Array.isArray(map)) {
      throw new Error(t('Pricing must be a JSON object'))
    }
    for (const [name, value] of Object.entries(map)) {
      if (
        key === 'billing_setting.price_schedules' ||
        key === 'billing_setting.task_duration_multiplier' ||
        key === 'billing_setting.video_resolution_prices'
      ) {
        const model = models.get(name) ?? {}
        if (key === 'billing_setting.price_schedules' && Array.isArray(value)) {
          model[key] = value
        } else if (
          key === 'billing_setting.task_duration_multiplier' &&
          typeof value === 'boolean'
        ) {
          model[key] = value
        } else if (
          key === 'billing_setting.video_resolution_prices' &&
          isVideoResolutionPricesMap({ [name]: value })
        ) {
          model[key] = value
        } else throw new Error(t('Invalid pricing value'))
        models.set(name, model)
        continue
      }
      if (typeof value !== 'number' && typeof value !== 'string') {
        throw new Error(t('Invalid pricing value'))
      }
      if (key === 'billing_setting.plugin_billing_expr') {
        const parts = splitPluginBillingExprKey(name)
        if (!parts || typeof value !== 'string') {
          throw new Error(t('Invalid pricing value'))
        }
        const [plugin, modelName] = parts
        const model = models.get(modelName) ?? {}
        model[key] = { ...model[key], [plugin]: value }
        models.set(modelName, model)
        continue
      }
      const model = models.get(name) ?? {}
      model[key] = value
      models.set(name, model)
    }
  }
  return models
}

const syncNumbers = {
  model_price: 'ModelPrice',
  model_ratio: 'ModelRatio',
  completion_ratio: 'CompletionRatio',
  cache_ratio: 'CacheRatio',
  create_cache_ratio: 'CreateCacheRatio',
  image_ratio: 'ImageRatio',
  audio_ratio: 'AudioRatio',
  audio_completion_ratio: 'AudioCompletionRatio',
} as const

export function pricingSyncValues(values: PricingValues): PricingSyncValues {
  const result: PricingSyncValues = {}
  const mode = values['billing_setting.billing_mode']
  if (mode !== undefined) result.billing_mode = mode
  if (mode === 'tiered_expr') {
    result.billing_expr = values['billing_setting.billing_expr']
  } else {
    for (const [field, key] of Object.entries(syncNumbers)) {
      if (values[key] !== undefined) {
        Object.assign(result, { [field]: values[key] })
      }
    }
  }
  for (const field of [
    'price_schedules',
    'task_duration_multiplier',
    'video_resolution_prices',
  ] as const) {
    const value = values[`billing_setting.${field}` as PricingKey]
    if (value !== undefined) Object.assign(result, { [field]: value })
  }
  return result
}

export function applyPriceSyncSelections(
  options: PricingOptions,
  selections: Record<string, PricingSyncValues>,
  fieldSelections: ReadonlySet<string> = new Set()
): PricingOptions {
  let result = options
  const current = pricingValuesByModel(options)
  for (const [name, fields] of Object.entries(selections)) {
    const previous = current.get(name) ?? {}
    const expression =
      typeof fields.billing_expr === 'string' &&
      fields.billing_expr.trim() !== ''
    const partial =
      !expression &&
      fields.model_price === undefined &&
      fields.model_ratio === undefined
    const next: PricingValues = partial ? { ...previous } : {}
    if (expression) {
      next['billing_setting.billing_mode'] = 'tiered_expr'
      next['billing_setting.billing_expr'] = fields.billing_expr
    } else if (!partial) {
      next['billing_setting.billing_mode'] = 'ratio'
    }
    const fixed =
      !expression &&
      (fields.model_price !== undefined ||
        (partial &&
          previous.ModelPrice !== undefined &&
          previous['billing_setting.billing_mode'] !== 'tiered_expr'))
    const token =
      !fixed &&
      next['billing_setting.billing_mode'] !== 'tiered_expr' &&
      (fields.model_ratio !== undefined ||
        (partial && previous.ModelRatio !== undefined))

    // A whole quote replaces the old rate card. A field selection only
    // replaces the chosen ratios, even when the input multiplier changes.
    if (!expression) {
      for (const [field, key] of Object.entries(syncNumbers)) {
        if (fixed && !partial && key !== 'ModelPrice') continue
        const value = fields[field as keyof typeof syncNumbers]
        if (value !== undefined) {
          if (key !== 'ModelPrice' && !token) {
            throw new Error(
              t('Select a model ratio for {{model}} first.', { model: name })
            )
          }
          if (
            typeof value !== 'number' ||
            !Number.isFinite(value) ||
            value < 0
          ) {
            throw new Error(t('Enter a finite, non-negative price'))
          }
          next[key] = value
        } else if (
          fieldSelections.has(name) &&
          token &&
          key !== 'ModelPrice' &&
          previous.ModelPrice === undefined &&
          previous['billing_setting.billing_mode'] !== 'tiered_expr' &&
          previous[key] !== undefined
        ) {
          next[key] = previous[key]
        }
      }
    }
    if (
      !fixed &&
      (fields.task_duration_multiplier !== undefined ||
        fields.video_resolution_prices !== undefined ||
        fields.price_schedules?.some(
          (item) => item.adjustment_type !== 'discount'
        ))
    ) {
      throw new Error(
        t('Select a fixed price for {{model}} first.', { model: name })
      )
    }
    if (
      partial &&
      !fixed &&
      !token &&
      next['billing_setting.billing_mode'] !== 'tiered_expr' &&
      fields.price_schedules?.length
    ) {
      throw new Error(
        t('Select a base price for {{model}} first.', { model: name })
      )
    }
    const schedules =
      fields.price_schedules ??
      previous['billing_setting.price_schedules']?.filter(
        (schedule) => fixed || schedule.adjustment_type === 'discount'
      )
    if (schedules?.length) next['billing_setting.price_schedules'] = schedules
    else delete next['billing_setting.price_schedules']
    if (fixed) {
      if (!partial || fields.price_schedules !== undefined) {
        next['billing_setting.billing_mode'] = schedules?.length
          ? 'scheduled_price'
          : 'ratio'
      }
      next['billing_setting.task_duration_multiplier'] =
        fields.task_duration_multiplier ??
        previous['billing_setting.task_duration_multiplier']
      next['billing_setting.video_resolution_prices'] =
        fields.video_resolution_prices ??
        previous['billing_setting.video_resolution_prices']
    }
    result = applyPricingValues(result, next, [name])
  }
  return result
}
