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
import { describe, it, expect } from 'vitest'

import {
  pricingOptions,
  applyPriceSyncSelections,
  pricingValuesByModel,
} from '@/features/model-pricing/pricing'

import { adjustSyncPrice } from '../upstream-price-adjustment'
import {
  togglePriceField,
  selectedPriceValues,
  type FieldSources,
} from '../upstream-price-fields'
import { describeSyncPrice } from '../upstream-ratio-sync-helpers'

const weekly = {
  id: 'free-hours',
  type: 'weekly' as const,
  price: 0,
  weekdays: [1, 5],
  start_minute: 1200,
  end_minute: 1320,
  timezone: 'Asia/Shanghai',
}
const discount = {
  id: 'discount',
  type: 'absolute' as const,
  adjustment_type: 'discount' as const,
  discount_rate: 0.8,
  start_at: 100,
  end_at: 200,
}

describe('upstream scheduled pricing sync', () => {
  it('carries the mode, base price, and free activity together', () => {
    const options = applyPriceSyncSelections(pricingOptions({}), {
      video: {
        billing_mode: 'scheduled_price',
        model_price: 0.25,
        price_schedules: [weekly],
      },
    })
    expect(pricingValuesByModel(options).get('video')).toEqual({
      ModelPrice: 0.25,
      'billing_setting.billing_mode': 'scheduled_price',
      'billing_setting.price_schedules': [weekly],
    })
  })
  it('keeps compatible discounts and removes fixed overrides when switching to tokens', () => {
    const options = applyPriceSyncSelections(
      pricingOptions({
        PriceSchedules: JSON.stringify({ chat: [weekly, discount] }),
        ModelPrice: '{"chat":0.5}',
      }),
      { chat: { model_ratio: 2 } }
    )
    expect(pricingValuesByModel(options).get('chat')).toEqual({
      ModelRatio: 2,
      'billing_setting.billing_mode': 'ratio',
      'billing_setting.price_schedules': [discount],
    })
  })
  it('does not clear local activities when the upstream only publishes the base price', () => {
    const options = applyPriceSyncSelections(
      pricingOptions({ PriceSchedules: JSON.stringify({ video: [weekly] }) }),
      { video: { model_price: 1 } }
    )
    expect(pricingValuesByModel(options).get('video')).toEqual({
      ModelPrice: 1,
      'billing_setting.billing_mode': 'scheduled_price',
      'billing_setting.price_schedules': [weekly],
    })
  })
  it('converts amounts without changing discounts or multiplying zero prices', () => {
    const values = {
      model_price: 1,
      price_schedules: [{ ...weekly, price: 0.5 }, discount],
      video_resolution_prices: { '720p': 0, '2k': 3 },
    }
    expect(adjustSyncPrice(values, 'multiply', 2).values).toEqual({
      model_price: 2,
      price_schedules: [{ ...weekly, price: 1 }, discount],
      video_resolution_prices: { '720p': 0, '2k': 6 },
    })
    expect(values.video_resolution_prices['2k']).toBe(3)
  })
})

const promotionSource = {
  model_price: 0.5,
  billing_mode: 'scheduled_price',
  price_schedules: [discount],
}
const upstreams = {
  promo: promotionSource,
  token: { model_ratio: 2 },
  expression: {
    billing_mode: 'tiered_expr',
    billing_expr: 'tier("base", p * 2)',
  },
  video: {
    task_duration_multiplier: false,
    video_resolution_prices: { '720p': 0 },
  },
}
it.each([true, false])(
  'keeps a pure discount independent of the other source’s input rate (discount first %s)',
  (discountFirst) => {
    const picks = [
      ['promo', 'price_schedules'],
      ['token', 'model_ratio'],
    ] as const
    let selected: FieldSources = {}
    for (const [source, field] of discountFirst
      ? picks
      : [...picks].reverse()) {
      selected = togglePriceField(upstreams, selected, source, field, true)
    }
    expect(selectedPriceValues(upstreams, selected)).toEqual({
      model_ratio: 2,
      price_schedules: [discount],
    })
  }
)
it('shows a separately selected promotion next to expression pricing in the confirmation', () => {
  const selected = togglePriceField(
    upstreams,
    'expression',
    'promo',
    'price_schedules',
    true
  )
  const values = selectedPriceValues(upstreams, selected)
  expect(values).toEqual({
    ...upstreams.expression,
    price_schedules: [discount],
  })
  expect(describeSyncPrice(values, (key) => key)).toContain('×0.8')
})
it('keeps the local fixed base when another source only supplies a zero resolution price and disables duration billing', () => {
  const selected = togglePriceField(
    upstreams,
    undefined,
    'video',
    'task_duration_multiplier',
    true
  )
  const fields = togglePriceField(
    upstreams,
    selected,
    'video',
    'video_resolution_prices',
    true
  )
  const options = applyPriceSyncSelections(
    pricingOptions({ ModelPrice: '{"video":1}' }),
    { video: selectedPriceValues(upstreams, fields) }
  )
  expect(pricingValuesByModel(options).get('video')).toEqual({
    ModelPrice: 1,
    'billing_setting.task_duration_multiplier': false,
    'billing_setting.video_resolution_prices': { '720p': 0 },
  })
})
it('requires a compatible base before importing a dependent field and preserves the original on error', () => {
  const options = pricingOptions({ ModelPrice: '{"m":1}' })
  expect(() =>
    applyPriceSyncSelections(options, { m: { completion_ratio: 5 } })
  ).toThrow()
  expect(() =>
    applyPriceSyncSelections(pricingOptions({}), { m: upstreams.video })
  ).toThrow()
  expect(() =>
    applyPriceSyncSelections(pricingOptions({}), {
      m: { price_schedules: [discount] },
    })
  ).toThrow()
  expect(options.ModelPrice).toBe('{"m":1}')
})
