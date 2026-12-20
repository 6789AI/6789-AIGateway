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
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import i18next, { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { toast } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { Wallet } from '..'

const i18n = createInstance()
const client = new QueryClient({
  defaultOptions: { queries: { retry: false } },
})
const success = (data: unknown) => ({ data: { success: true, data } })
beforeEach(async () => {
  await i18n
    .use(initReactI18next)
    .init({ lng: 'en', resources: { en: { translation: {} } } })
  vi.spyOn(api, 'post').mockResolvedValue(success(500_000))
})
afterEach(() => {
  cleanup()
  client.clear()
  useSystemConfigStore
    .getState()
    .setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG } })
  vi.restoreAllMocks()
})

function renderWallet(initialShowHistory?: boolean) {
  return render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <Wallet initialShowHistory={initialShowHistory} />
      </QueryClientProvider>
    </I18nextProvider>
  )
}

function walletResponse(url: string) {
  if (url.startsWith('/api/user/topup/self')) {
    return success({ items: [], total: 0 })
  }
  if (url === '/api/subscription/plans') return success([])
  if (url === '/api/user/aff') return success('abc')
  if (url === '/api/user/self') {
    return success({
      quota: 9_007_199_254_740_992,
      quota_exact: '9007199254740993',
    })
  }
  return success({})
}

it('opens billing history for the return URL and clears its query string', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => walletResponse(url))
  const previous = window.location.href
  try {
    window.history.replaceState({}, '', '/wallet?show_history=true')
    renderWallet(true)
    expect(
      await screen.findByRole('dialog', { name: 'Billing History' })
    ).toBeVisible()
    expect(window.location.search).toBe('')
  } finally {
    window.history.replaceState({}, '', previous)
  }
})

it('retains the post-redemption wallet value when the original request finishes last', async () => {
  let first = true
  let finishInitial!: (value: ReturnType<typeof success>) => void
  const pending = new Promise<ReturnType<typeof success>>((resolve) => {
    finishInitial = resolve
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/user/self' && first) {
      first = false
      return pending
    }
    return walletResponse(url)
  })
  renderWallet()
  fireEvent.change(
    await screen.findByPlaceholderText('Enter your redemption code'),
    { target: { value: 'demo' } }
  )
  fireEvent.click(screen.getByRole('button', { name: 'Redeem' }))
  const exact = /18,014,398,509\.481986/
  expect(await screen.findByText(exact)).toBeVisible()
  await act(async () => finishInitial(success({ quota: 0 })))
  expect(screen.getByText(exact)).toBeVisible()
})

it('shows the localized token multiple on selection and only confirms a valid quote', async () => {
  await i18next.init({ lng: 'zh', resources: { zh } })
  const notice = vi.spyOn(toast, 'error').mockReturnValue('payment')
  vi.spyOn(api, 'get').mockImplementation(async (url) =>
    url === '/api/user/topup/info'
      ? success({
          enable_online_topup: true,
          min_topup: 500000,
          pay_methods: [{ type: 'alipay', name: 'Alipay' }],
        })
      : walletResponse(url)
  )
  vi.mocked(api.post).mockImplementation(async (_url, body) => {
    if ((body as { amount: number }).amount === 5250000) {
      return {
        data: {
          message: 'error',
          data: 'Top-up amount must be a multiple of 500000 tokens',
          message_key: 'Top-up amount must be a multiple of {{unit}} tokens',
          message_params: { unit: '500000' },
        },
      }
    }
    return { data: { message: 'success', data: '11.00' } }
  })
  renderWallet()
  const amount = await screen.findByLabelText('Custom Amount')
  const method = screen.getByRole('button', { name: 'Alipay' })
  fireEvent.change(amount, { target: { value: '5250000' } })
  expect(notice).not.toHaveBeenCalled()
  fireEvent.click(method)
  await waitFor(() =>
    expect(notice).toHaveBeenCalledWith('充值数量必须是 500000 的整数倍')
  )
  expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  fireEvent.change(amount, { target: { value: '5500000' } })
  fireEvent.click(method)
  expect(await screen.findByRole('alertdialog')).toBeVisible()
})

it('quotes tokens in whole recharge units while showing token quantities', async () => {
  const status = {
    quota_display_type: 'TOKENS',
    quota_per_unit: 500000,
    usd_exchange_rate: 7,
    price: 1,
  }
  useSystemConfigStore.getState().setConfig({
    currency: {
      ...DEFAULT_CURRENCY_CONFIG,
      quotaDisplayType: 'TOKENS',
      quotaPerUnit: 500000,
      usdExchangeRate: 7,
    },
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/status') return success(status)
    if (url === '/api/user/topup/info') {
      return success({
        enable_online_topup: true,
        min_topup: 1,
        amount_options: [5500000],
        pay_methods: [
          { type: 'alipay', name: 'Alipay' },
          { type: 'stripe', name: 'Stripe', min_topup: '2' },
        ],
      })
    }
    return walletResponse(url)
  })
  vi.mocked(api.post).mockImplementation(async (_url, body) => ({
    data: {
      message: 'success',
      data: ((body as { amount: number }).amount / 500000).toFixed(2),
    },
  }))
  renderWallet()
  const custom = await screen.findByLabelText('Custom Amount')
  await waitFor(() => expect(custom).toHaveValue(500000))
  expect(custom).toHaveAttribute('min', '500000')
  expect(screen.getByRole('button', { name: /Stripe/ })).toBeDisabled()
  const preset = screen.getByRole('button', { name: /Estimated cost 11$/ })
  expect(preset).toHaveTextContent('5,500,000 tokens')
  fireEvent.click(preset)
  expect(custom).toHaveValue(5500000)
  expect(screen.getByRole('button', { name: 'Stripe' })).toBeEnabled()
  fireEvent.click(screen.getByRole('button', { name: 'Alipay' }))
  const dialog = await screen.findByRole('alertdialog')
  expect(dialog).toHaveTextContent('5,500,000 tokens')
  expect(dialog).not.toHaveTextContent('$5,500,000')
  expect(dialog).toHaveTextContent('You Pay11')
  for (const [language, label] of [
    ['zhCN', '5,500,000'],
    ['zhTW', '5,500,000'],
    ['ja', '5,500,000'],
    ['fr', '5 500 000'],
    ['ru', '5 500 000'],
    ['vi', '5.500.000'],
    ['not_a_locale', '5,500,000'],
    ['en', '5,500,000'],
  ]) {
    await act(async () => {
      await i18n.changeLanguage(language)
    })
    expect(dialog).toHaveTextContent(`${label} tokens`)
    expect(preset).toHaveTextContent(`${label} tokens`)
  }
})

it('clears the quote and disables payment for invalid amounts, even if a confirmation is pending', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/user/topup/info') {
      return success({
        enable_online_topup: true,
        min_topup: 1,
        pay_methods: [{ type: 'alipay', name: 'Alipay' }],
        enable_waffo_topup: true,
        waffo_pay_methods: [{ name: 'Waffo' }],
      })
    }
    return walletResponse(url)
  })
  let finish!: () => void
  const pending = new Promise<void>((resolve) => {
    finish = resolve
  })
  let waitForConfirmation = false
  vi.mocked(api.post).mockImplementation(async (_url, body) => {
    if (waitForConfirmation) await pending
    return {
      data: {
        message: 'success',
        data: String((body as { amount: number }).amount),
      },
    }
  })
  renderWallet()
  const custom = await screen.findByLabelText('Custom Amount')
  fireEvent.change(custom, { target: { value: '200' } })
  expect(await screen.findByText('200')).toBeVisible()
  waitForConfirmation = true
  fireEvent.click(screen.getByRole('button', { name: 'Alipay' }))
  fireEvent.change(custom, { target: { value: '-1' } })
  await act(async () => finish())
  expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  expect(screen.queryByText('200')).not.toBeInTheDocument()
  for (const value of ['-1', '2.5', '0', '']) {
    fireEvent.change(custom, { target: { value } })
    expect(screen.getByRole('button', { name: /Alipay/ })).toBeDisabled()
    expect(screen.getByRole('button', { name: /Waffo/ })).toBeDisabled()
  }
  fireEvent.change(custom, { target: { value: '20' } })
  fireEvent.click(screen.getByRole('button', { name: 'Alipay' }))
  expect(await screen.findByRole('alertdialog')).toHaveTextContent('You Pay20')
})

it('uses the Stripe minimum for default token presets and displays the actual credited quota', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/status') {
      return success({
        quota_display_type: 'TOKENS',
        quota_per_unit: 500000,
        usd_exchange_rate: 7,
        price: 1,
        stripe_unit_price: 2,
      })
    }
    if (url === '/api/user/topup/info') {
      return success({
        enable_stripe_topup: true,
        stripe_min_topup: 2,
        amount_options: [10, 20, 50],
        discount: { 1000000: 0.5 },
        pay_methods: [{ type: 'stripe', name: 'Stripe' }],
      })
    }
    return walletResponse(url)
  })
  vi.mocked(api.post).mockImplementation(async (url, body) => {
    if (
      url === '/api/user/stripe/amount' &&
      (body as { amount: number }).amount === 1000000
    ) {
      return {
        data: { message: 'success', data: '1.50', credited_quota: 750000 },
      }
    }
    return { data: { message: 'error', data: 'invalid amount' } }
  })
  renderWallet()
  const amount = await screen.findByLabelText('Custom Amount')
  await waitFor(() => expect(amount).toHaveValue(1000000))
  const preset = screen.getByRole('button', { name: /^1,000,000 tokens/ })
  await waitFor(() => expect(preset).toHaveTextContent('Estimated cost 1.5'))
  fireEvent.change(amount, { target: { value: '1200000' } })
  expect(screen.getByRole('button', { name: /Stripe/ })).toBeDisabled()
  expect(screen.getByRole('alert')).toHaveTextContent(
    'must be a multiple of 500000 tokens'
  )
  fireEvent.click(preset)
  fireEvent.click(screen.getByRole('button', { name: 'Stripe' }))
  const dialog = await screen.findByRole('alertdialog')
  expect(dialog).toHaveTextContent('750,000 tokens')
  expect(dialog).toHaveTextContent('You Pay1.5')
})
