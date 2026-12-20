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

import {
  parseHeaderNavModules,
  parseSidebarModulesAdmin,
  serializeHeaderNavModules,
  serializeSidebarModulesAdmin,
} from '../config.ts'

describe('navigation module configuration', () => {
  test.each([true, false])(
    'drops the retired header switch (%s) and row but keeps the matching custom link',
    (enabled) => {
      const custom = {
        key: 'custom-canvas',
        label: 'Canvas',
        href: 'https://example.com/canvas',
        enabled: true,
        color: '#112233',
      }
      const config = parseHeaderNavModules(
        JSON.stringify({
          comfyCanvas: enabled,
          links: [
            { ...custom, key: 'comfyCanvas' },
            custom,
            { key: 'console' },
          ],
        })
      )

      const saved = JSON.parse(serializeHeaderNavModules(config))
      assert.equal(Object.hasOwn(saved, 'comfyCanvas'), false)
      assert.deepEqual(saved.links[0], custom)
      assert.deepEqual(
        config.links.map((item) => item.key),
        [
          'custom-canvas',
          'console',
          'home',
          'pricing',
          'rankings',
          'docs',
          'about',
        ]
      )
    }
  )

  test('editing an unrelated switch keeps opaque options and the disabled links in place', () => {
    const link = {
      key: 'custom-help',
      label: 'Help',
      href: '/help',
      enabled: false,
      priority: 0,
    }
    const policy = { enabled: true, requireAuth: true, segment: 'group-a' }
    const extra = { order: ['b', 'a'], retry: 0, debug: false }
    const header = parseHeaderNavModules(
      JSON.stringify({ extra, pricing: policy, links: [link] })
    )
    header.home = false
    const savedHeader = JSON.parse(serializeHeaderNavModules(header))
    assert.deepEqual(savedHeader.pricing, policy)
    assert.deepEqual(savedHeader.extra, extra)
    assert.deepEqual(savedHeader.links[0], link)
    const sidebar = parseSidebarModulesAdmin(
      JSON.stringify({
        extra,
        console: { log: false, metadata: extra },
        customLinks: { personal: [link] },
      })
    )
    sidebar.sections.console.token = false
    const savedSidebar = JSON.parse(serializeSidebarModulesAdmin(sidebar))
    assert.deepEqual(savedSidebar.extra, extra)
    assert.deepEqual(savedSidebar.console.metadata, extra)
    assert.equal(savedSidebar.console.log, false)
    assert.equal(savedSidebar.console.token, false)
    assert.deepEqual(savedSidebar.customLinks.personal, [link])
  })

  test('loads ordered custom links while preserving legacy built-in entries', () => {
    const config = parseHeaderNavModules(
      JSON.stringify({
        home: false,
        links: [
          {
            key: 'custom-help',
            label: 'Help',
            href: 'https://example.com/help',
          },
          { key: 'docs', label: 'Guide', href: '/guide' },
        ],
      })
    )

    assert.equal(config.home, false)
    assert.deepEqual(
      config.links.slice(0, 2).map((link) => link.key),
      ['custom-help', 'docs']
    )
    assert.equal(config.links.find((link) => link.key === 'home')?.href, '')
  })

  test('preserves valid header text colors and rejects malformed colors', () => {
    const config = parseHeaderNavModules(
      JSON.stringify({
        links: [
          { key: 'pricing', label: '', href: '', color: '#1275EE' },
          { key: 'docs', label: '', href: '', color: 'red;position:fixed' },
        ],
      })
    )

    assert.equal(
      config.links.find((link) => link.key === 'pricing')?.color,
      '#1275EE'
    )
    assert.equal(
      config.links.find((link) => link.key === 'docs')?.color,
      undefined
    )
  })

  test('drops unsafe and duplicate custom URLs from saved settings', () => {
    const config = parseHeaderNavModules(
      JSON.stringify({
        links: [
          { key: 'custom-bad', label: 'Bad', href: 'javascript:alert(1)' },
          { key: 'custom-good', label: 'Good', href: '/good' },
          { key: 'custom-good', label: 'Duplicate', href: '/duplicate' },
          {
            key: 'docs',
            label: 'Docs',
            href: 'https://user:pass@example.com/',
          },
        ],
      })
    )

    assert.equal(
      config.links.some((link) => link.key === 'custom-bad'),
      false
    )
    assert.equal(
      config.links.filter((link) => link.key === 'custom-good').length,
      1
    )
    assert.equal(config.links.find((link) => link.key === 'docs')?.href, '')
  })

  test('shows troubleshooting by default for legacy console sidebar configuration', () => {
    const config = parseSidebarModulesAdmin(
      '{"console":{"enabled":true,"log":false}}'
    )

    assert.equal(config.sections.console.troubleshooting, true)
    assert.equal(config.sections.console.log, false)
  })

  test('preserves a disabled troubleshooting setting', () => {
    const config = parseSidebarModulesAdmin(
      '{"console":{"enabled":true,"troubleshooting":false}}'
    )

    assert.equal(config.sections.console.troubleshooting, false)
  })

  test('shows redemption top-up by default for legacy sidebar configuration', () => {
    const config = parseSidebarModulesAdmin(
      '{"personal":{"enabled":true,"topup":true,"personal":true}}'
    )

    assert.equal(config.sections.personal.redemptionTopup, true)
  })

  test('preserves a disabled redemption top-up setting', () => {
    const config = parseSidebarModulesAdmin(
      '{"personal":{"enabled":true,"redemptionTopup":false}}'
    )

    assert.equal(config.sections.personal.redemptionTopup, false)
  })
})

describe('sidebar link configuration', () => {
  test('isolates malformed or blank overrides from valid names and legacy switches', () => {
    const config = parseSidebarModulesAdmin(
      JSON.stringify({
        personal: { topup: false },
        moduleLabels: {
          personal: {
            title: '  My area ',
            topup: '  ',
            enabled: 'bad',
            personal: 123,
          },
          console: {
            token: 'x'.repeat(41),
            detail: '  Panel  ',
            other: 'wrong',
          },
          admin: null,
          chat: [],
          extra: { title: 'Invalid' },
        },
      })
    )
    assert.equal(config.sections.moduleLabels, undefined)
    assert.equal(config.sections.personal.topup, false)
    assert.deepEqual(config.moduleLabels, {
      personal: { title: 'My area' },
      console: { detail: 'Panel' },
    })
    config.moduleLabels = { personal: { title: ' ' }, console: { detail: '' } }
    assert.equal(
      JSON.parse(serializeSidebarModulesAdmin(config)).moduleLabels,
      undefined
    )
  })

  test('preserves legacy switches and ordered custom links through a save', () => {
    const links = [
      {
        key: 'custom-stock',
        label: 'Stock',
        href: '/stock?page=2#sku',
        enabled: true,
      },
      {
        key: 'custom-docs',
        label: 'Docs',
        href: 'https://example.org/docs',
        enabled: false,
      },
    ]
    const parsed = parseSidebarModulesAdmin(
      JSON.stringify({
        console: { enabled: true, log: false },
        plugin: { enabled: false, feature: true },
        customLinks: { console: links },
      })
    )
    const saved = JSON.parse(serializeSidebarModulesAdmin(parsed))
    assert.equal(saved.console.log, false)
    assert.equal(saved.console.troubleshooting, true)
    assert.deepEqual(saved.plugin, { enabled: false, feature: true })
    assert.deepEqual(saved.customLinks, { console: links })
    assert.deepEqual(parseSidebarModulesAdmin(JSON.stringify(saved)), parsed)
  })

  test('filters malformed, duplicate and unsafe links without losing valid siblings', () => {
    const valid = { key: 'custom-help', label: 'Help', href: '/help' }
    const { customLinks } = parseSidebarModulesAdmin(
      JSON.stringify({
        customLinks: {
          personal: [
            null,
            { ...valid, label: '  ' },
            { ...valid, label: 'a'.repeat(41) },
            { ...valid, key: 'topup' },
            { ...valid, href: 'javascript:alert(1)' },
            { ...valid, href: '//example.com' },
            { ...valid, href: 'https://user:secret@example.com' },
            { ...valid, href: 'https://@example.com' },
            { ...valid, href: 'https:///example.com' },
            { ...valid, href: '/hel\u0000p' },
            { ...valid, href: '/\\example.com' },
            { ...valid, href: '/a b' },
            { ...valid, enabled: 'false' },
            valid,
            { ...valid, label: 'Duplicate' },
          ],
          unknown: [valid],
          console: {},
        },
      })
    )
    assert.deepEqual(customLinks, { personal: [{ ...valid, enabled: true }] })
  })

  test('omits empty groups when deleting the last link', () => {
    const config = parseSidebarModulesAdmin('')
    config.customLinks.admin = []
    assert.equal(
      'customLinks' in JSON.parse(serializeSidebarModulesAdmin(config)),
      false
    )
  })
})
