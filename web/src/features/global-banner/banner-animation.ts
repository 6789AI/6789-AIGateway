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
import { createBannerScene, type BannerAnimationOptions } from './banner-scenes'
import type { BannerEffectPreset } from './types'

const FRAME_INTERVAL = 1000 / 24

export function animateBanner(
  context: CanvasRenderingContext2D,
  preset: BannerEffectPreset,
  options: BannerAnimationOptions,
  reducedMotion: boolean
): () => void {
  const canvas = context.canvas
  const parent = canvas.parentElement
  const content =
    preset === 'emoji-pop'
      ? parent?.querySelector('[data-banner-content]')
      : null
  const pointer = { hover: -Infinity, burst: -Infinity, burstAt: -Infinity }
  let visible = true
  let frame = 0
  let last = 0
  let time = 0
  let draw: ReturnType<typeof createBannerScene> | undefined

  function tick(now: number) {
    if (!draw) return
    const elapsed = now - last
    if (elapsed >= FRAME_INTERVAL) {
      const step = elapsed - (elapsed % FRAME_INTERVAL)
      time += Math.min(step, 100) / 1000
      last += step
      draw(time, pointer)
    }
    frame = requestAnimationFrame(tick)
  }

  function syncPlayback() {
    cancelAnimationFrame(frame)
    if (reducedMotion || document.hidden || !visible || !draw) return
    last = performance.now()
    frame = requestAnimationFrame(tick)
  }

  function resize() {
    const { width, height } = canvas.getBoundingClientRect()
    if (!width || !height) {
      draw = undefined
      syncPlayback()
      return
    }
    const scale = Math.min(window.devicePixelRatio || 1, 2)
    canvas.width = Math.round(width * scale)
    canvas.height = Math.round(height * scale)
    context.setTransform(scale, 0, 0, scale, 0, 0)
    draw = createBannerScene(preset, {
      ctx: context,
      width,
      height,
      contentWidth: content?.getBoundingClientRect().width ?? 0,
      ...options,
    })
    draw(time, pointer)
    syncPlayback()
  }

  function onMove(event: PointerEvent) {
    if (event.pointerType === 'mouse') {
      pointer.hover = event.clientX - canvas.getBoundingClientRect().left
    }
  }

  function onLeave() {
    pointer.hover = -Infinity
  }

  function onBurst(event: PointerEvent) {
    if (event.button !== 0) return
    pointer.burst = event.clientX - canvas.getBoundingClientRect().left
    pointer.burstAt = time
  }

  const sizeObserver = new ResizeObserver(resize)
  sizeObserver.observe(canvas)
  if (content) sizeObserver.observe(content)
  const visibilityObserver = new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting
    syncPlayback()
  })
  visibilityObserver.observe(canvas)
  document.addEventListener('visibilitychange', syncPlayback)
  if (
    !reducedMotion &&
    (preset === 'glyph-ember' || preset === 'rising-lines')
  ) {
    parent?.addEventListener('pointermove', onMove)
    parent?.addEventListener('pointerleave', onLeave)
    parent?.addEventListener('pointerdown', onBurst)
  }

  return () => {
    draw = undefined
    cancelAnimationFrame(frame)
    sizeObserver.disconnect()
    visibilityObserver.disconnect()
    document.removeEventListener('visibilitychange', syncPlayback)
    parent?.removeEventListener('pointermove', onMove)
    parent?.removeEventListener('pointerleave', onLeave)
    parent?.removeEventListener('pointerdown', onBurst)
  }
}
