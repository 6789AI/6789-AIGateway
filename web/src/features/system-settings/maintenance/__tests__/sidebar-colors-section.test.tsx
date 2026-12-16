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
import { after, describe, test } from 'node:test'

import { Window } from 'happy-dom'

const domWindow = new Window({ url: 'http://localhost/' })
const domGlobals = [
  'window',
  'document',
  'navigator',
  'HTMLElement',
  'HTMLInputElement',
  'SVGElement',
  'Node',
  'Element',
  'Event',
  'CustomEvent',
  'MutationObserver',
  'requestAnimationFrame',
  'cancelAnimationFrame',
  'getComputedStyle',
] as const

const originalGlobals = new Map<string, PropertyDescriptor | undefined>()
for (const key of [...domGlobals, 'IS_REACT_ACT_ENVIRONMENT'] as const) {
  originalGlobals.set(key, Object.getOwnPropertyDescriptor(globalThis, key))
  Object.defineProperty(globalThis, key, {
    configurable: true,
    value: key === 'IS_REACT_ACT_ENVIRONMENT' ? true : domWindow[key],
  })
}

const { act } = await import('react')
const { createRoot } = await import('react-dom/client')
const { QueryClient, QueryClientProvider } =
  await import('@tanstack/react-query')
const { createInstance } = await import('i18next')
const { I18nextProvider, initReactI18next } = await import('react-i18next')
const { api } = await import('@/lib/api')
const { parseSidebarModulesAdmin } = await import('@/lib/sidebar-modules')
const { SettingsPageProvider } =
  await import('../../components/settings-page-context')
const { SidebarColorsSection } = await import('../sidebar-colors-section')

const i18n = createInstance()
await i18n.use(initReactI18next).init({
  lng: 'en',
  resources: { en: { translation: {} } },
})

after(() => {
  domWindow.close()
  for (const [key, descriptor] of originalGlobals) {
    if (descriptor) Object.defineProperty(globalThis, key, descriptor)
    else Reflect.deleteProperty(globalThis, key)
  }
})

function changeInputValue(input: HTMLInputElement, value: string) {
  const valueSetter = Object.getOwnPropertyDescriptor(
    domWindow.HTMLInputElement.prototype,
    'value'
  )?.set
  assert.ok(valueSetter)
  valueSetter.call(input, value)
  input.dispatchEvent(
    new domWindow.Event('input', { bubbles: true }) as unknown as Event
  )
}

async function withEditor(
  check: (context: {
    container: HTMLElement
    clickAction: (label: string) => Promise<void>
    requests: Array<{ key: string; value: string }>
    render: (
      config: Record<string, string>,
      settings?: Record<string, unknown>
    ) => Promise<void>
  }) => Promise<void>
) {
  const requests: Array<{ key: string; value: string }> = []
  const originalPut = api.put
  api.put = (async (_url: string, body: { key: string; value: string }) => {
    requests.push(body)
    return { data: { success: true } }
  }) as typeof api.put

  const container = document.createElement('div')
  const actionsContainer = document.createElement('div')
  document.body.append(container, actionsContainer)
  const root = createRoot(container)
  const queryClient = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  })

  const render = async (
    config: Record<string, string>,
    settings: Record<string, unknown> = {}
  ) => {
    await act(async () => {
      root.render(
        <QueryClientProvider client={queryClient}>
          <I18nextProvider i18n={i18n}>
            <SettingsPageProvider actionsContainer={actionsContainer}>
              <SidebarColorsSection
                modules={parseSidebarModulesAdmin(JSON.stringify(settings))}
                config={config}
                initialSerialized={JSON.stringify(config)}
              />
            </SettingsPageProvider>
          </I18nextProvider>
        </QueryClientProvider>
      )
    })
  }
  const clickAction = async (label: string) => {
    const button = [...actionsContainer.querySelectorAll('button')].find(
      (item) => item.textContent?.trim() === label
    )
    assert.ok(button, label)
    await act(async () => button.click())
  }
  try {
    await check({ container, clickAction, requests, render })
  } finally {
    api.put = originalPut
    await act(async () => root.unmount())
    queryClient.clear()
    container.remove()
    actionsContainer.remove()
  }
}

describe('sidebar color editor', () => {
  test('wraps long names and stacks the color controls in narrow containers', async () => {
    await withEditor(async ({ container, render }) => {
      const longName = 'x'.repeat(40)
      await render({}, { moduleLabels: { personal: { topup: longName } } })
      const row = container
        .querySelector('input[name="/wallet"]')
        ?.closest('[data-slot="form-item"]')
      assert.ok(row)
      assert.ok(
        row.querySelector('.wrap-anywhere')?.textContent?.includes(longName)
      )
      assert.ok(row.classList.contains('grid-cols-1'))
      assert.ok(row.classList.contains('@md:grid-cols-[minmax(0,1fr)_14rem]'))
      const grid = row.closest('[class~="@5xl:grid-cols-2"]')
      assert.ok(grid?.classList.contains('grid-cols-1'))
      assert.ok(grid?.closest('[class~="@container"]'))
    })
  })

  test('matches renamed groups and items to their existing colors even when hidden', async () => {
    await withEditor(async ({ container, render }) => {
      await render(
        { '/redemption-topup': '#2255FF' },
        {
          personal: { redemptionTopup: false },
          moduleLabels: {
            personal: {
              title: 'My account',
              redemptionTopup: 'GPT会员代购',
              topup: 'Wallet',
            },
            chat: { chat: 'Conversations' },
          },
        }
      )
      assert.match(container.textContent ?? '', /My account\s*\(Personal\)/)
      const redemption = container.querySelector<HTMLInputElement>(
        'input[name="/redemption-topup"]'
      )
      assert.ok(redemption)
      assert.match(
        redemption.labels?.[0]?.textContent ?? '',
        /GPT会员代购\s*\(Redemption Code Top-up\)/
      )
      assert.equal(redemption.value, '#2255FF')
      assert.match(container.textContent ?? '', /Conversations\s*\(Chat\)/)
      assert.doesNotMatch(container.textContent ?? '', /Wallet\s*\(Wallet\)/)
      assert.ok(container.querySelector('input[name="chat-presets"]'))
    })
  })

  test('keeps unsaved colors through a rename and saves by the original route', async () => {
    await withEditor(async ({ container, clickAction, requests, render }) => {
      await render({})
      const input = container.querySelector<HTMLInputElement>(
        'input[name="/redemption-topup"]'
      )
      assert.ok(input)
      await act(async () => changeInputValue(input, '#AB126F'))
      await render(
        {},
        { moduleLabels: { personal: { redemptionTopup: 'Member shop' } } }
      )
      assert.match(container.textContent ?? '', /Member shop/)
      assert.equal(
        container.querySelector<HTMLInputElement>(
          'input[name="/redemption-topup"]'
        )?.value,
        '#AB126F'
      )
      await clickAction('Save colors')
      assert.equal(requests.length, 1)
      assert.equal(requests[0].key, 'SidebarNavColors')
      assert.deepEqual(JSON.parse(requests[0].value), {
        '/redemption-topup': '#AB126F',
      })
    })
  })

  test('rejects an invalid color, saves selected buttons, and restores defaults', async () => {
    await withEditor(async ({ container, clickAction, requests, render }) => {
      await render({})
      const walletInput = container.querySelector<HTMLInputElement>(
        'input[name="/wallet"]'
      )
      const keysInput = container.querySelector<HTMLInputElement>(
        'input[name="/keys"]'
      )
      assert.ok(walletInput)
      assert.ok(keysInput)

      await act(async () => {
        changeInputValue(walletInput, '#D57412')
        changeInputValue(keysInput, 'red')
      })
      await clickAction('Save colors')
      assert.equal(requests.length, 0)
      assert.match(container.textContent ?? '', /Invalid color/)

      await act(async () => {
        changeInputValue(keysInput, '#1256AB')
      })
      await clickAction('Save colors')
      assert.equal(requests.length, 1)
      assert.equal(requests[0].key, 'SidebarNavColors')
      assert.deepEqual(JSON.parse(requests[0].value), {
        '/keys': '#1256AB',
        '/wallet': '#D57412',
      })

      const savedColors = { '/keys': '#1256AB', '/wallet': '#D57412' }
      await render(savedColors)
      await clickAction('Reset to default')
      await clickAction('Save colors')
      assert.equal(requests.length, 2)
      assert.deepEqual(JSON.parse(requests[1].value), {})
    })
  })
})
