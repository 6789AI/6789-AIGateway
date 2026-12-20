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

import { ROLE } from '@/lib/roles'

import { buildTopNavLinks } from '../top-nav.config.ts'

const modules = {
  home: true,
  console: true,
  pricing: { enabled: true, requireAuth: false },
  rankings: { enabled: true, requireAuth: false },
  docs: true,
  about: true,
}

const translate = (key: string) => key

describe('top navigation configuration', () => {
  test('hides local privileged routes while respecting external links', () => {
    const options = {
      modules: {
        ...modules,
        links: [
          { key: 'custom-plugins', label: 'Plugins', href: '/task-plugins' },
          {
            key: 'custom-processing',
            label: 'Rules',
            href: `${location.origin}/request-processing?view=plugins`,
          },
          { key: 'custom-users', label: 'Users', href: '/console/user' },
          {
            key: 'custom-support',
            label: 'External',
            href: 'https://example.com/users',
          },
        ],
      },
      isAuthed: true,
      translate,
    }
    for (const [role, titles] of [
      [ROLE.USER, ['External']],
      [ROLE.ADMIN, ['Users', 'External']],
      [ROLE.SUPER_ADMIN, ['Plugins', 'Rules', 'Users', 'External']],
    ] as const) {
      const links = buildTopNavLinks({ ...options, role })
      assert.deepEqual(
        links
          .filter((link) => link.id?.startsWith('custom-'))
          .map((link) => link.title),
        titles
      )
    }
  })

  test('shows only the six standard destinations by default', () => {
    const links = buildTopNavLinks({ modules, isAuthed: false, translate })
    assert.deepEqual(
      links.map((link) => link.href),
      ['/', '/dashboard', '/pricing', '/rankings', '/docs', '/about']
    )
  })

  test('uses saved order, labels, links and custom visibility', () => {
    const links = buildTopNavLinks({
      modules: {
        ...modules,
        links: [
          {
            key: 'custom-news',
            label: 'News',
            href: 'https://example.com/news',
          },
          { key: 'pricing', label: 'Models', href: '/pricing' },
          { key: 'home', label: '', href: '/welcome' },
          {
            key: 'custom-hidden',
            label: 'Hidden',
            href: '/hidden',
            enabled: false,
          },
        ],
      },
      isAuthed: false,
      translate: (key) => `translated:${key}`,
    })

    assert.deepEqual(
      links.slice(0, 3).map(({ title, href, external }) => ({
        title,
        href,
        external,
      })),
      [
        { title: 'News', href: 'https://example.com/news', external: true },
        { title: 'Models', href: '/pricing', external: false },
        { title: 'translated:Home', href: '/welcome', external: false },
      ]
    )
    assert.equal(
      links.some((link) => link.title === 'Hidden'),
      false
    )
    assert.equal(links.length, 7)
  })

  test('keeps route access behavior for the original pricing route', () => {
    const links = buildTopNavLinks({
      modules: {
        ...modules,
        pricing: { enabled: true, requireAuth: true },
        links: [
          { key: 'pricing', label: '', href: '/pricing' },
          { key: 'rankings', label: '', href: '/welcome' },
        ],
      },
      isAuthed: false,
      translate,
    })

    assert.equal(
      links.find((link) => link.id === 'pricing')?.requiresAuth,
      true
    )
    assert.equal(
      links.find((link) => link.id === 'rankings')?.requiresAuth,
      false
    )
  })

  test('uses the saved text color on a configured navigation link', () => {
    const links = buildTopNavLinks({
      modules: {
        ...modules,
        links: [{ key: 'pricing', label: '', href: '', color: '#0A6FFF' }],
      },
      isAuthed: false,
      translate,
    })

    assert.equal(links.find((link) => link.id === 'pricing')?.color, '#0A6FFF')
  })
})
