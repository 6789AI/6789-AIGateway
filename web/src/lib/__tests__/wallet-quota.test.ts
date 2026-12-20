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
import { afterEach, expect, it } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { formatWalletQuota } from '../wallet-quota'

afterEach(() => {
  useSystemConfigStore
    .getState()
    .setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG } })
})

it.each(['en', 'zhCN', 'zhTW', 'fr', 'ja', 'ru', 'vi', 'invalid_locale'])(
  'formats exact signed int64 token balances in %s',
  (language) => {
    useSystemConfigStore.getState().setConfig({
      currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: 'TOKENS' },
    })
    const result = formatWalletQuota(
      -9223372036854776000,
      '-9223372036854775808',
      { language }
    )
    expect(result.replaceAll(/[,\s.]/g, '')).toBe('-9223372036854775808')
    expect(
      formatWalletQuota(9223372036854776000, '9223372036854775807', {
        language,
      }).replaceAll(/[,\s.]/g, '')
    ).toBe('9223372036854775807')
  }
)

it('does not invent low digits when a legacy or malformed response lacks a usable balance', () => {
  expect(formatWalletQuota(500000, undefined, { language: 'en' })).toBe('$1')
  expect(formatWalletQuota(500000, 'not a number', { language: 'en' })).toBe(
    '$1'
  )
  expect(formatWalletQuota(1e16, undefined)).toBe('-')
  expect(formatWalletQuota(1e16, '9223372036854775808')).toBe('-')
  expect(formatWalletQuota(1e16, '1e16')).toBe('-')
  expect(
    formatWalletQuota(9007199254740991, undefined, { language: 'en' })
  ).toBe('$18,014,398,509.481982')
})

it('applies exchange rates before rounding, even at int64 scale', () => {
  useSystemConfigStore.getState().setConfig({
    currency: {
      ...DEFAULT_CURRENCY_CONFIG,
      quotaDisplayType: 'CNY',
      usdExchangeRate: 7.2,
    },
  })
  expect(formatWalletQuota(1e16, '10000000000000007', { language: 'en' })).toBe(
    '¥144,000,000,000.0001008'
  )
  useSystemConfigStore.getState().setConfig({
    currency: {
      ...DEFAULT_CURRENCY_CONFIG,
      quotaDisplayType: 'CUSTOM',
      customCurrencySymbol: 'C',
      customCurrencyExchangeRate: 1e-7,
    },
  })
  expect(
    formatWalletQuota(-1e16, '-10000000000000001', { language: 'en' })
  ).toBe('C -2,000.0000000000002')
})
