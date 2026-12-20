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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { SubscriptionPurchaseDialog } from '@/features/subscriptions/components/dialogs/subscription-purchase-dialog'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { AffiliateRewardsCard } from '../affiliate-rewards-card'
import { WalletStatsCard } from '../wallet-stats-card'

const i18n = createInstance()
const originalStore = useSystemConfigStore.getState()
const user = {
  id: 1,
  username: 'wallet-user',
  group: 'default',
  request_count: 12,
  free_usage_limit: 0,
  free_usage_used: 0,
  free_usage_remaining: 0,
  free_usage_active: false,
  quota: 9_007_199_254_740_992,
  quota_exact: '9007199254740993',
  used_quota: 9_007_199_254_740_996,
  used_quota_exact: '9007199254740995',
  aff_quota: 9_007_199_254_740_996,
  aff_quota_exact: '9007199254740997',
  aff_history_quota: 9_007_199_254_741_000,
  aff_history_quota_exact: '9007199254740999',
  aff_count: 2,
}

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'en',
    fallbackLng: false,
    resources: { en: { translation: {} }, vi: { translation: {} } },
  })
  originalStore.setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: 'TOKENS' },
  })
})
afterEach(() => {
  cleanup()
  useSystemConfigStore.setState(originalStore)
})

it('shows all wallet and affiliate units without truncating digits and updates grouping on a language change', async () => {
  render(
    <I18nextProvider i18n={i18n}>
      <WalletStatsCard user={user} />
      <AffiliateRewardsCard user={user} affiliateLink='' onTransfer={vi.fn()} />
    </I18nextProvider>
  )
  expect(screen.getByText('9,007,199,254,740,993')).toBeVisible()
  expect(screen.getByText('9,007,199,254,740,995')).toBeVisible()
  expect(screen.getByText('9,007,199,254,740,997')).not.toHaveClass('truncate')
  expect(screen.getByText('9,007,199,254,740,999')).toBeVisible()
  await act(() => i18n.changeLanguage('vi'))
  expect(screen.getByText('9.007.199.254.740.993')).toBeVisible()
  expect(screen.getByText('9.007.199.254.740.997')).toBeVisible()
})

it('shows the full available wallet balance when purchasing a subscription', async () => {
  const client = new QueryClient()
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <SubscriptionPurchaseDialog
          open
          onOpenChange={vi.fn()}
          userQuota={user.quota}
          userQuotaExact={user.quota_exact}
          plan={{
            plan: {
              id: 1,
              title: 'Monthly',
              currency: 'USD',
              price_amount: 1,
              duration_unit: 'month',
              duration_value: 1,
              quota_reset_period: 'never',
              enabled: true,
              sort_order: 1,
              allow_balance_pay: true,
              allow_wallet_overflow: true,
              total_amount: 0,
              max_purchase_per_user: 0,
            },
          }}
        />
      </QueryClientProvider>
    </I18nextProvider>
  )
  await screen.findByRole('dialog')
  expect(screen.getByText('9,007,199,254,740,993')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Pay with Balance' })).toBeEnabled()
})
