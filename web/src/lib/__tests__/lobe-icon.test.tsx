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

import { installTestDom } from './test-dom'

installTestDom()
const { renderToStaticMarkup } = await import('react-dom/server')
const { getLobeIcon } = await import('../lobe-icon')

test('Tripo3D aliases render the bundled Tripo logo at the requested size', () => {
  const tripo = renderToStaticMarkup(getLobeIcon('Tripo.Color', 18))
  assert.match(tripo, /<title>Tripo<\/title>/)
  assert.match(tripo, /width="18"/)
  for (const key of [
    'Tripo3D',
    'tripo3d',
    'Tripo 3D',
    'Tripo-3D',
    'tripo-v2.5',
    'tripo3d/image-to-3d',
    "Tripo3D.Avatar.type={'platform'}",
  ]) {
    assert.equal(renderToStaticMarkup(getLobeIcon(key, 18)), tripo, key)
  }
})

test('Tripo3D detection preserves native Tripo variants and unrelated model names', () => {
  const customSize = renderToStaticMarkup(
    getLobeIcon('Tripo.Color.size={24}', 16)
  )
  assert.match(customSize, /width="24"/)
  for (const name of ['tripod', 'tripoli', 'other/text-to-3d']) {
    assert.doesNotMatch(
      renderToStaticMarkup(getLobeIcon(name)),
      /<title>Tripo<\/title>/
    )
  }
})

test('renders the built-in Sand.ai mark for vendor names and MAGI-2 aliases', () => {
  for (const name of [
    'SandAI',
    'Sand.ai',
    'sand ai',
    'Sand-AI',
    '三呆',
    '三呆科技',
    'Magi2',
    'magi_2',
    'sand-ai/MAGI-2-Preview',
    'Sand.ai.Color',
    "SandAI.Avatar.type={'platform'}",
  ]) {
    const icon = renderToStaticMarkup(getLobeIcon(name, 18))
    assert.match(icon, /<svg[^>]*aria-label="Sand\.ai"/, name)
    assert.match(icon, /width="18"/)
    assert.match(icon, /height="18"/)
    assert.match(icon, /<path /)
  }
})

test('keeps unrelated icons and the unknown-name fallback distinct from MAGI-2', () => {
  for (const name of [
    'Magic',
    'Magistral',
    'imagi2',
    'magi20',
    'magi-20',
    'sand.ai.magi-20',
    'Sand',
  ]) {
    assert.doesNotMatch(
      renderToStaticMarkup(getLobeIcon(name)),
      /Sand\.ai/,
      name
    )
  }
  assert.match(renderToStaticMarkup(getLobeIcon('magi20')), />M<\/div>/)
})
