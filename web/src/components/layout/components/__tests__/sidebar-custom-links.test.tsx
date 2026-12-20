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

import { describe, test } from 'vitest'

import type { AuthUser } from '@/stores/auth-store'

const { act } = await import('react')
const { createRoot } = await import('react-dom/client')
const { RouterProvider, createMemoryHistory, createRootRoute, createRouter } =
  await import('@tanstack/react-router')
const { QueryClient, QueryClientProvider } =
  await import('@tanstack/react-query')
const { createInstance } = await import('i18next')
const { I18nextProvider, initReactI18next } = await import('react-i18next')
const { useAuthStore } = await import('@/stores/auth-store')
const { ROLE } = await import('@/lib/roles')
const { useSidebarView } = await import('@/hooks/use-sidebar-view')
// jsdom has no Web Animations implementation. Base UI checks active scroll
// animations before calculating the viewport position.
if (!HTMLElement.prototype.getAnimations) {
  Object.defineProperty(HTMLElement.prototype, 'getAnimations', {
    configurable: true,
    writable: true,
    value: () => [],
  })
}

const { CommandMenu } = await import('@/components/command-menu')
const { SearchProvider } = await import('@/context/search-provider')
const { SidebarProvider } = await import('@/components/ui/sidebar')
const { NavGroup } = await import('../nav-group')

const i18n = createInstance()
await i18n.use(initReactI18next).init({
  lng: 'en',
  resources: { en: { translation: {} } },
})

function RootSidebar() {
  const { navGroups } = useSidebarView()
  return (
    <SidebarProvider>
      {navGroups.map((group) => (
        <NavGroup key={group.id} {...group} />
      ))}
    </SidebarProvider>
  )
}

async function withSidebar(
  settings: Record<string, unknown>,
  user: Partial<AuthUser>,
  check: (container: HTMLElement) => void | Promise<void>,
  component = RootSidebar
) {
  const previousUser = useAuthStore.getState().auth.user
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'tester',
    role: ROLE.USER,
    ...user,
  })
  const queryClient = new QueryClient()
  queryClient.setQueryData(['status'], {
    SidebarModulesAdmin: JSON.stringify(settings),
    chats: [{ Example: 'https://example.com/chat' }],
  })
  const router = createRouter({
    routeTree: createRootRoute({ component }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  try {
    await act(async () => {
      root.render(
        <QueryClientProvider client={queryClient}>
          <I18nextProvider i18n={i18n}>
            <RouterProvider router={router} />
          </I18nextProvider>
        </QueryClientProvider>
      )
      await router.load()
    })
    await check(container)
  } finally {
    await act(async () => root.unmount())
    container.remove()
    queryClient.clear()
    useAuthStore.getState().auth.setUser(previousUser)
  }
}

const help = {
  key: 'custom-help',
  label: 'Support',
  href: '/help?faq=a%2Fb#api',
}
const docs = {
  key: 'custom-docs',
  label: 'Guide',
  href: 'https://example.com/docs',
}

describe('built-in sidebar labels', () => {
  test('renames groups and items without changing destinations, presets or custom links', async () => {
    await withSidebar(
      {
        moduleLabels: {
          chat: { title: 'Assistants', chat: 'Start a chat' },
          console: {
            title: 'Monitoring',
            overview: 'Summary',
            detail: 'Reports',
            token: 'Credentials',
          },
          personal: { topup: 'Funds' },
          admin: { systemInfo: 'Health' },
        },
        customLinks: { console: [{ ...help, href: '/keys' }] },
      },
      { role: ROLE.SUPER_ADMIN },
      (sidebar) => {
        assert.match(sidebar.textContent ?? '', /Assistants/)
        const heading = sidebar.querySelector('[title="Monitoring"]')
        assert.equal(heading?.textContent, 'Monitoring')
        assert.ok(heading?.classList.contains('truncate'))
        assert.ok(!heading?.classList.contains('uppercase'))
        assert.ok(
          [...sidebar.querySelectorAll('button')].some(
            (button) => button.textContent === 'Start a chat'
          )
        )
        assert.equal(
          sidebar.querySelector('a[href="/dashboard/overview"]')?.textContent,
          'Summary'
        )
        assert.equal(
          sidebar.querySelector('a[href="/dashboard/models"]')?.textContent,
          'Reports'
        )
        assert.deepEqual(
          [...sidebar.querySelectorAll('a[href="/keys"]')].map(
            (item) => item.textContent
          ),
          ['Credentials', 'Support']
        )
        assert.equal(
          sidebar.querySelector('a[href="/wallet"]')?.textContent,
          'Funds'
        )
        assert.equal(
          sidebar.querySelector('a[href="/system-info"]')?.textContent,
          'Health'
        )
        assert.equal(
          sidebar.querySelector('a[href="/profile"]')?.textContent,
          'Profile'
        )
      }
    )
  })

  test('keeps visibility and role checks when overriding a module name', async () => {
    await withSidebar(
      {
        console: { detail: false },
        moduleLabels: {
          console: {
            overview: 'Summary',
            detail: 'Reports',
            log: 'Calls',
            troubleshooting: '  ',
          },
          admin: { systemInfo: 'Health' },
        },
      },
      { role: ROLE.ADMIN, sidebar_modules: '{"console":{"log":false}}' },
      (sidebar) => {
        assert.doesNotMatch(
          sidebar.textContent ?? '',
          /Summary|Reports|Calls|Health/
        )
        assert.equal(
          sidebar.querySelector('a[href="/troubleshooting"]')?.textContent,
          'Troubleshooting'
        )
      }
    )
  })

  test('shows renamed visible built-ins in search without exposing hidden items or arbitrary links', async () => {
    await withSidebar(
      {
        console: { token: false },
        moduleLabels: {
          console: { log: 'History', token: 'Disabled keys' },
          admin: { user: 'Members' },
        },
        customLinks: { console: [docs] },
      },
      {},
      async () => {
        await act(async () => {
          document.dispatchEvent(
            new window.KeyboardEvent('keydown', {
              ctrlKey: true,
              key: 'k',
            }) as unknown as KeyboardEvent
          )
        })
        const options = [...document.querySelectorAll('[role="option"]')].map(
          (item) => item.textContent
        )
        assert.ok(options.includes('History'))
        assert.ok(
          !options.some(
            (name) =>
              name === 'Disabled keys' ||
              name === 'Members' ||
              name === docs.label
          )
        )
      },
      () => (
        <SearchProvider>
          <RootSidebar />
          <CommandMenu />
        </SearchProvider>
      )
    )
  })

  test('uses the task label on the shared logs link, falling back to an enabled drawing label', async () => {
    const settings = {
      moduleLabels: { console: { task: 'Jobs', midjourney: 'Images' } },
    }
    await withSidebar(settings, {}, (sidebar) => {
      assert.equal(
        sidebar.querySelector('a[href="/usage-logs/task"]')?.textContent,
        'Jobs'
      )
    })
    await withSidebar(
      settings,
      { sidebar_modules: '{"console":{"task":false}}' },
      (sidebar) => {
        assert.equal(
          sidebar.querySelector('a[href="/usage-logs/task"]')?.textContent,
          'Images'
        )
      }
    )
  })
})

describe('custom sidebar links', () => {
  test('renders links in saved order and preserves the entire destination and tab behavior', async () => {
    await withSidebar(
      { customLinks: { console: [docs, help] } },
      {},
      (sidebar) => {
        const links = [...sidebar.querySelectorAll('a')].filter(
          (link) =>
            link.textContent === docs.label || link.textContent === help.label
        )
        assert.deepEqual(
          links.map((link) => link.textContent),
          ['Guide', 'Support']
        )
        const [external, internal] = links
        assert.equal(external.getAttribute('href'), docs.href)
        assert.equal(external.target, '_blank')
        assert.ok(external.relList.contains('noopener'))
        assert.ok(external.relList.contains('noreferrer'))
        assert.equal(internal.getAttribute('href'), help.href)
        assert.equal(internal.target, '')
        assert.ok(internal.querySelector('svg'))
      }
    )
  })

  test('hides disabled links and sections, blocked modules and restricted targets', async () => {
    await withSidebar(
      {
        chat: { enabled: false },
        console: { enabled: true, token: false },
        customLinks: {
          chat: [docs],
          console: [
            { ...help, enabled: false },
            { key: 'custom-api', label: 'Tokens', href: '/keys?sort=asc#top' },
            { key: 'custom-ops', label: 'Team', href: '/users' },
            { key: 'custom-chat', label: 'Preset', href: '/chat/81' },
          ],
          admin: [{ ...help, label: 'FAQ' }],
          personal: [{ ...docs, label: 'Unsafe', href: 'javascript:alert(1)' }],
        },
      },
      {},
      (sidebar) => {
        assert.doesNotMatch(
          sidebar.textContent ?? '',
          /Guide|Support|Tokens|Team|Preset|FAQ|Unsafe/
        )
        assert.match(sidebar.textContent ?? '', /Troubleshooting/)
      }
    )
  })

  test('hides plugin configuration links from non-root administrators', async () => {
    const settings = {
      customLinks: {
        console: [
          {
            key: 'custom-plugins',
            label: 'Plugin management',
            href: '/task-plugins/',
          },
          {
            key: 'custom-processing',
            label: 'Processing settings',
            href: `${location.origin}/request-processing?mode=rules`,
          },
        ],
      },
    }
    await withSidebar(settings, { role: ROLE.ADMIN }, (sidebar) => {
      assert.doesNotMatch(
        sidebar.textContent ?? '',
        /Plugin management|Processing settings/
      )
    })
    await withSidebar(settings, { role: ROLE.SUPER_ADMIN }, (sidebar) => {
      assert.match(sidebar.textContent ?? '', /Plugin management/)
      assert.match(sidebar.textContent ?? '', /Processing settings/)
    })
  })
  test('respects permissions for nested and legacy paths even in a different section', async () => {
    await withSidebar(
      {
        customLinks: {
          console: [
            { ...help, href: '/system-settings/site/system-info' },
            { ...docs, href: '/console/setting?tab=operation' },
            { key: 'custom-users', label: 'Team', href: '/users/' },
          ],
        },
      },
      { role: ROLE.ADMIN },
      (sidebar) => {
        assert.doesNotMatch(sidebar.textContent ?? '', /Guide|Support/)
        assert.equal(
          sidebar.querySelector('a[href="/users/"]')?.textContent,
          'Team'
        )
      }
    )
  })

  test('treats absolute URLs on this site as local for visibility checks only', async () => {
    await withSidebar(
      {
        personal: { topup: false },
        customLinks: {
          console: [
            { ...help, href: `${window.location.origin}/console/user` },
            { ...docs, href: `${window.location.origin}/wallet?tab=balance` },
            {
              key: 'custom-faq',
              label: 'FAQ',
              href: `${window.location.origin}/help`,
            },
            {
              key: 'custom-team',
              label: 'Team',
              href: 'https://example.com/users',
            },
          ],
        },
      },
      {},
      (sidebar) => {
        assert.doesNotMatch(sidebar.textContent ?? '', /Guide|Support/)
        assert.equal(
          sidebar.querySelector<HTMLAnchorElement>(
            `a[href="${window.location.origin}/help"]`
          )?.target,
          '_blank'
        )
        assert.equal(
          sidebar.querySelector('a[href="https://example.com/users"]')
            ?.textContent,
          'Team'
        )
      }
    )
  })

  test('applies personal link and section preferences unless sidebar settings are restricted', async () => {
    const settings = {
      customLinks: { chat: [docs], personal: [help], admin: [docs] },
    }
    const preferences = {
      sidebar_modules:
        '{"chat":{"enabled":false},"personal":{"custom-help":false}}',
    }
    await withSidebar(settings, preferences, (sidebar) => {
      assert.doesNotMatch(sidebar.textContent ?? '', /Guide|Support/)
    })
    await withSidebar(
      settings,
      {
        ...preferences,
        role: ROLE.SUPER_ADMIN,
        permissions: { sidebar_settings: false },
      },
      (sidebar) => {
        assert.equal(
          sidebar.querySelectorAll(`a[href="${docs.href}"]`).length,
          2
        )
        assert.equal(
          sidebar.querySelector(`a[href="${help.href}"]`)?.textContent,
          help.label
        )
      }
    )
  })
})
