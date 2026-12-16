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
const { SettingsPageProvider } =
  await import('../../components/settings-page-context')
const { parseSidebarModulesAdmin, serializeSidebarModulesAdmin } =
  await import('../config')
const { SidebarModulesSection } = await import('../sidebar-modules-section')

const i18n = createInstance()
await i18n.use(initReactI18next).init({
  lng: 'en',
  resources: { en: { translation: {} } },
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

after(() => {
  domWindow.close()
  for (const [key, descriptor] of originalGlobals) {
    if (descriptor) Object.defineProperty(globalThis, key, descriptor)
    else Reflect.deleteProperty(globalThis, key)
  }
})

function button(container: HTMLElement, text: string) {
  const control = [...container.querySelectorAll('button')].find(
    (element) =>
      (element.getAttribute('aria-label') ?? element.textContent?.trim()) ===
      text
  )
  assert.ok(control, text)
  return control
}

async function withEditor(
  settings: Record<string, unknown>,
  check: (context: {
    container: HTMLElement
    consoleArea: HTMLElement
    actions: HTMLElement
    requests: { key: string; value: string }[]
    reload: (value: string) => Promise<void>
  }) => Promise<void>
) {
  const requests: { key: string; value: string }[] = []
  const originalPut = api.put
  api.put = (async (_url: string, data: { key: string; value: string }) => {
    requests.push(data)
    return { data: { success: true } }
  }) as typeof api.put
  const container = document.createElement('div')
  const actions = document.createElement('div')
  document.body.append(container, actions)
  const root = createRoot(container)
  const client = new QueryClient()
  const reload = async (value: string) => {
    const config = parseSidebarModulesAdmin(value)
    await act(async () => {
      root.render(
        <QueryClientProvider client={client}>
          <I18nextProvider i18n={i18n}>
            <SettingsPageProvider actionsContainer={actions}>
              <SidebarModulesSection
                config={config}
                initialSerialized={serializeSidebarModulesAdmin(config)}
              />
            </SettingsPageProvider>
          </I18nextProvider>
        </QueryClientProvider>
      )
    })
  }
  try {
    await reload(JSON.stringify(settings))
    const consoleArea = container.querySelector<HTMLElement>(
      'fieldset[aria-label="Console area"]'
    )
    assert.ok(consoleArea)
    await check({ container, consoleArea, actions, requests, reload })
  } finally {
    api.put = originalPut
    await act(async () => root.unmount())
    client.clear()
    container.remove()
    actions.remove()
  }
}

const docs = {
  key: 'custom-docs',
  label: 'Guide',
  href: '/docs?type=api#keys',
  enabled: true,
}

describe('built-in sidebar labels', () => {
  test('edits labels independently of switches and links, including entries with a shared switch', async () => {
    await withEditor(
      { console: { log: false }, customLinks: { console: [docs] } },
      async ({ container, actions, requests, reload }) => {
        for (const [title, label] of [
          ['Console area', '开发者'],
          ['Overview', '用量概览'],
          ['Dashboard', '统计面板'],
          ['Usage logs', ' 调用明细 '],
          ['System Info', '运行状态'],
        ]) {
          await act(async () => button(container, `Rename ${title}`).click())
          const input = container.querySelector<HTMLInputElement>(
            `input[placeholder="${title}"]`
          )
          assert.ok(input)
          assert.equal(input.maxLength, 40)
          await act(async () => changeInputValue(input, label))
        }
        assert.equal(requests.length, 0)
        await act(async () => button(actions, 'Save sidebar modules').click())
        assert.equal(requests.length, 1)
        const saved = JSON.parse(requests[0].value)
        assert.deepEqual(saved.moduleLabels, {
          console: {
            title: '开发者',
            overview: '用量概览',
            detail: '统计面板',
            log: '调用明细',
          },
          admin: { systemInfo: '运行状态' },
        })
        assert.equal(saved.console.log, false)
        assert.equal(saved.console.detail, true)
        assert.equal(saved.console.overview, undefined)
        assert.equal(saved.admin.systemInfo, undefined)
        assert.deepEqual(saved.customLinks.console, [docs])
        await reload(requests[0].value)
        assert.match(container.textContent ?? '', /调用明细/)
        await act(async () => button(container, 'Rename Usage logs').click())
        const input = container.querySelector<HTMLInputElement>(
          'input[placeholder="Usage logs"]'
        )
        assert.ok(input)
        assert.equal(input.value, '调用明细')
        await act(async () => changeInputValue(input, '   '))
        await act(async () => button(container, 'Done Usage logs').click())
        await act(async () => button(actions, 'Save sidebar modules').click())
        const cleared = JSON.parse(requests[1].value)
        assert.equal(cleared.moduleLabels.console.log, undefined)
        assert.equal(cleared.moduleLabels.console.detail, '统计面板')
        assert.equal(cleared.console.log, false)
        assert.deepEqual(cleared.customLinks.console, [docs])
      }
    )
  })

  test('reset removes overrides even while editing', async () => {
    await withEditor(
      { moduleLabels: { personal: { topup: 'Credits' } } },
      async ({ container, actions, requests }) => {
        await act(async () => button(container, 'Rename Wallet').click())
        await act(async () => button(actions, 'Reset to default').click())
        assert.doesNotMatch(container.textContent ?? '', /Credits/)
        await act(async () => button(actions, 'Save sidebar modules').click())
        assert.equal(JSON.parse(requests[0].value).moduleLabels, undefined)
      }
    )
  })
})

describe('sidebar link editor', () => {
  test('validates a new link, then persists its position and visibility with existing switches', async () => {
    await withEditor(
      { console: { log: false }, customLinks: { console: [docs] } },
      async ({ consoleArea, actions, requests, reload }) => {
        await act(async () => button(consoleArea, 'Add link').click())
        const rows = consoleArea.querySelectorAll('fieldset')
        assert.equal(rows.length, 2)
        const row = rows[1]
        assert.ok(button(row, 'Move down').disabled)
        const [label, href] = [
          ...row.querySelectorAll<HTMLInputElement>('input:not([type=hidden])'),
        ]
        const visible = row.querySelector<HTMLElement>('[role="switch"]')
        assert.ok(visible)
        await act(async () => changeInputValue(href, 'javascript:alert(1)'))
        await act(async () => button(actions, 'Save sidebar modules').click())
        assert.equal(requests.length, 0)
        assert.equal(label.getAttribute('aria-invalid'), 'true')
        assert.equal(href.getAttribute('aria-invalid'), 'true')
        assert.match(row.textContent ?? '', /Invalid navigation URL/)
        await act(async () => {
          changeInputValue(label, ' Support ')
          changeInputValue(href, 'https://example.com/support')
          visible.click()
        })
        await act(async () => button(row, 'Move up').click())
        await act(async () => button(actions, 'Save sidebar modules').click())
        assert.equal(requests.length, 1)
        assert.equal(requests[0].key, 'SidebarModulesAdmin')
        const saved = JSON.parse(requests[0].value)
        assert.equal(saved.console.log, false)
        assert.equal(saved.customLinks.console[0].label, 'Support')
        assert.equal(
          saved.customLinks.console[0].href,
          'https://example.com/support'
        )
        assert.equal(saved.customLinks.console[0].enabled, false)
        assert.deepEqual(saved.customLinks.console[1], docs)
        await reload(requests[0].value)
        assert.equal(consoleArea.querySelector('input')?.value, 'Support')
        assert.equal(
          consoleArea
            .querySelector('[role="switch"]')
            ?.getAttribute('aria-checked'),
          'false'
        )
      }
    )
  })

  test('removes the last link and clears custom links when resetting the sidebar', async () => {
    await withEditor(
      { customLinks: { console: [docs], personal: [docs] } },
      async ({ consoleArea, actions, requests, reload }) => {
        await act(async () => button(consoleArea, 'Remove').click())
        await act(async () => button(actions, 'Save sidebar modules').click())
        assert.deepEqual(JSON.parse(requests[0].value).customLinks, {
          personal: [docs],
        })
        await reload(requests[0].value)
        assert.equal(consoleArea.querySelector('input'), null)
        await act(async () => button(actions, 'Reset to default').click())
        await act(async () => button(actions, 'Save sidebar modules').click())
        assert.equal(JSON.parse(requests[1].value).customLinks, undefined)
      }
    )
  })

  test('disables adding a link in a hidden section', async () => {
    await withEditor(
      { console: { enabled: false } },
      async ({ consoleArea }) => {
        assert.ok(button(consoleArea, 'Add link').disabled)
      }
    )
  })
})
