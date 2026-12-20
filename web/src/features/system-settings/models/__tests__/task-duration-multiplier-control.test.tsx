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
import { describe, test } from 'vitest'

import type {
  ModelPricingEditorPanelHandle,
  ModelRatioData,
} from '../model-pricing-sheet'

const { act, createRef } = await import('react')
const { createRoot } = await import('react-dom/client')
const { createInstance } = await import('i18next')
const { I18nextProvider, initReactI18next } = await import('react-i18next')
const { ModelPricingEditorPanel }: typeof import('../model-pricing-sheet') =
  await import('../model-pricing-sheet')

const i18n = createInstance()
await i18n.use(initReactI18next).init({
  lng: 'en',
  resources: { en: { translation: {} } },
})

describe('task duration multiplier control', () => {
  test('loads the disabled setting and persists a user toggle', async () => {
    const container = document.createElement('div')
    document.body.append(container)
    const root = createRoot(container)
    const panelRef = createRef<ModelPricingEditorPanelHandle>()

    await act(async () => {
      root.render(
        <QueryClientProvider client={new QueryClient()}>
          <I18nextProvider i18n={i18n}>
            <ModelPricingEditorPanel
              ref={panelRef}
              editData={{
                name: 'video-model',
                price: '0.2',
                billingMode: 'per-request',
                multiplyByDuration: false,
              }}
            />
          </I18nextProvider>
        </QueryClientProvider>
      )
    })

    let result: ModelRatioData | null | undefined
    await act(async () => {
      result = await panelRef.current?.commitDraft()
    })
    assert.equal(result?.multiplyByDuration, false)

    const label = [...container.querySelectorAll('label')].find(
      (item) => item.textContent === 'Multiply fixed video price by duration'
    )
    assert.ok(label)
    const switchControl = label.control
    assert.ok(switchControl)

    await act(async () => {
      switchControl.click()
    })
    await act(async () => {
      result = await panelRef.current?.commitDraft()
    })

    assert.equal(result?.multiplyByDuration, true)

    await act(async () => root.unmount())
    container.remove()
  })
})
