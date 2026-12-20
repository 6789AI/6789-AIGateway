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
import { expect, test } from 'vitest'

import { chatFrameSandbox } from '../chat-links'

const origin = 'https://gateway.example'

test.each([
  'https://gateway.example/chat',
  'https://GATEWAY.example:443/app',
  '/chat',
  'https://',
  'about:blank',
])('embedded chat at %s cannot script the gateway origin', (url) => {
  const permissions = chatFrameSandbox(url, origin).split(' ')
  expect(permissions).toContain('allow-scripts')
  expect(permissions).not.toContain('allow-same-origin')
  expect(permissions).not.toContain('allow-top-navigation')
})

test('external presets can use their own origin and submit login forms', () => {
  const permissions = chatFrameSandbox(
    'https://chat.example/app',
    origin
  ).split(' ')
  expect(permissions).toEqual(
    expect.arrayContaining([
      'allow-scripts',
      'allow-same-origin',
      'allow-forms',
    ])
  )
  expect(permissions).not.toContain('allow-top-navigation')
})
