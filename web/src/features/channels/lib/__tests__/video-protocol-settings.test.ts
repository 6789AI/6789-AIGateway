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

import type { Channel } from '../../types'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  channelFormSchema,
  supportsVideoProtocolConfiguration,
  transformChannelToFormDefaults,
  transformFormDataToCreatePayload,
  transformFormDataToUpdatePayload,
  type ChannelFormValues,
} from '../channel-form'
import { hasAdvancedSettingsErrors } from '../channel-form-errors'

function validForm(values: Partial<ChannelFormValues>): ChannelFormValues {
  return {
    ...CHANNEL_FORM_DEFAULT_VALUES,
    name: 'video channel',
    key: 'secret',
    models: 'sora-2',
    group: ['default'],
    ...values,
  }
}

function channelFixture(settings: Record<string, unknown>): Channel {
  return {
    id: 89,
    type: 55,
    name: 'Video channel',
    status: 1,
    key: '',
    base_url: 'https://video.example.com',
    models: 'sora-2',
    group: 'default',
    priority: 0,
    weight: 0,
    auto_ban: 1,
    setting: '{}',
    settings: JSON.stringify(settings),
    other: '',
    channel_info: { is_multi_key: false, multi_key_mode: 'random' },
  } as Channel
}

describe('video protocol settings', () => {
  test('supports only OpenAI and Sora channel types', () => {
    assert.equal(supportsVideoProtocolConfiguration(1), true)
    assert.equal(supportsVideoProtocolConfiguration(55), true)
    assert.equal(supportsVideoProtocolConfiguration(14), false)
  })

  test('new channels and channels without a saved protocol use OpenAI', () => {
    assert.equal(CHANNEL_FORM_DEFAULT_VALUES.video_protocol, 'openai')
    const defaults = transformChannelToFormDefaults(channelFixture({}))
    assert.equal(defaults.video_protocol, 'openai')
  })

  test('requires a new selection before saving a retired video protocol', () => {
    const channel = channelFixture({ video_protocol: 'retired' })
    const defaults = transformChannelToFormDefaults(channel)
    assert.equal(defaults.video_protocol, undefined)
    const result = channelFormSchema.safeParse(defaults)
    assert.equal(result.success, false)
    assert.deepEqual(result.error.issues[0]?.path, ['video_protocol'])
    assert.ok(hasAdvancedSettingsErrors(result.error.flatten().fieldErrors))

    defaults.video_protocol = 'openai'
    const update = transformFormDataToUpdatePayload(
      channelFormSchema.parse(defaults),
      channel.id
    )
    assert.equal(JSON.parse(String(update.settings)).video_protocol, 'openai')
  })

  test('a FluxPort image channel keeps OpenAI video until explicitly changed', () => {
    const defaults = transformChannelToFormDefaults({
      ...channelFixture({
        async_image_enabled: true,
        async_image_provider: 'fluxport',
      }),
      type: 1,
      base_url: 'https://api.ai-media.vip',
    })
    assert.equal(defaults.video_protocol, 'openai')
  })

  for (const type of [1, 55]) {
    test(`channel type ${type} requires an explicit base URL only for FluxPort video`, () => {
      for (const base_url of [undefined, '', '   ']) {
        const result = channelFormSchema.safeParse(
          validForm({ type, base_url, video_protocol: 'fluxport' })
        )
        assert.equal(result.success, false)
        assert.deepEqual(result.error.flatten().fieldErrors, {
          base_url: ['Base URL is required for this channel type'],
        })
      }
      const result = channelFormSchema.safeParse(
        validForm({ type, video_protocol: 'openai', base_url: '' })
      )
      assert.equal(result.success, true)
    })

    test(`channel type ${type} saves and reloads FluxPort video independently of image settings`, () => {
      const form = channelFormSchema.parse(
        validForm({
          type,
          base_url: 'https://api.ai-media.vip',
          models: 'minimax-h3-满血',
          video_protocol: 'fluxport',
          async_image_enabled: type === 1,
          async_image_provider: 'new_api',
        })
      )
      const { channel } = transformFormDataToCreatePayload(form)
      const settings = JSON.parse(String(channel.settings))
      assert.equal(settings.video_protocol, 'fluxport')
      assert.equal(settings.async_image_enabled, type === 1 ? true : undefined)
      assert.equal(
        settings.async_image_provider,
        type === 1 ? 'new_api' : undefined
      )
      const defaults = transformChannelToFormDefaults({
        ...channelFixture(settings),
        type,
        base_url: form.base_url,
      })
      assert.equal(defaults.video_protocol, 'fluxport')
    })
  }

  test('keeps an explicit OpenAI protocol on a custom hostname', () => {
    const defaults = transformChannelToFormDefaults(
      channelFixture({ video_protocol: 'openai' })
    )
    assert.equal(defaults.video_protocol, 'openai')

    const payload = transformFormDataToCreatePayload(
      validForm({
        type: 55,
        base_url: 'https://video.example.com',
        video_protocol: 'openai',
      })
    )
    const settings = JSON.parse(String(payload.channel.settings))
    assert.equal(settings.video_protocol, 'openai')
  })

  test('removes the protocol from unsupported channel types', () => {
    const payload = transformFormDataToCreatePayload(
      validForm({ type: 14, video_protocol: 'fluxport' })
    )
    const settings = JSON.parse(String(payload.channel.settings))
    assert.equal('video_protocol' in settings, false)
  })
})
