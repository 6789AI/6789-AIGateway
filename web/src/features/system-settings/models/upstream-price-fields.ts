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
import type { PricingSyncModels, PricingSyncValues } from '../types'
import { RATIO_TYPE_OPTIONS } from './constants'

export type PriceField = (typeof RATIO_TYPE_OPTIONS)[number]['value']
export type FieldSources = Partial<Record<PriceField, string>>
// A string selects the entire quote. A field map overlays only the checked
// items, even when all the checked items happen to come from one supplier.
export type PriceSource = string | FieldSources

export function hasSyncBase(values: PricingSyncValues) {
  return (
    values.model_price !== undefined ||
    values.model_ratio !== undefined ||
    (values.billing_mode === 'tiered_expr' && Boolean(values.billing_expr))
  )
}

// Pure discounts can be selected alongside a token or expression quote.
export function hasScheduledBase(values: PricingSyncValues) {
  return (
    values.model_price !== undefined &&
    values.price_schedules?.some(
      (item) => item.adjustment_type !== 'discount'
    ) === true
  )
}

export function priceFields(values: PricingSyncValues) {
  return RATIO_TYPE_OPTIONS.filter(
    ({ value }) =>
      values[value] !== undefined &&
      !(value === 'model_price' && hasScheduledBase(values))
  )
}

function fieldCategory(field: PriceField, values: PricingSyncValues) {
  if (field === 'billing_expr') return 'expression'
  if (
    field === 'price_schedules' &&
    !hasScheduledBase(values) &&
    values.price_schedules?.every((item) => item.adjustment_type === 'discount')
  ) {
    return 'discount'
  }
  if (
    field === 'model_price' ||
    field === 'price_schedules' ||
    field === 'task_duration_multiplier' ||
    field === 'video_resolution_prices'
  ) {
    return 'fixed'
  }
  return 'token'
}

export function togglePriceField(
  upstreams: PricingSyncModels[string]['upstreams'],
  current: PriceSource | undefined,
  source: string,
  field: PriceField,
  checked: boolean
): FieldSources {
  const fields: FieldSources =
    typeof current === 'string'
      ? Object.fromEntries(
          priceFields(upstreams[current]).map(({ value }) => [value, current])
        )
      : { ...current }
  if (!checked) {
    delete fields[field]
    return fields
  }
  const quote = upstreams[source]
  const category = fieldCategory(field, quote)
  // Explicitly chosen discounts can follow a switch of base billing mode.
  // A scheduled fixed price and its base, on the other hand, are one choice.
  for (const { value } of RATIO_TYPE_OPTIONS) {
    const other = fields[value]
    if (!other) continue
    const prior = upstreams[other]
    const priorCategory = fieldCategory(value, prior)
    if (
      category !== 'discount' &&
      priorCategory !== 'discount' &&
      category !== priorCategory
    ) {
      delete fields[value]
    }
    if (
      field === 'model_price' &&
      value === 'price_schedules' &&
      hasScheduledBase(prior)
    ) {
      delete fields[value]
    }
  }
  if (field === 'price_schedules' && hasScheduledBase(quote)) {
    delete fields.model_price
  }
  fields[field] = source
  return fields
}

export function selectedPriceValues(
  upstreams: PricingSyncModels[string]['upstreams'],
  selection: PriceSource
): PricingSyncValues {
  if (typeof selection === 'string') return upstreams[selection]
  const values: PricingSyncValues = {}
  for (const { value } of RATIO_TYPE_OPTIONS) {
    const source = selection[value]
    if (!source) continue
    const quote = upstreams[source]
    Object.assign(values, { [value]: quote[value] })
    if (value === 'billing_expr') values.billing_mode = 'tiered_expr'
    if (value === 'price_schedules' && hasScheduledBase(quote)) {
      values.billing_mode = 'scheduled_price'
      values.model_price = quote.model_price
    }
  }
  return values
}
