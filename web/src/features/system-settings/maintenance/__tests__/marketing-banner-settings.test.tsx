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
import { after, describe, test, type TestContext } from 'node:test'

import { Window } from 'happy-dom'

import type { UpdateOptionRequest } from '../../types'
import type { NoticeFormValues } from '../notice-section'

const domWindow = new Window()
const domGlobals = [
  'window',
  'document',
  'navigator',
  'HTMLElement',
  'HTMLInputElement',
  'SVGElement',
  'Node',
  'Element',
  'Event',
  'KeyboardEvent',
  'CustomEvent',
  'MutationObserver',
  'requestAnimationFrame',
  'cancelAnimationFrame',
  'getComputedStyle',
] as const

const originalGlobals = new Map<string, PropertyDescriptor | undefined>()
for (const key of [...domGlobals, 'IS_REACT_ACT_ENVIRONMENT'] as const) {
  originalGlobals.set(key, Object.getOwnPropertyDescriptor(globalThis, key))
  Object.defineProperty(globalThis, key, {
    configurable: true,
    value: key === 'IS_REACT_ACT_ENVIRONMENT' ? true : domWindow[key],
  })
}

const { act } = await import('react')
const { createRoot } = await import('react-dom/client')
const { QueryClient, QueryClientProvider } =
  await import('@tanstack/react-query')
const { createInstance } = await import('i18next')
const { I18nextProvider, initReactI18next } = await import('react-i18next')
const { api } = await import('@/lib/api')
const { SettingsPageProvider } =
  await import('../../components/settings-page-context')
const { NoticeSection } = await import('../notice-section')

const i18n = createInstance()
await i18n.use(initReactI18next).init({
  lng: 'en',
  resources: { en: { translation: {} } },
})

function changeInputValue(input: HTMLInputElement, value: string) {
  const valueSetter = Object.getOwnPropertyDescriptor(
    domWindow.HTMLInputElement.prototype,
    'value'
  )?.set
  assert.ok(valueSetter)
  valueSetter.call(input, value)
  input.dispatchEvent(
    new domWindow.Event('input', { bubbles: true }) as unknown as Event
  )
}

describe('global and free-model banner settings', () => {
  after(() => {
    domWindow.close()
    for (const [key, descriptor] of originalGlobals) {
      if (descriptor) Object.defineProperty(globalThis, key, descriptor)
      else Reflect.deleteProperty(globalThis, key)
    }
  })

  async function renderEditor(
    context: TestContext,
    overrides: Partial<NoticeFormValues> = {}
  ) {
    const container = document.createElement('div')
    const actionsContainer = document.createElement('div')
    document.body.append(container, actionsContainer)
    const root = createRoot(container)
    const queryClient = new QueryClient({
      defaultOptions: { mutations: { retry: false } },
    })
    const requests: UpdateOptionRequest[] = []
    const originalPut = api.put
    api.put = (async (_url: string, body: UpdateOptionRequest) => {
      requests.push(body)
      return { data: { success: true } }
    }) as typeof api.put

    context.after(async () => {
      api.put = originalPut
      await act(async () => root.unmount())
      container.remove()
      actionsContainer.remove()
      queryClient.clear()
    })

    await act(async () => {
      root.render(
        <QueryClientProvider client={queryClient}>
          <I18nextProvider i18n={i18n}>
            <SettingsPageProvider actionsContainer={actionsContainer}>
              <NoticeSection
                defaultValues={{
                  Notice: '',
                  GlobalBannerEnabled: false,
                  GlobalBannerContent: '',
                  GlobalBannerBackgroundColor: '#0EA5E9',
                  GlobalBannerTextColor: '#082F49',
                  GlobalBannerIcon: 'gift',
                  GlobalBannerEffectEnabled: false,
                  GlobalBannerEffectPreset: 'glyph-ember',
                  GlobalBannerEffectEmojiTheme: 'funny',
                  GlobalBannerEffectEmojiDensity: 5,
                  GlobalBannerEffectColor: '',
                  GlobalBannerEffectHighlightColor: '',
                  GlobalBannerCountdownEnabled: false,
                  GlobalBannerCountdownEndAt: 0,
                  GlobalBannerLinkURL: '',
                  GlobalBannerButtonText: '',
                  GlobalBannerButtonColor: '#FFFFFF',
                  MarketingBannerEnabled: false,
                  MarketingBannerContent: '',
                  MarketingBannerBackgroundColor: '#A3E635',
                  MarketingBannerTextColor: '#1A2E05',
                  MarketingBannerIcon: 'megaphone',
                  MarketingBannerEffectEnabled: false,
                  MarketingBannerEffectPreset: 'glyph-ember',
                  MarketingBannerEffectEmojiTheme: 'funny',
                  MarketingBannerEffectEmojiDensity: 5,
                  MarketingBannerEffectColor: '',
                  MarketingBannerEffectHighlightColor: '',
                  MarketingBannerCountdownEnabled: false,
                  MarketingBannerCountdownEndAt: 0,
                  MarketingBannerLinkURL: '',
                  MarketingBannerButtonText: '',
                  MarketingBannerButtonColor: '#FFFFFF',
                  ...overrides,
                }}
              />
            </SettingsPageProvider>
          </I18nextProvider>
        </QueryClientProvider>
      )
    })
    const save = actionsContainer.querySelector('button')
    assert.ok(save)
    return { container, save, requests }
  }

  test('shows only style controls for automatic free-model promotions', async (context) => {
    const { container } = await renderEditor(context)
    assert.match(container.textContent ?? '', /Global announcement banner/)
    assert.match(container.textContent ?? '', /Limited-time model offer/)
    assert.equal(
      container.querySelectorAll('[aria-label="Banner preview"]').length,
      2
    )

    const backgroundInput = container.querySelector<HTMLInputElement>(
      'input[name="MarketingBannerBackgroundColor"]'
    )
    const textInput = container.querySelector<HTMLInputElement>(
      'input[name="MarketingBannerTextColor"]'
    )
    const linkInput = container.querySelector<HTMLInputElement>(
      'input[name="MarketingBannerLinkURL"]'
    )
    const buttonTextInput = container.querySelector<HTMLInputElement>(
      'input[name="MarketingBannerButtonText"]'
    )
    const buttonColorInput = container.querySelector<HTMLInputElement>(
      'input[name="MarketingBannerButtonColor"]'
    )
    const freeModelHeading = [...container.querySelectorAll('h3')].find(
      (heading) => heading.textContent === 'Limited-time model offer'
    )
    const freeModelSection = freeModelHeading?.closest('section')
    const couponButton = freeModelSection?.querySelector<HTMLElement>(
      '[aria-label="Coupon"]'
    )
    assert.ok(backgroundInput)
    assert.ok(textInput)
    assert.ok(linkInput)
    assert.ok(buttonTextInput)
    assert.ok(buttonColorInput)
    assert.ok(freeModelSection)
    assert.ok(couponButton)
    const preview = freeModelSection.querySelector(
      '[aria-label="Banner preview"]'
    )
    const defaultPreviewButton =
      preview?.querySelector<HTMLButtonElement>('button')
    assert.ok(preview)
    assert.equal(defaultPreviewButton?.textContent, 'Click to view')
    assert.ok(defaultPreviewButton?.classList.contains('h-6'))
    assert.ok(defaultPreviewButton?.classList.contains('max-w-20'))
    assert.ok(defaultPreviewButton?.classList.contains('px-2'))
    const customIconInputs = container.querySelectorAll<HTMLInputElement>(
      'input[aria-label="Custom characters or emoji"]'
    )
    assert.equal(customIconInputs.length, 2)
    assert.equal(
      freeModelSection.querySelector('input[name="MarketingBannerContent"]'),
      null
    )
    const switches = freeModelSection.querySelectorAll('[role="switch"]')
    assert.equal(switches.length, 1)
    assert.equal(
      switches[0]?.getAttribute('aria-label'),
      'Enable banner effects'
    )
    assert.equal(
      freeModelSection.querySelector('input[type="datetime-local"]'),
      null
    )

    await act(async () => {
      changeInputValue(backgroundInput, '#123456')
      changeInputValue(textInput, '#FEDCBA')
      changeInputValue(linkInput, '/wallet')
      changeInputValue(buttonTextInput, 'Explore deals')
      changeInputValue(buttonColorInput, '#112233')
      couponButton.click()
    })
    assert.equal(linkInput.checkValidity(), true)

    assert.match(preview.textContent ?? '', /Model A is 20% off/)
    assert.match(preview.textContent ?? '', /00:01:23:45/)
    assert.match(
      preview.getAttribute('style') ?? '',
      /background-color: #123456/i
    )
    assert.match(preview.getAttribute('style') ?? '', /color: #fedcba/i)
    const previewButton = preview.querySelector<HTMLButtonElement>('button')
    assert.equal(previewButton?.textContent, 'Explore deals')
    assert.match(
      previewButton?.getAttribute('style') ?? '',
      /background-color: #112233/i
    )
    assert.match(previewButton?.getAttribute('style') ?? '', /color: #ffffff/i)
    assert.equal(couponButton.getAttribute('aria-pressed'), 'true')
    const iconCount = preview.querySelectorAll('svg').length
    await act(async () => couponButton.click())
    assert.equal(couponButton.getAttribute('aria-pressed'), 'false')
    assert.equal(preview.querySelectorAll('svg').length, iconCount - 1)

    await act(async () => {
      changeInputValue(customIconInputs[1], '🎉 限时优惠')
    })
    assert.equal(couponButton.getAttribute('aria-pressed'), 'false')
    assert.match(preview.textContent ?? '', /🎉 限时优惠/)
    assert.equal(
      preview.querySelector('[data-banner-custom-icon]')?.textContent,
      '🎉 限时优惠'
    )

    await act(async () => {
      changeInputValue(customIconInputs[0], '📣 公告')
      changeInputValue(customIconInputs[1], '🎉'.repeat(101))
    })
    assert.equal(
      [...customIconInputs[1].value].length,
      100,
      'emoji must be counted by Unicode code point'
    )
    const previews = container.querySelectorAll<HTMLElement>(
      '[aria-label="Banner preview"]'
    )
    assert.equal(
      previews[0]?.querySelector('[data-banner-custom-icon]')?.textContent,
      '📣 公告'
    )

    assert.equal(container.querySelector('[aria-label="Effect preset"]'), null)
    assert.equal(container.querySelector('[data-banner-effect]'), null)
  })

  test('restores the selected preset when effects are re-enabled by keyboard', async (context) => {
    const { container } = await renderEditor(context, {
      GlobalBannerEffectEnabled: true,
      GlobalBannerEffectPreset: 'meteors',
    })
    const effectSwitch = container.querySelector<HTMLElement>(
      '[role="switch"][aria-label="Enable banner effects"]'
    )
    assert.ok(effectSwitch)
    await act(async () => effectSwitch.click())
    assert.equal(effectSwitch.getAttribute('aria-checked'), 'false')
    assert.equal(container.querySelector('[aria-label="Effect preset"]'), null)
    assert.equal(container.querySelector('[data-banner-effect]'), null)

    await act(async () => {
      effectSwitch.focus()
      for (const type of ['keydown', 'keyup']) {
        effectSwitch.dispatchEvent(
          new KeyboardEvent(type, { key: ' ', bubbles: true })
        )
      }
    })
    assert.equal(effectSwitch.getAttribute('aria-checked'), 'true')
    const selected = container.querySelector(
      '[aria-label="Effect preset"] [aria-pressed="true"]'
    )
    assert.equal(selected?.textContent, 'Meteor shower')
    assert.ok(container.querySelector('[data-banner-effect="meteors"]'))
  })

  test('previews and saves independent effects for both banners', async (context) => {
    const { container, save, requests } = await renderEditor(context, {
      MarketingBannerEffectEnabled: true,
      MarketingBannerEffectPreset: 'aurora',
    })

    const [globalSwitch, offerSwitch] = container.querySelectorAll<HTMLElement>(
      '[role="switch"][aria-label="Enable banner effects"]'
    )
    const [globalPreview, offerPreview] = container.querySelectorAll(
      '[aria-label="Banner preview"]'
    )
    assert.equal(globalSwitch.getAttribute('aria-checked'), 'false')
    assert.equal(offerSwitch.getAttribute('aria-checked'), 'true')
    assert.equal(globalPreview.querySelector('[data-banner-effect]'), null)
    assert.ok(offerPreview.querySelector('[data-banner-effect="aurora"]'))

    await act(async () => globalSwitch.click())
    assert.ok(globalPreview.querySelector('[data-banner-effect="glyph-ember"]'))
    const [globalPresets, offerPresets] = container.querySelectorAll(
      '[aria-label="Effect preset"]'
    )
    const risingLines = [...globalPresets.querySelectorAll('button')].find(
      (item) => item.textContent === 'Rising lines'
    )
    const meteors = [...offerPresets.querySelectorAll('button')].find(
      (item) => item.textContent === 'Meteor shower'
    )
    assert.ok(risingLines)
    assert.ok(meteors)
    await act(async () => {
      risingLines.click()
      meteors.click()
    })
    assert.ok(
      globalPreview.querySelector('[data-banner-effect="rising-lines"]')
    )
    assert.ok(offerPreview.querySelector('[data-banner-effect="meteors"]'))
    await act(async () => offerSwitch.click())
    assert.equal(offerPreview.querySelector('[data-banner-effect]'), null)
    assert.ok(
      globalPreview.querySelector('[data-banner-effect="rising-lines"]')
    )

    await act(async () => save.click())
    assert.deepEqual(requests, [
      { key: 'global_banner.effect_preset', value: 'rising-lines' },
      { key: 'global_banner.effect_enabled', value: true },
      { key: 'marketing_banner.effect_preset', value: 'meteors' },
      { key: 'marketing_banner.effect_enabled', value: false },
    ])
  })

  test('retains custom colors while unused colors follow the selected preset', async (context) => {
    const { container, save, requests } = await renderEditor(context, {
      GlobalBannerEffectEnabled: true,
      MarketingBannerEffectEnabled: true,
    })
    const [main, offerMain] = container.querySelectorAll<HTMLInputElement>(
      'input[type="color"][aria-label="Effect color"]'
    )
    const [highlight, offerHighlight] =
      container.querySelectorAll<HTMLInputElement>(
        'input[type="color"][aria-label="Highlight color"]'
      )
    const highlightInput = container.querySelector<HTMLInputElement>(
      'input[name="MarketingBannerEffectHighlightColor"]'
    )
    const aurora = [...container.querySelectorAll('button')].find(
      (button) => button.textContent === 'Aurora'
    )
    assert.ok(highlightInput)
    assert.ok(aurora)
    const originalHighlight = highlight.value
    const originalOfferMain = offerMain.value
    await act(async () => {
      changeInputValue(main, '#1122aa')
      changeInputValue(highlightInput, '#bbaa33')
      aurora.click()
    })
    assert.equal(main.value, '#1122aa')
    assert.notEqual(highlight.value, originalHighlight)
    assert.equal(offerMain.value, originalOfferMain)
    assert.equal(offerHighlight.value, '#bbaa33')

    await act(async () => save.click())
    assert.deepEqual(requests, [
      { key: 'global_banner.effect_preset', value: 'aurora' },
      { key: 'global_banner.effect_color', value: '#1122AA' },
      { key: 'marketing_banner.effect_highlight_color', value: '#BBAA33' },
    ])
  })

  test('reset clears both saved effect colors for only the selected banner', async (context) => {
    const { container, save, requests } = await renderEditor(context, {
      GlobalBannerEffectEnabled: true,
      GlobalBannerEffectColor: '#AA2211',
      GlobalBannerEffectHighlightColor: '#222222',
      MarketingBannerEffectEnabled: true,
      MarketingBannerEffectColor: '#AABBCC',
    })
    const [reset, offerReset] = [
      ...container.querySelectorAll('button'),
    ].filter((button) => button.textContent === 'Reset effect colors')
    assert.equal(reset.disabled, false)
    await act(async () => reset.click())
    assert.equal(reset.disabled, true)
    assert.equal(offerReset.disabled, false)
    for (const name of [
      'GlobalBannerEffectColor',
      'GlobalBannerEffectHighlightColor',
    ]) {
      const input = container.querySelector<HTMLInputElement>(
        `input[name="${name}"]`
      )
      assert.ok(input)
      assert.equal(input.value, '')
      assert.match(input.placeholder, /^#[0-9A-F]{6}$/i)
    }
    await act(async () => save.click())
    assert.deepEqual(requests, [
      { key: 'global_banner.effect_color', value: '' },
      { key: 'global_banner.effect_highlight_color', value: '' },
    ])
  })

  test('rejects malformed color input without blocking a later switch off', async (context) => {
    const { container, save, requests } = await renderEditor(context, {
      GlobalBannerEffectEnabled: true,
      GlobalBannerEffectColor: '#AA2211',
    })
    const input = container.querySelector<HTMLInputElement>(
      'input[name="GlobalBannerEffectColor"]'
    )
    const effectSwitch = container.querySelector<HTMLElement>(
      '[role="switch"][aria-label="Enable banner effects"]'
    )
    assert.ok(input)
    assert.ok(effectSwitch)
    await act(async () => changeInputValue(input, '#12'))
    await act(async () => save.click())
    assert.equal(input.getAttribute('aria-invalid'), 'true')
    assert.deepEqual(requests, [])
    await act(async () => effectSwitch.click())
    await act(async () => save.click())
    assert.deepEqual(requests, [
      { key: 'global_banner.effect_enabled', value: false },
    ])
  })

  test('emoji theme selections stay independent and save one theme per banner', async (context) => {
    const { container, save, requests } = await renderEditor(context, {
      GlobalBannerEffectEnabled: true,
      GlobalBannerEffectPreset: 'emoji-pop',
      MarketingBannerEffectEnabled: true,
      MarketingBannerEffectPreset: 'emoji-pop',
      MarketingBannerEffectEmojiTheme: 'space',
    })
    const [globalThemes, offerThemes] = container.querySelectorAll(
      '[aria-label="Emoji theme"]'
    )
    const selected = '[aria-pressed="true"]'
    assert.match(
      globalThemes.querySelector(selected)?.textContent ?? '',
      /Funny faces/
    )
    assert.match(
      offerThemes.querySelector(selected)?.textContent ?? '',
      /Outer space/
    )

    const pets = [...globalThemes.querySelectorAll('button')].find((button) =>
      button.textContent?.includes('Pets')
    )
    const mixed = [...offerThemes.querySelectorAll('button')].find((button) =>
      button.textContent?.includes('Random mix')
    )
    assert.ok(pets)
    assert.ok(mixed)
    await act(async () => pets.click())
    assert.equal(pets.getAttribute('aria-pressed'), 'true')
    assert.match(
      offerThemes.querySelector(selected)?.textContent ?? '',
      /Outer space/
    )
    await act(async () => {
      pets.click()
      mixed.click()
    })
    assert.equal(globalThemes.querySelectorAll(selected).length, 1)
    assert.equal(pets.getAttribute('aria-pressed'), 'true')
    assert.equal(offerThemes.querySelectorAll(selected).length, 1)
    assert.equal(mixed.getAttribute('aria-pressed'), 'true')

    await act(async () => save.click())
    assert.deepEqual(requests, [
      { key: 'global_banner.effect_emoji_theme', value: 'pets' },
      { key: 'marketing_banner.effect_emoji_theme', value: 'mixed' },
    ])
  })

  test('emoji density replaces color controls and saves independent keyboard changes at both limits', async (context) => {
    const { container, save, requests } = await renderEditor(context, {
      GlobalBannerEffectEnabled: true,
      GlobalBannerEffectPreset: 'emoji-pop',
      MarketingBannerEffectEnabled: true,
      MarketingBannerEffectPreset: 'emoji-pop',
      MarketingBannerEffectEmojiDensity: 8,
    })
    const [globalDensity, offerDensity] =
      container.querySelectorAll<HTMLInputElement>('input[type="range"]')
    assert.equal(globalDensity.value, '5')
    assert.equal(offerDensity.value, '8')
    assert.equal(globalDensity.min, '1')
    assert.equal(globalDensity.max, '10')
    const labelId = globalDensity.getAttribute('aria-labelledby')
    assert.ok(labelId)
    assert.equal(
      container.querySelector(`[id="${labelId}"]`)?.textContent,
      'Emoji density'
    )
    assert.equal(
      container.querySelector('input[aria-label="Effect color"]'),
      null
    )
    assert.equal(
      container.querySelector('input[aria-label="Highlight color"]'),
      null
    )
    assert.doesNotMatch(container.textContent ?? '', /Reset effect colors/)
    const previews = container.querySelectorAll('[aria-label="Banner preview"]')
    assert.equal(previews.length, 2)
    for (const preview of previews) {
      assert.ok(preview.querySelector('[data-banner-effect="emoji-pop"]'))
      assert.ok(preview.querySelector('[data-banner-content]')?.textContent)
    }

    await act(async () => {
      globalDensity.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'End', bubbles: true })
      )
      offerDensity.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'Home', bubbles: true })
      )
    })
    assert.equal(globalDensity.getAttribute('aria-valuenow'), '10')
    assert.equal(offerDensity.getAttribute('aria-valuenow'), '1')
    const [globalReadout, offerReadout] = container.querySelectorAll('output')
    assert.equal(globalReadout.textContent, '10')
    assert.equal(offerReadout.textContent, '1')
    await act(async () => save.click())
    assert.deepEqual(requests, [
      { key: 'global_banner.effect_emoji_density', value: 10 },
      { key: 'marketing_banner.effect_emoji_density', value: 1 },
    ])
  })

  test('switching to emoji drops unfinished colors and keeps valid colors and density across toggles', async (context) => {
    const { container, save, requests } = await renderEditor(context, {
      GlobalBannerEffectEnabled: true,
      GlobalBannerEffectColor: '#112233',
    })
    const main = container.querySelector<HTMLInputElement>(
      'input[name="GlobalBannerEffectColor"]'
    )
    const highlight = container.querySelector<HTMLInputElement>(
      'input[name="GlobalBannerEffectHighlightColor"]'
    )
    const effectSwitch = container.querySelector<HTMLElement>(
      '[role="switch"][aria-label="Enable banner effects"]'
    )
    const emoji = [...container.querySelectorAll('button')].find(
      (button) => button.textContent === 'Emoji pop'
    )
    const aurora = [...container.querySelectorAll('button')].find(
      (button) => button.textContent === 'Aurora'
    )
    assert.ok(main)
    assert.ok(highlight)
    assert.ok(emoji)
    assert.ok(aurora)
    assert.ok(effectSwitch)
    await act(async () => {
      changeInputValue(main, '#12')
      changeInputValue(highlight, '#ABCDEF')
    })
    await act(async () => emoji.click())
    const density = container.querySelector<HTMLInputElement>(
      'input[type="range"]'
    )
    assert.ok(density)
    await act(async () => changeInputValue(density, '7'))
    await act(async () => aurora.click())
    assert.equal(container.querySelector('input[type="range"]'), null)
    assert.equal(container.querySelector('[aria-label="Emoji theme"]'), null)
    assert.equal(
      container.querySelector<HTMLInputElement>(
        'input[name="GlobalBannerEffectColor"]'
      )?.value,
      '#112233'
    )
    assert.equal(
      container.querySelector<HTMLInputElement>(
        'input[name="GlobalBannerEffectHighlightColor"]'
      )?.value,
      '#ABCDEF'
    )
    await act(async () => emoji.click())
    await act(async () => effectSwitch.click())
    assert.equal(container.querySelector('input[type="range"]'), null)
    await act(async () => effectSwitch.click())
    assert.equal(
      container.querySelector<HTMLInputElement>('input[type="range"]')?.value,
      '7'
    )
    await act(async () => save.click())
    assert.deepEqual(requests, [
      { key: 'global_banner.effect_emoji_density', value: 7 },
      { key: 'global_banner.effect_preset', value: 'emoji-pop' },
      { key: 'global_banner.effect_highlight_color', value: '#ABCDEF' },
    ])
  })
})
