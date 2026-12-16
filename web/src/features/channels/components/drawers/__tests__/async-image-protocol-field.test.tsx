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

import { installTestDom } from '@/lib/__tests__/test-dom'

import type { ChannelFormValues } from '../../../lib/channel-form'

installTestDom()

const { act } = await import('react')
const { createRoot } = await import('react-dom/client')
const { useForm } = await import('react-hook-form')
const { zodResolver } = await import('@hookform/resolvers/zod')
const { createInstance } = await import('i18next')
const { I18nextProvider } = await import('react-i18next')
const { Form } = await import('@/components/ui/form')
const { CHANNEL_FORM_DEFAULT_VALUES, channelFormSchema } =
  await import('../../../lib/channel-form')
const { AsyncImageProtocolField } =
  await import('../async-image-protocol-field')

function ChannelForm(props: { onSubmit: (data: ChannelFormValues) => void }) {
  const form = useForm<ChannelFormValues>({
    defaultValues: {
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'image',
      models: 'midjourney-v8.2',
      group: ['default'],
      async_image_enabled: true,
      async_image_provider: undefined,
    },
    resolver: zodResolver(channelFormSchema),
  })
  return (
    <Form {...form}>
      <form onSubmit={form.handleSubmit(props.onSubmit)}>
        <AsyncImageProtocolField />
        <button type='submit'>Save</button>
      </form>
    </Form>
  )
}

test('requires a protocol and shows both service addresses when FluxPort is selected', async () => {
  const globals = globalThis as typeof globalThis & {
    IS_REACT_ACT_ENVIRONMENT?: boolean
  }
  const previous = globals.IS_REACT_ACT_ENVIRONMENT
  globals.IS_REACT_ACT_ENVIRONMENT = true
  const i18n = createInstance()
  await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  const submissions: ChannelFormValues[] = []
  try {
    await act(async () =>
      root.render(
        <I18nextProvider i18n={i18n}>
          <ChannelForm onSubmit={(data) => submissions.push(data)} />
        </I18nextProvider>
      )
    )
    const trigger =
      container.querySelector<HTMLButtonElement>('[role="combobox"]')
    const save = container.querySelector<HTMLButtonElement>(
      'button[type="submit"]'
    )
    assert.ok(trigger && save)
    assert.equal(
      trigger.labels?.[0]?.textContent,
      'Asynchronous image protocol'
    )
    assert.equal(trigger.textContent, 'Select')
    await act(async () => save.click())
    assert.equal(submissions.length, 0)
    assert.equal(trigger.getAttribute('aria-invalid'), 'true')

    await act(async () => {
      trigger.focus()
      trigger.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true })
      )
    })
    assert.equal(trigger.getAttribute('aria-expanded'), 'true')
    const options = [
      ...document.querySelectorAll<HTMLElement>('[role="option"]'),
    ]
    assert.deepEqual(
      options.map((option) => option.textContent),
      ['Ali native', 'New API compatible', 'FluxPort']
    )
    await act(async () => options[2].click())
    assert.equal(trigger.textContent, 'FluxPort')
    assert.equal(trigger.getAttribute('aria-invalid'), 'false')
    assert.match(container.textContent ?? '', /midjourney-v8\.2/)
    assert.ok(container.textContent?.includes('https://api.ai-media.vip'))
    assert.ok(container.textContent?.includes('https://api.uselg.top'))
    assert.ok(container.textContent?.includes('/v1/tripo3d/'))
    await act(async () => save.click())
    assert.equal(submissions[0]?.async_image_provider, 'fluxport')
  } finally {
    await act(async () => root.unmount())
    container.remove()
    globals.IS_REACT_ACT_ENVIRONMENT = previous
  }
})
