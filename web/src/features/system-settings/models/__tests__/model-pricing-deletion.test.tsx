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

import type { ComponentProps } from 'react'
import { test } from 'vitest'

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
import { SettingsPageProvider } from '../../components/settings-page-context'

window.history.replaceState(null, '', '/system-settings/billing/model-pricing')
const { act } = await import('react')
const { createRoot } = await import('react-dom/client')
const { useForm } = await import('react-hook-form')
const { QueryClient, QueryClientProvider } =
  await import('@tanstack/react-query')
const { createInstance } = await import('i18next')
const { I18nextProvider, initReactI18next } = await import('react-i18next')
const { ModelRatioForm } = await import('../model-ratio-form')

const i18n = createInstance()
await i18n.use(initReactI18next).init({
  lng: 'en',
  resources: { en: { translation: {} } },
})

type ModelFormValues = ComponentProps<typeof ModelRatioForm>['savedValues']

const modelName = 'draft-image-model'

function PricingFormFixture(props: {
  onSave: (values: ModelFormValues) => Promise<void>
}) {
  const savedValues: ModelFormValues = {
    ModelPrice: JSON.stringify({ [modelName]: 2 }),
    ModelRatio: '{}',
    CacheRatio: '{}',
    CreateCacheRatio: '{}',
    CompletionRatio: '{}',
    ImageRatio: '{}',
    AudioRatio: '{}',
    AudioCompletionRatio: '{}',
    ExposeRatioEnabled: false,
    FreeModelBannerEnabled: false,
    BillingMode: '{}',
    PluginBillingExpr: '{}',
    BillingExpr: '{}',
    PriceSchedules: '{}',
    TaskDurationMultiplier: '{}',
    VideoResolutionPrices: '{}',
  }
  const form = useForm({ defaultValues: savedValues })

  return (
    <ModelRatioForm
      form={form}
      savedValues={savedValues}
      onSave={props.onSave}
      onReset={() => {}}
      isSaving={false}
      isResetting={false}
    />
  )
}

async function renderPricingForm(
  onSave: ComponentProps<typeof PricingFormFixture>['onSave']
) {
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  const queryClient = new QueryClient()
  await act(async () => {
    root.render(
      <QueryClientProvider client={queryClient}>
        <I18nextProvider i18n={i18n}>
          <SettingsPageProvider actionsContainer={container}>
            <PricingFormFixture onSave={onSave} />
          </SettingsPageProvider>
        </I18nextProvider>
      </QueryClientProvider>
    )
  })
  return {
    container,
    cleanup: async () => {
      await act(async () => root.unmount())
      queryClient.clear()
      container.remove()
      localStorage.clear()
    },
  }
}

function findModelNameCell(container: HTMLElement) {
  const cell = [...container.querySelectorAll('td')].find(
    (element) => element.textContent.trim() === modelName
  )
  assert.ok(cell, 'Expected the configured model row')
  return cell
}

async function deleteModelFromMenu(cell: HTMLTableCellElement) {
  const menuButton = cell
    .closest('tr')
    ?.querySelector<HTMLButtonElement>('button[aria-label="Open menu"]')
  assert.ok(menuButton, 'Expected the model row action menu')
  await act(async () => menuButton.click())
  const deleteAction = [
    ...document.querySelectorAll<HTMLElement>('[role="menuitem"]'),
  ].find((item) => item.textContent.trim() === 'Delete')
  assert.ok(deleteAction, 'Expected Delete in the open model action menu')
  await act(async () => deleteAction.click())
}

test('deleting the open model through the row menu closes its pricing editor', async (t) => {
  const { container, cleanup } = await renderPricingForm(async () => {})
  t.onTestFinished(cleanup)
  const cell = findModelNameCell(container)
  await act(async () => cell.click())
  assert.ok(
    [...container.querySelectorAll('h3')].some(
      (heading) => heading.textContent.trim() === 'Edit model pricing'
    )
  )

  await deleteModelFromMenu(cell)

  assert.ok(container.textContent.includes('Select a model to edit pricing'))
})

test('a deletion can be saved from the visual list when no editor is open', async (t) => {
  const savedValues: ModelFormValues[] = []
  const { container, cleanup } = await renderPricingForm(async (values) => {
    savedValues.push(values)
  })
  t.onTestFinished(cleanup)
  await deleteModelFromMenu(findModelNameCell(container))

  const saveButton = [...container.querySelectorAll('button')].find((button) =>
    button.textContent.trim().startsWith('Save model prices')
  )
  assert.ok(saveButton, 'Expected a Save button after deleting the last row')
  await act(async () => saveButton.click())
  const confirm = [...document.querySelectorAll('button')].find(
    (button) => button.textContent.trim() === 'Confirm and save'
  )
  assert.ok(confirm)
  await act(async () => confirm.click())

  assert.equal(savedValues.length, 1)
  assert.equal(savedValues[0].ModelPrice, '{}')
})
