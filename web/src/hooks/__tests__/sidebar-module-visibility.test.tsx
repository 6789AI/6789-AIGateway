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
import { describe, test } from 'node:test'

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createInstance } from 'i18next'
import { renderToStaticMarkup } from 'react-dom/server'
import { I18nextProvider, initReactI18next } from 'react-i18next'

import { useSidebarConfig } from '../use-sidebar-config.ts'
import { useSidebarData } from '../use-sidebar-data.ts'

const i18n = createInstance()
await i18n.use(initReactI18next).init({
  lng: 'en',
  resources: { en: { translation: {} } },
})

function ConsoleSidebarLinks() {
  const sidebar = useSidebarData()
  const visibleGroups = useSidebarConfig(sidebar.navGroups)
  const consoleGroup = visibleGroups.find((group) => group.id === 'general')
  return (
    <nav>
      {consoleGroup?.items.map((item) => (
        <a key={item.url} href={item.url}>
          {item.title}
        </a>
      ))}
    </nav>
  )
}

function renderConsoleSidebar(sidebarModules: string) {
  const queryClient = new QueryClient()
  queryClient.setQueryData(['status'], { SidebarModulesAdmin: sidebarModules })
  try {
    return renderToStaticMarkup(
      <QueryClientProvider client={queryClient}>
        <I18nextProvider i18n={i18n}>
          <ConsoleSidebarLinks />
        </I18nextProvider>
      </QueryClientProvider>
    )
  } finally {
    queryClient.clear()
  }
}

describe('sidebar module visibility', () => {
  test('shows troubleshooting in an existing console sidebar with no saved troubleshooting preference', () => {
    const sidebar = renderConsoleSidebar(
      '{"console":{"enabled":true,"log":false}}'
    )

    assert.match(sidebar, /href="\/troubleshooting">Troubleshooting<\/a>/)
    assert.doesNotMatch(sidebar, /href="\/usage-logs\/common"/)
  })

  test('hides troubleshooting when its console sidebar switch is disabled', () => {
    const sidebar = renderConsoleSidebar(
      '{"console":{"enabled":true,"troubleshooting":false}}'
    )

    assert.doesNotMatch(sidebar, /href="\/troubleshooting"/)
    assert.match(sidebar, /href="\/usage-logs\/common">Usage Logs<\/a>/)
  })
})
