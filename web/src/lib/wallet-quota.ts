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
import { toIntlLocale } from '@/i18n/languages'

import { formatQuotaWithCurrency, getCurrencyDisplay } from './currency'

// Matches common.MaxWalletQuota. This limits a single adjustment, never a balance.
export const MAX_WALLET_QUOTA = 2_147_483_647
// Match the server's refund reserve for manual wallet adjustments.
export const MAX_WALLET_BALANCE = (1n << 63n) - 1n - BigInt(MAX_WALLET_QUOTA)

// Only use the legacy JSON number if the browser can represent it exactly.
// Keep bigint out of query caches, persisted auth state, and request payloads.
export function walletUnits(value: unknown, exact?: unknown): bigint | null {
  if (typeof exact === 'string' && /^-?(0|[1-9]\d{0,18})$/.test(exact)) {
    const units = BigInt(exact)
    if (BigInt.asIntN(64, units) === units) return units
  }
  if (typeof value === 'bigint') return value
  if (typeof value === 'number' && Number.isSafeInteger(value)) {
    return BigInt(value)
  }
  return null
}

// Keep the configured decimal rate exact, including scientific notation.
function decimalRatio(value: number) {
  const [mantissa, exponent = '0'] = String(value).split('e')
  const [integer, fraction = ''] = mantissa.split('.')
  const scale = fraction.length - Number(exponent)
  return {
    numerator: BigInt(integer + fraction) * 10n ** BigInt(Math.max(0, -scale)),
    denominator: 10n ** BigInt(Math.max(0, scale)),
  }
}

type WalletFormatOptions = {
  language?: string
  showSymbol?: boolean
  precise?: boolean
  plain?: boolean
}

export function formatWalletQuota(
  value: number | bigint | null | undefined,
  exact?: unknown,
  options: WalletFormatOptions = {}
): string {
  const units = walletUnits(value, exact)
  if (units === null) return '-'
  const locale = toIntlLocale(options.language)
  const showSymbol = options.showSymbol ?? true
  const magnitude = units < 0n ? -units : units
  // Keep the existing compact display for ordinary cards. In previews and
  // audit trails even a one-unit change must remain visible.
  if (!options.precise && !options.plain && magnitude <= MAX_WALLET_QUOTA) {
    return formatQuotaWithCurrency(Number(units), { locale, showSymbol })
  }
  const { config, meta } = getCurrencyDisplay()
  if (meta.kind === 'tokens') {
    return options.plain
      ? units.toString()
      : new Intl.NumberFormat(locale).format(units)
  }
  if (
    !Number.isFinite(meta.exchangeRate) ||
    !Number.isFinite(config.quotaPerUnit)
  ) {
    return '-'
  }
  const rate = decimalRatio(meta.exchangeRate)
  const perUnit = decimalRatio(config.quotaPerUnit)
  const numerator = magnitude * rate.numerator * perUnit.denominator
  const denominator = rate.denominator * perUnit.numerator
  // Round only at the display boundary (e.g. a non-terminating exchange rate).
  const scale = 10n ** 18n
  const scaled = (numerator * scale + denominator / 2n) / denominator
  const whole = scaled / scale
  const fraction = (scaled % scale)
    .toString()
    .padStart(18, '0')
    .replace(/0+$/, '')
  const negative = units < 0n && scaled !== 0n
  if (options.plain) {
    return `${negative ? '-' : ''}${whole}.${fraction.padEnd(6, '0')}`
  }

  // Localize the integer as bigint. Passing a combined decimal to Number()
  // would round the low digits a second time.
  const formatter = new Intl.NumberFormat(locale, {
    ...(showSymbol &&
      meta.kind === 'currency' && {
        style: 'currency',
        currency: meta.currencyCode,
        currencyDisplay: 'narrowSymbol',
      }),
    minimumFractionDigits: fraction.length,
    maximumFractionDigits: fraction.length,
  })
  const signedWhole = negative ? -whole || -0 : whole
  const text = formatter
    .formatToParts(signedWhole)
    .map((part) => (part.type === 'fraction' ? fraction : part.value))
    .join('')
  return showSymbol && meta.kind === 'custom' ? `${meta.symbol} ${text}` : text
}
