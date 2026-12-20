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

describe('upstream task duration policy', () => {
  it('keeps a false duration multiplier and resolution prices on fixed base-price sync', () => {
    const before = pricingOptions({
      ModelPrice: '{"video":1}',
      TaskDurationMultiplier: '{"video":false}',
      VideoResolutionPrices: '{"video":{"720p":0}}',
    })
    const after = applyPriceSyncSelections(before, {
      video: { model_price: 0.5 },
    })
    expect(pricingValuesByModel(after).get('video')).toEqual({
      ModelPrice: 0.5,
      'billing_setting.billing_mode': 'ratio',
      'billing_setting.task_duration_multiplier': false,
      'billing_setting.video_resolution_prices': { '720p': 0 },
    })
  })
  it('applies an explicit false independently of a scheduled base price', () => {
    const options = pricingOptions({
      BillingMode: '{"video":"scheduled_price"}',
      ModelPrice: '{"video":1}',
      PriceSchedules:
        '{"video":[{"id":"free","type":"absolute","price":0,"start_at":100,"end_at":200}]}',
    })
    const after = applyPriceSyncSelections(options, {
      video: { task_duration_multiplier: false },
    })
    expect(after['billing_setting.task_duration_multiplier']).toBe(
      '{"video":false}'
    )
    expect(after.ModelPrice).toEqual(options.ModelPrice)
    expect(after['billing_setting.billing_mode']).toEqual(
      options['billing_setting.billing_mode']
    )
    expect(after['billing_setting.price_schedules']).toEqual(
      options['billing_setting.price_schedules']
    )
  })
})
