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
import { test } from 'node:test'

import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'

import { installTestDom } from '@/lib/__tests__/test-dom'

installTestDom()
const { renderToStaticMarkup } = await import('react-dom/server')
const { ModelBadge } = await import('../model-badge')

const i18n = createInstance()
await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })

function renderBadge(name: string) {
  return renderToStaticMarkup(
    <I18nextProvider i18n={i18n}>
      <ModelBadge modelName={name} />
    </I18nextProvider>
  )
}

test('usage logs identify MAGI-2 variants without changing the displayed model name', () => {
  const name = 'sand-ai/MAGI-2-Preview'
  const badge = renderBadge(name)
  assert.match(badge, /<svg[^>]*aria-label="Sand\.ai"/)
  assert.ok(badge.includes(name))
  assert.doesNotMatch(renderBadge('magi20'), /Sand\.ai/)
})

test('usage logs show Tripo3D for branded models only', () => {
  const badge = renderBadge('tripo3d/image-to-3d')
  assert.match(badge, /title="Tripo3D"/)
  assert.match(badge, /<title>Tripo<\/title>/)
  assert.doesNotMatch(renderBadge('tripod-v2'), /Tripo3D/)
})
