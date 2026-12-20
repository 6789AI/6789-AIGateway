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
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { TransferDialog } from '../transfer-dialog'

const originalStore = useSystemConfigStore.getState()
const i18n = createInstance()
beforeEach(async () => {
  await i18n
    .use(initReactI18next)
    .init({ lng: 'en', resources: { en: { translation: {} } } })
})
afterEach(() => {
  cleanup()
  useSystemConfigStore.setState(originalStore)
})

it.each([
  { mode: 'TOKENS', maximum: '2147483647', above: '2147483648' },
  { mode: 'USD', maximum: '4294.967294', above: '4294.967296' },
] as const)(
  'permits exactly one maximum transfer from a huge balance in $mode',
  async ({ mode, maximum, above }) => {
    originalStore.setConfig({
      currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: mode },
    })
    const onConfirm = vi.fn().mockResolvedValue(true)
    render(
      <I18nextProvider i18n={i18n}>
        <TransferDialog
          open
          onOpenChange={vi.fn()}
          onConfirm={onConfirm}
          transferring={false}
          availableQuota={9_007_199_254_740_992}
          availableQuotaExact='9007199254740993'
        />
      </I18nextProvider>
    )
    const input = await screen.findByRole('spinbutton', {
      name: 'Transfer Amount',
    })
    const submit = screen.getByRole('button', { name: 'Transfer' })
    expect(input).toHaveAttribute('max', maximum)
    if (mode === 'TOKENS') {
      expect(screen.getByText('9,007,199,254,740,993')).toBeVisible()
      expect(screen.getByText(/Max 2,147,483,647/)).toBeVisible()
    } else {
      expect(screen.getByText(/Max \$4,294\.967294/)).toBeVisible()
    }
    fireEvent.change(input, { target: { value: above } })
    expect(submit).toBeDisabled()
    fireEvent.change(input, { target: { value: maximum } })
    expect(input).toBeValid()
    expect(submit).toBeEnabled()
    fireEvent.click(submit)
    expect(onConfirm).toHaveBeenCalledWith(2_147_483_647)
  }
)

it('still respects the actual available rewards when below the single transfer cap', async () => {
  originalStore.setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: 'TOKENS' },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <TransferDialog
        open
        onOpenChange={vi.fn()}
        onConfirm={vi.fn()}
        transferring={false}
        availableQuota={750_000}
      />
    </I18nextProvider>
  )
  const input = await screen.findByRole('spinbutton', {
    name: 'Transfer Amount',
  })
  expect(input).toHaveAttribute('max', '750000')
  const submit = screen.getByRole('button', { name: 'Transfer' })
  fireEvent.change(input, { target: { value: '750001' } })
  expect(submit).toBeDisabled()
  fireEvent.change(input, { target: { value: '499999' } })
  expect(submit).toBeDisabled()
  fireEvent.change(input, { target: { value: '750000' } })
  expect(input).toBeValid()
  expect(submit).toBeEnabled()
})
