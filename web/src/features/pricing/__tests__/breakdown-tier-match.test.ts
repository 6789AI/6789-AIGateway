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
import assert from 'node:assert/strict'

import { describe, test } from 'vitest'

import { parseTiersFromExpr, type ParsedTaskTier } from '../lib/billing-expr'
import { isBreakdownTierMatched } from '../lib/breakdown-tier-match'
import {
  getTaskMatrixDisplayTiers,
  getTaskPricingDisplayTiers,
} from '../lib/task-matrix-display'
import type { BillingUsageFacts, BillingUsageSchema } from '../types'

const seedanceSchema: BillingUsageSchema = {
  tokens: { type: 'number', unit: 'token' },
  resolution: { enum: ['480p', '720p', '1080p', '4k'] },
  video_input: { enum: ['none', 'video'] },
}

const uniformSeedanceExpr = 'tier("base", u("tokens") * 10 / 1000000)'

function seedanceDisplayTiers(): ParsedTaskTier[] {
  const tiers = getTaskMatrixDisplayTiers(uniformSeedanceExpr, seedanceSchema)
  assert.ok(tiers)
  assert.equal(tiers.length, 8)
  return tiers
}

function matchedLabels(
  tiers: ParsedTaskTier[],
  matchedTierLabel?: string | null,
  usageFacts?: BillingUsageFacts
): string[] {
  return tiers
    .filter((tier) =>
      isBreakdownTierMatched(tier, tiers, matchedTierLabel, usageFacts)
    )
    .map((tier) => tier.label)
}

describe('breakdown tier matched-row highlight', () => {
  test('distinguishes 4K reference, non-reference and unrecorded video usage without a tier label', () => {
    const tiers = getTaskPricingDisplayTiers(
      'u("resolution") == "720p" ? tier("720p", u("seconds") * 0.02) : ' +
        'u("resolution") == "4k" && u("has_video") == true ? tier("4k-video", u("seconds") * 0.06) : ' +
        'tier("4k", u("seconds") * 0.05)',
      {
        seconds: { type: 'number', unit: 'second' },
        resolution: { enum: ['720p', '4k'] },
        has_video: { type: 'boolean' },
      }
    )

    assert.deepEqual(
      matchedLabels(tiers, undefined, { resolution: '4k', has_video: true }),
      ['4k-video']
    )
    assert.deepEqual(
      matchedLabels(tiers, undefined, { resolution: '4k', has_video: false }),
      ['4k']
    )
    assert.deepEqual(matchedLabels(tiers, undefined, { resolution: '4k' }), [])
  })

  test('uses the recorded unit and fixed price when token and request branches share a label', () => {
    const tiers = parseTiersFromExpr(
      'len < 1000 ? tier("base", p * 2) : tier("base", fixed(0.01))'
    )
    assert.equal(
      tiers.filter((tier) =>
        isBreakdownTierMatched(tier, tiers, 'base', undefined, 'request', 0.01)
      ).length,
      1
    )
  })
  test('highlights only the 720p·video row when a uniform matrix log matches base with those usage facts', () => {
    const tiers = seedanceDisplayTiers()

    assert.deepEqual(
      matchedLabels(tiers, 'base', {
        resolution: '720p',
        video_input: 'video',
      }),
      ['720p·video']
    )
  })

  test('does not highlight any row when a uniform matrix log matches base without usage facts', () => {
    const tiers = seedanceDisplayTiers()

    assert.deepEqual(matchedLabels(tiers, 'base'), [])
  })

  test('does not highlight any row when usage facts omit a condition field', () => {
    const tiers = seedanceDisplayTiers()

    assert.deepEqual(
      matchedLabels(tiers, 'base', {
        resolution: '720p',
      }),
      []
    )
  })

  test('highlights the labeled non-matrix row and does not facts-match another row', () => {
    const tiers: ParsedTaskTier[] = [
      {
        label: 'pro',
        conditions: [{ field: 'mode', value: 'pro' }],
        constant: 0,
        unitPrices: { seconds: 0.8 },
      },
      {
        label: 'std',
        conditions: [{ field: 'mode', value: 'std' }],
        constant: 0,
        unitPrices: { seconds: 0.4 },
      },
    ]

    assert.deepEqual(matchedLabels(tiers, 'pro', { mode: 'std' }), ['pro'])
  })
})
