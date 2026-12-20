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

import { test } from 'vitest'

import { searchTroubleshooting } from '../search'

const english = (key: string) => key

test('finds the exact status code in a pasted HTTP error', () => {
  const results = searchTroubleshooting(
    'HTTP ４２９: Too Many Requests',
    english
  )
  assert.deepEqual(
    results.map(({ id }) => id),
    ['429']
  )
})

test('prioritizes a marked HTTP status over a number in the error message', () => {
  for (const input of [
    'HTTP/1.1 403: Your allowance is 400 tokens',
    '{"status":403,"error":{"message":"Your allowance is 400 tokens"}}',
    '{"statusCode":"403","error":{"message":"Your allowance is 400 tokens"}}',
    'status_code=403, Your allowance is 400 tokens',
  ]) {
    assert.deepEqual(
      searchTroubleshooting(input, english).map(({ id }) => id),
      ['403']
    )
  }
})

test('recognizes multiple numeric status lookups in the order requested', () => {
  const results = searchTroubleshooting('524, 429, 524', english)
  assert.deepEqual(
    results.map(({ id }) => id),
    ['524', '429']
  )
})

test('finds a status labeled as an error code on a proxy error page', () => {
  for (const input of ['Error code 524', 'Error 524']) {
    const results = searchTroubleshooting(input, english)
    assert.deepEqual(
      results.map(({ id }) => id),
      ['524']
    )
  }
})

test('prefers the gateway error code in a pasted JSON response', () => {
  const results = searchTroubleshooting(
    '{"status":404,"error":{"code":"model_not_found","message":"No available channel"}}',
    english
  )
  assert.deepEqual(
    results.map(({ id }) => id),
    ['model_not_found']
  )
})

test('prefers a literal error code alias to generic status advice', () => {
  const results = searchTroubleshooting('HTTP 429: insufficient_quota', english)

  assert.deepEqual(
    results.map(({ id }) => id),
    ['insufficient_user_quota']
  )
  assert.deepEqual(
    searchTroubleshooting('HTTP 403: group not found', english).map(
      ({ id }) => id
    ),
    ['403']
  )
})

test('finds the error by a provider phrase inside a longer message', () => {
  const results = searchTroubleshooting(
    'Request rejected by API: invalid_api_key (revoked)',
    english
  )
  assert.deepEqual(
    results.map(({ id }) => id),
    ['401']
  )
})

test('finds an error using its translated title', () => {
  const results = searchTroubleshooting('网关超时', (key) =>
    key === 'Gateway Timeout' ? '网关超时' : key
  )
  assert.deepEqual(
    results.map(({ id }) => id),
    ['504']
  )
})

test('finds a translated title embedded in a pasted message', () => {
  const results = searchTroubleshooting(
    '请求失败：网关超时请稍后再试',
    (key) => (key === 'Gateway Timeout' ? '网关超时' : key)
  )

  assert.deepEqual(
    results.map(({ id }) => id),
    ['504']
  )
})

test('offers the reference list with an empty query and no results for unknown errors', () => {
  assert.ok(searchTroubleshooting(' ', english).length > 0)
  assert.deepEqual(searchTroubleshooting('unknown_code_xyzzy', english), [])
})
