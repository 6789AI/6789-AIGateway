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
import { describe, test } from 'node:test'

import { getBannerEffectColors, getReadableTextColor } from '../banner-colors'

describe('banner button text color', () => {
  test('chooses the higher-contrast text color for common campaign colors', () => {
    assert.equal(getReadableTextColor('#FF0000'), '#000000')
    assert.equal(getReadableTextColor('#A3E635'), '#000000')
    assert.equal(getReadableTextColor('#123456'), '#FFFFFF')
  })
})

describe('banner effect colors', () => {
  test('adapts the default preset colors to dark and light backgrounds', () => {
    assert.deepEqual(getBannerEffectColors('glyph-ember', '#15122c'), {
      color: '#7b3dff',
      highlightColor: '#ff7ad9',
    })
    assert.deepEqual(getBannerEffectColors('glyph-ember', '#ffffff', '', ''), {
      color: '#56249e',
      highlightColor: '#8e2383',
    })
    assert.deepEqual(getBannerEffectColors('rising-lines', '#15122c'), {
      color: '#8b5cf6',
      highlightColor: '#ff9ffc',
    })
  })

  test('keeps each valid override when the other color is invalid', () => {
    assert.deepEqual(
      getBannerEffectColors('aurora', '#ffffff', '#18c977', '#12345678'),
      { color: '#18c977', highlightColor: '#fff7d1' }
    )
    assert.deepEqual(
      getBannerEffectColors('meteors', '#15122c', 'red', '#fde047'),
      { color: '#81dcff', highlightColor: '#fde047' }
    )
  })
})
