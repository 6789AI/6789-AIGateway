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
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { SubscriptionPurchaseDialog } from '@/features/subscriptions/components/dialogs/subscription-purchase-dialog'
import { subscriptionPlanSchema } from '@/features/subscriptions/types'
import { api } from '@/lib/api'

import { SubscriptionPlansCard } from '../subscription-plans-card'

const client = new QueryClient()
const i18n = createInstance()
beforeEach(async () => {
  await i18n
    .use(initReactI18next)
    .init({ lng: 'en', resources: { en: { translation: {} } } })
})
afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
  vi.useRealTimers()
})

it('defaults to the first payment method on each new purchase', async () => {
  const user = userEvent.setup()
  const methods = [
    { name: 'Card', type: 'card' },
    { name: 'Cash', type: 'cash' },
  ]
  const plan = {
    plan: subscriptionPlanSchema.parse({
      id: 1,
      title: 'Monthly',
      price_amount: 1,
      duration_unit: 'month',
      duration_value: 1,
      quota_reset_period: 'never',
      enabled: true,
      sort_order: 1,
      total_amount: 0,
      max_purchase_per_user: 0,
    }),
  }
  const purchase = (open: boolean) => (
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <SubscriptionPurchaseDialog
          open={open}
          onOpenChange={vi.fn()}
          plan={plan}
          enableOnlineTopUp
          epayMethods={methods}
        />
      </QueryClientProvider>
    </I18nextProvider>
  )
  const view = render(purchase(true))
  const input = await screen.findByRole('combobox')
  expect(input).toHaveValue('Card')
  await user.click(input)
  await user.click(await screen.findByRole('option', { name: 'Cash' }))
  expect(input).toHaveValue('Cash')
  view.rerender(purchase(false))
  view.rerender(purchase(true))
  expect(await screen.findByRole('combobox')).toHaveValue('Card')
})

it('updates an active subscription to expired while the wallet stays open', async () => {
  vi.useFakeTimers({ now: 1_800_000_000_000 })
  const sub = {
    subscription: {
      id: 1,
      plan_id: 1,
      status: 'active',
      end_time: 1_800_000_003,
    },
  }
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data:
        url === '/api/subscription/plans'
          ? []
          : { subscriptions: [sub], all_subscriptions: [sub] },
    },
  }))
  await act(async () => {
    render(
      <I18nextProvider i18n={i18n}>
        <QueryClientProvider client={client}>
          <SubscriptionPlansCard topupInfo={null} />
        </QueryClientProvider>
      </I18nextProvider>
    )
  })
  expect(screen.getByText('Active')).toBeVisible()
  await act(async () => {
    await vi.advanceTimersByTimeAsync(4000)
  })
  expect(screen.getByText('Expired')).toBeVisible()
})
