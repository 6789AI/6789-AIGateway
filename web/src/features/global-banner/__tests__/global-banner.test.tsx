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
import { after, describe, test } from 'node:test'

import { Window } from 'happy-dom'

import type { BannerConfig, GlobalBannerView } from '../types'

const domWindow = new Window({ url: 'http://localhost/' })
const domGlobals = [
  'window',
  'document',
  'navigator',
  'HTMLElement',
  'SVGElement',
  'Node',
  'Element',
  'Event',
  'CustomEvent',
  'MutationObserver',
  'requestAnimationFrame',
  'cancelAnimationFrame',
  'getComputedStyle',
  'scrollTo',
] as const

for (const key of domGlobals) {
  Object.defineProperty(globalThis, key, {
    configurable: true,
    value: domWindow[key],
  })
}

const { act } = await import('react')
const { createRoot } = await import('react-dom/client')
const {
  RouterProvider,
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
} = await import('@tanstack/react-router')
const { createInstance } = await import('i18next')
const { I18nextProvider, initReactI18next } = await import('react-i18next')
const { GlobalBannerFrame } = await import('../global-banner')
const { getGlobalBannerView } = await import('../use-global-banner')

const i18n = createInstance()
await i18n.use(initReactI18next).init({
  lng: 'en',
  resources: { en: { translation: {} } },
})

const zhCNI18n = createInstance()
await zhCNI18n.use(initReactI18next).init({
  lng: 'zhCN',
  resources: {
    zhCN: {
      translation: {
        '{{model}} is {{percent}}% off': '{{model}} 限时优惠 {{percent}}%',
      },
    },
  },
})

const reactTestGlobals = globalThis as typeof globalThis & {
  IS_REACT_ACT_ENVIRONMENT?: boolean
}
reactTestGlobals.IS_REACT_ACT_ENVIRONMENT = true

describe('global banner', () => {
  after(() => {
    domWindow.close()
  })

  test('renders scheduled free and discount promotions with automatic content and countdown', async () => {
    const rootRoute = createRootRoute()
    const indexRoute = createRoute({
      getParentRoute: () => rootRoute,
      path: '/',
      component: () => (
        <I18nextProvider i18n={i18n}>
          <GlobalBannerFrame
            view={{
              visible: true,
              globalBanner: {
                enabled: false,
                content: '',
                background_color: '#0EA5E9',
                text_color: '#082F49',
                icon: 'gift',
                countdown_enabled: false,
                countdown_end_at: 0,
                link_url: '/special-pricing',
                button_text: 'Learn more',
                button_color: '#FFFFFF',
              },
              freeModelBanner: {
                background_color: '#123456',
                text_color: '#FEDCBA',
                icon: 'rocket',
                link_url: 'https://example.com/promotion',
                button_text: 'View offer',
                button_color: '#123456',
              },
              models: [
                { model_name: 'video-free', promotion_type: 'free' },
                {
                  model_name: 'clip-discount',
                  promotion_type: 'discount',
                  discount_rate: 0.8,
                },
              ],
              activeModels: [],
              globalRemainingSeconds: null,
              promotionRemainingSeconds: 90_061,
            }}
          >
            <main>Route content</main>
          </GlobalBannerFrame>
        </I18nextProvider>
      ),
    })
    const pricingRoute = createRoute({
      getParentRoute: () => rootRoute,
      path: '/pricing',
      component: () => null,
    })
    const router = createRouter({
      routeTree: rootRoute.addChildren([indexRoute, pricingRoute]),
      history: createMemoryHistory({ initialEntries: ['/'] }),
    })
    const container = document.createElement('div')
    document.body.append(container)
    const root = createRoot(container)

    await act(async () => {
      root.render(<RouterProvider router={router} />)
      await router.load()
    })

    const frame = container.querySelector('[data-global-banner-visible="true"]')
    const freeModelBanner = container.querySelector(
      'aside[aria-label="Limited-time model offer"]'
    )
    assert.ok(frame)
    assert.equal(frame.getAttribute('data-global-banner-count'), '1')
    assert.match(frame.getAttribute('style') ?? '', /padding-top: 2.5rem/i)
    assert.equal(
      document.documentElement.style.getPropertyValue('--global-banner-height'),
      '2.5rem'
    )
    assert.ok(freeModelBanner)
    assert.match(
      freeModelBanner.getAttribute('style') ?? '',
      /background-color: #123456/i
    )
    assert.match(freeModelBanner.getAttribute('style') ?? '', /color: #fedcba/i)
    assert.match(freeModelBanner.textContent ?? '', /video-free is free now/)
    assert.match(freeModelBanner.textContent ?? '', /clip-discount is 20% off/)
    assert.equal(freeModelBanner.querySelectorAll('svg').length, 1)
    assert.equal(
      freeModelBanner.querySelector('time')?.getAttribute('aria-label'),
      'Offer period remaining: 01:01:01:01'
    )
    const actionLink = freeModelBanner.querySelector<HTMLAnchorElement>('a')
    assert.equal(
      actionLink?.getAttribute('href'),
      'https://example.com/promotion'
    )
    assert.equal(actionLink?.textContent, 'View offer')
    assert.ok(actionLink?.classList.contains('h-6'))
    assert.ok(actionLink?.classList.contains('max-w-20'))
    assert.ok(actionLink?.classList.contains('px-2'))
    assert.ok(actionLink?.querySelector('span')?.classList.contains('truncate'))
    assert.match(
      actionLink?.getAttribute('style') ?? '',
      /background-color: #123456/i
    )
    assert.match(actionLink?.getAttribute('style') ?? '', /color: #ffffff/i)
    assert.match(frame.textContent ?? '', /Route content/)

    await act(async () => root.unmount())
    container.remove()
  })

  test('does not reserve top space when no banner is visible', async () => {
    const container = document.createElement('div')
    document.body.append(container)
    const root = createRoot(container)

    await act(async () => {
      root.render(
        <GlobalBannerFrame
          view={{
            visible: false,
            globalBanner: {
              enabled: false,
              content: '',
              background_color: '#0EA5E9',
              text_color: '#082F49',
              icon: 'gift',
              countdown_enabled: false,
              countdown_end_at: 0,
              link_url: '',
              button_text: '',
              button_color: '#FFFFFF',
            },
            freeModelBanner: {
              background_color: '#A3E635',
              text_color: '#1A2E05',
              icon: 'megaphone',
              link_url: '',
              button_text: '',
              button_color: '#FFFFFF',
            },
            models: [],
            activeModels: [],
            globalRemainingSeconds: null,
            promotionRemainingSeconds: null,
          }}
        >
          <main>Route content</main>
        </GlobalBannerFrame>
      )
    })

    const frame = container.querySelector(
      '[data-global-banner-visible="false"]'
    )
    assert.ok(frame)
    assert.equal(frame.getAttribute('data-global-banner-count'), '0')
    assert.match(frame.getAttribute('style') ?? '', /padding-top: 0rem/i)
    assert.equal(container.querySelector('aside'), null)

    await act(async () => root.unmount())
    container.remove()
  })

  test('toggles each banner effect independently without covering links or countdowns', async () => {
    const container = document.createElement('div')
    document.body.append(container)
    const root = createRoot(container)
    const defaults = getGlobalBannerView(undefined, 0, 0)
    type Effect = Pick<BannerConfig, 'effect_enabled' | 'effect_preset'>
    const render = (global: Effect, promotion: Effect) => {
      const view: GlobalBannerView = {
        ...defaults,
        visible: true,
        globalBanner: {
          ...defaults.globalBanner,
          ...global,
          enabled: true,
          content: 'Service update',
          countdown_enabled: true,
          countdown_end_at: 1060,
          link_url: '/news',
        },
        freeModelBanner: {
          ...defaults.freeModelBanner,
          ...promotion,
          link_url: '/offers',
        },
        models: [{ model_name: 'video-free', promotion_type: 'free' }],
        globalRemainingSeconds: 60,
      }
      return act(async () => {
        root.render(
          <I18nextProvider i18n={i18n}>
            <GlobalBannerFrame view={view}>
              <main />
            </GlobalBannerFrame>
          </I18nextProvider>
        )
      })
    }

    try {
      await render({}, {})
      assert.equal(container.querySelector('canvas'), null)

      await render(
        { effect_enabled: true },
        { effect_enabled: true, effect_preset: 'aurora' }
      )
      const global = container.querySelector('[data-banner-kind="global"]')
      const offer = container.querySelector(
        '[data-banner-kind="model-promotions"]'
      )
      assert.ok(global)
      assert.ok(offer)
      for (const effect of [
        global.querySelector('canvas[data-banner-effect="glyph-ember"]'),
        offer.querySelector('canvas[data-banner-effect="aurora"]'),
      ]) {
        assert.ok(effect)
        assert.equal(effect.getAttribute('aria-hidden'), 'true')
        assert.ok(effect.classList.contains('pointer-events-none'))
      }
      assert.equal(global.querySelector('a')?.getAttribute('href'), '/news')
      assert.equal(offer.querySelector('a')?.getAttribute('href'), '/offers')
      assert.equal(global.querySelector('time')?.textContent, '00:00:01:00')
      const pageStyle = document.documentElement.style
      assert.equal(pageStyle.getPropertyValue('--global-banner-height'), '5rem')

      await render(
        { effect_enabled: true, effect_preset: 'meteors' },
        { effect_enabled: false, effect_preset: 'aurora' }
      )
      const effects = container.querySelectorAll('canvas')
      assert.equal(effects.length, 1)
      assert.equal(effects[0]?.dataset.bannerEffect, 'meteors')
    } finally {
      await act(async () => root.unmount())
      container.remove()
    }
  })

  test('renders custom Unicode characters instead of preset icons', async () => {
    const container = document.createElement('div')
    document.body.append(container)
    const root = createRoot(container)

    await act(async () => {
      root.render(
        <I18nextProvider i18n={i18n}>
          <GlobalBannerFrame
            view={{
              visible: true,
              globalBanner: {
                enabled: true,
                content: 'Service update',
                background_color: '#0EA5E9',
                text_color: '#082F49',
                icon: '📣 公告',
                countdown_enabled: false,
                countdown_end_at: 0,
                link_url: '',
                button_text: '',
                button_color: '#FFFFFF',
              },
              freeModelBanner: {
                background_color: '#A3E635',
                text_color: '#1A2E05',
                icon: '🎉 限时优惠',
                link_url: '',
                button_text: '',
                button_color: '#FFFFFF',
              },
              models: [{ model_name: 'video-free', promotion_type: 'free' }],
              activeModels: [],
              globalRemainingSeconds: null,
              promotionRemainingSeconds: null,
            }}
          >
            <main>Route content</main>
          </GlobalBannerFrame>
        </I18nextProvider>
      )
    })

    const customIcons = container.querySelectorAll<HTMLElement>(
      '[data-banner-custom-icon]'
    )
    assert.equal(customIcons.length, 2)
    assert.equal(customIcons[0]?.textContent, '📣 公告')
    assert.equal(customIcons[1]?.textContent, '🎉 限时优惠')
    assert.ok(customIcons[0]?.classList.contains('leading-5'))
    assert.ok(!customIcons[0]?.classList.contains('leading-none'))
    assert.ok(customIcons[1]?.classList.contains('leading-5'))
    assert.ok(!customIcons[1]?.classList.contains('leading-none'))
    assert.equal(container.querySelectorAll('aside svg').length, 0)

    await act(async () => root.unmount())
    container.remove()
  })

  test('renders discount promotions for the zhCN interface locale', async () => {
    const container = document.createElement('div')
    document.body.append(container)
    const root = createRoot(container)

    await act(async () => {
      root.render(
        <I18nextProvider i18n={zhCNI18n}>
          <GlobalBannerFrame
            view={{
              visible: true,
              globalBanner: {
                enabled: false,
                content: '',
                background_color: '#0EA5E9',
                text_color: '#082F49',
                icon: '',
                countdown_enabled: false,
                countdown_end_at: 0,
                link_url: '',
                button_text: '',
                button_color: '#FFFFFF',
              },
              freeModelBanner: {
                background_color: '#A3E635',
                text_color: '#1A2E05',
                icon: '🎉 限时优惠',
                link_url: '',
                button_text: '',
                button_color: '#FFFFFF',
              },
              models: [
                {
                  model_name: 'nano-banana-2',
                  promotion_type: 'discount',
                  discount_rate: 0.8,
                },
              ],
              activeModels: [],
              globalRemainingSeconds: null,
              promotionRemainingSeconds: 60,
            }}
          >
            <main>Route content</main>
          </GlobalBannerFrame>
        </I18nextProvider>
      )
    })

    assert.match(container.textContent ?? '', /nano-banana-2/)
    assert.match(container.textContent ?? '', /20%/)
    assert.match(container.textContent ?? '', /🎉 限时优惠/)

    await act(async () => root.unmount())
    container.remove()
  })
})
