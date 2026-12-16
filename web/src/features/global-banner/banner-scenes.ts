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
import type { BannerEffectColors } from './banner-colors'
import { emojiPop } from './emoji-pop'
import type { BannerEffectPreset, BannerEmojiTheme } from './types'

type BannerPointer = { hover: number; burst: number; burstAt: number }
type DrawFrame = (time: number, pointer: BannerPointer) => void
export type BannerAnimationOptions = BannerEffectColors & {
  emojiDensity: number
  emojiTheme: BannerEmojiTheme
}
export type BannerScene = BannerAnimationOptions & {
  ctx: CanvasRenderingContext2D
  width: number
  height: number
  contentWidth: number
}

// Rasterize the heat ramp once. The narrow strip only needs five rows at 40px.
function glyphEmbers(scene: BannerScene): DrawFrame {
  const { ctx, width, height, color, highlightColor } = scene
  const glyphs =
    '.\'`^",:;Il!i><~+_-?][}{1)(|/tfjrxnuvczXYUJCLQ0OZmwqpdbkhao*#MW&8%B@$'
  const atlas = document.createElement('canvas')
  atlas.width = glyphs.length * 32
  atlas.height = 32
  const pen = atlas.getContext('2d')
  if (!pen) return () => undefined
  pen.font = '600 18px ui-monospace, monospace'
  pen.textBaseline = 'middle'
  pen.textAlign = 'center'
  pen.shadowBlur = 5
  const ramp = pen.createLinearGradient(0, 0, atlas.width, 0)
  ramp.addColorStop(0.4, color)
  ramp.addColorStop(0.8, highlightColor)
  ramp.addColorStop(1, '#fff6eb')
  pen.fillStyle = ramp
  for (let i = 0; i < glyphs.length; i++) {
    pen.shadowColor = i < glyphs.length * 0.6 ? color : highlightColor
    pen.fillText(glyphs[i], i * 32 + 16, 17)
  }

  const glow = ctx.createLinearGradient(0, height * 0.15, 0, height)
  glow.addColorStop(0, `${color}00`)
  glow.addColorStop(0.7, `${color}36`)
  glow.addColorStop(1, `${highlightColor}66`)
  const rows = Math.max(3, Math.round(height / 8))
  const columns = Array.from({ length: Math.ceil(width / 6) }, (_, i) => ({
    x: 3 + i * 6,
    phase: Math.random() * 2 * Math.PI,
  }))
  const sparks = Array.from({ length: Math.ceil(width / 23) }, () => ({
    x: Math.random() * width,
    phase: Math.random(),
    speed: 0.35 + Math.random() * 0.45,
  }))

  return (time, pointer) => {
    ctx.fillStyle = glow
    ctx.fillRect(0, 0, width, height)
    const burst = Math.exp(-(time - pointer.burstAt) * 2.5)
    for (const { x, phase } of columns) {
      const lift = burst * Math.exp(-(((x - pointer.burst) / 45) ** 2))
      const cool = Math.exp(-(((x - pointer.hover) / 34) ** 2))
      const fuel =
        0.78 + 0.17 * Math.sin(x * 0.071 + time * 1.6) + lift - cool * 0.55
      for (let row = 0; row < rows; row++) {
        const altitude = row / rows
        const flow = x - row * 2 + 5 * Math.sin(time * 2 + row + x * 0.035)
        const swirl =
          Math.sin(flow * 0.12 - time * 2) + Math.sin(flow * 0.32 + time * 3)
        const flicker = Math.sin(phase - row * 1.8 + time * 7)
        const heat = fuel + swirl * 0.1 + flicker * 0.12 - altitude * 1.15
        if (heat < 0.1) continue
        const glyph = Math.min(
          glyphs.length - 1,
          Math.floor(heat * glyphs.length)
        )
        const y = height - ((row + 0.5) * height) / rows
        ctx.globalAlpha = Math.min(0.9, heat * 0.86)
        ctx.drawImage(atlas, glyph * 32, 0, 32, 32, x - 8, y - 8, 16, 16)
      }
    }
    ctx.fillStyle = highlightColor
    ctx.font = 'bold 9px monospace'
    for (const spark of sparks) {
      const age = (time * spark.speed + spark.phase) % 1
      const x = spark.x + age * 9 + Math.sin(age * 8) * 2
      ctx.globalAlpha = Math.sin(age * Math.PI) * 0.92
      ctx.fillText(spark.speed > 0.65 ? '+' : '·', x, height * (1 - age) + 3)
    }
  }
}

function aurora(scene: BannerScene): DrawFrame {
  const { ctx, width, height, color, highlightColor } = scene
  const ribbon = ctx.createLinearGradient(0, 0, width, 0)
  ribbon.addColorStop(0, color)
  ribbon.addColorStop(0.22, highlightColor)
  ribbon.addColorStop(0.78, color)
  ribbon.addColorStop(1, highlightColor)
  return (time) => {
    ctx.strokeStyle = ribbon
    for (let band = 0; band < 2; band++) {
      const path = new Path2D()
      const phase = time * 0.7 + band * 2.4
      for (let x = -12; x <= width + 12; x += 3) {
        const wave =
          Math.sin(x * 0.018 + phase) + 0.5 * Math.sin(x * 0.036 - time + band)
        path.lineTo(x, height * (0.46 + band * 0.28 + wave * 0.23))
      }
      // Layer a translucent curtain above a narrow, luminous lower edge.
      ctx.save()
      ctx.lineWidth = 1
      ctx.globalAlpha = 0.55
      ctx.stroke(path)
      ctx.lineWidth = 6
      for (let i = 0; i < 12; i++) {
        ctx.globalAlpha = 0.26 * (1 - i / 12) ** 2
        ctx.stroke(path)
        ctx.translate(1, -2.5)
      }
      ctx.restore()
    }
  }
}

function meteors(scene: BannerScene): DrawFrame {
  const { ctx, width, height, color, highlightColor } = scene
  const stars = Array.from({ length: Math.ceil(width / 9) }, () => ({
    x: Math.random() * width,
    y: Math.random() * height,
    radius: Math.random() * 0.8 + 0.3,
  }))
  const count = Math.ceil(width / 130)
  const halo = ctx.createRadialGradient(0, 0, 0, 0, 0, 9)
  halo.addColorStop(0, highlightColor)
  halo.addColorStop(0.17, color)
  halo.addColorStop(0.4, `${color}55`)
  halo.addColorStop(1, `${color}00`)
  const tails = [48, 64, 80].map((length) => {
    const rise = (length * (height + 18)) / 160
    const gradient = ctx.createLinearGradient(0, 0, length, -rise)
    gradient.addColorStop(0, highlightColor)
    gradient.addColorStop(0.26, `${color}cc`)
    gradient.addColorStop(1, `${color}00`)
    return { length, rise, gradient }
  })
  return (time) => {
    ctx.fillStyle = highlightColor
    stars.forEach((star, i) => {
      ctx.globalAlpha = 0.43 + Math.sin(i * 31 + time * 2) * 0.27
      ctx.beginPath()
      ctx.arc(star.x, star.y, star.radius, 0, Math.PI * 2)
      ctx.fill()
    })
    for (let i = 0; i < count; i++) {
      const age = (time * (0.42 + (i % 3) * 0.06) + i * 0.618 + 0.38) % 1
      const x = ((i + 0.5) * width) / count + 160 * (0.5 - age)
      const y = (height + 18) * age
      const tail = tails[i % tails.length]
      ctx.save()
      ctx.translate(x, y)
      ctx.globalAlpha = Math.sin(age * Math.PI)
      ctx.strokeStyle = tail.gradient
      ctx.lineWidth = 1.25
      ctx.beginPath()
      ctx.moveTo(0, 0)
      ctx.lineTo(tail.length, -tail.rise)
      ctx.stroke()
      ctx.fillStyle = halo
      ctx.fillRect(-9, -9, 18, 18)
      ctx.restore()
    }
  }
}

// The banner's text mask splits the luminous horizon into two visible wings.
function risingLines(scene: BannerScene): DrawFrame {
  const { ctx, width, height, color, highlightColor } = scene
  const horizon = height * 0.9
  const haze = ctx.createLinearGradient(0, 0, 0, height)
  haze.addColorStop(0, `${color}00`)
  haze.addColorStop(0.58, `${color}25`)
  haze.addColorStop(0.83, `${color}87`)
  haze.addColorStop(0.9, `${highlightColor}bb`)
  haze.addColorStop(1, `${color}28`)

  // Cache the fine core and soft halo of each streak in one scalable sprite.
  const ray = document.createElement('canvas')
  ray.width = 16
  ray.height = 64
  const pen = ray.getContext('2d')
  if (!pen) return () => undefined
  const trail = pen.createLinearGradient(0, 0, 0, ray.height)
  trail.addColorStop(0, highlightColor)
  trail.addColorStop(0.28, `${highlightColor}ad`)
  trail.addColorStop(1, `${color}00`)
  pen.fillStyle = trail
  pen.shadowColor = highlightColor
  pen.shadowBlur = 5
  pen.fillRect(7, 0, 2, ray.height)
  pen.fillRect(7, 0, 2, 3)

  const columns = Array.from({ length: Math.ceil(width / 3) }, (_, i) => ({
    x: i * 3 + Math.random() * 2,
    phase: Math.random(),
    depth: Math.random(),
    lift: 0,
  }))
  let previous = 0
  return (time, pointer) => {
    const dt = time - previous
    previous = time
    ctx.fillStyle = haze
    ctx.fillRect(0, 0, width, height)
    ctx.fillStyle = highlightColor
    ctx.fillRect(0, horizon, width, 1)
    ctx.save()
    ctx.beginPath()
    ctx.rect(0, 0, width, horizon)
    ctx.clip()
    for (const column of columns) {
      const { x, phase, depth } = column
      const draft = Math.exp(-(((x - pointer.hover) / 32) ** 2))
      column.lift += dt * draft * 0.6
      const age = (time * (0.2 + depth * 0.36) + phase + column.lift) % 1
      const rise = horizon * age
      const length = height * (0.22 + 0.65 * depth)
      const strength = 0.16 + depth ** 4 * 0.84
      ctx.globalAlpha = Math.min(1, (strength + draft * 0.45) * (1 - age ** 3))
      ctx.drawImage(ray, x - 4, horizon - rise, 8, length)
      ctx.globalAlpha = 0.2 + 0.35 * phase
      ctx.drawImage(ray, x - 4, horizon - 1 - 7 * phase ** 3, 8, 12)
      if (depth < 0.26) {
        ctx.globalAlpha = Math.sin(age * Math.PI) * 0.85
        ctx.fillRect(
          x + Math.sin(time + phase * 12) * 3,
          horizon - rise,
          1.3,
          1.3
        )
      }
    }
    const elapsed = time - pointer.burstAt
    if (elapsed < 2) {
      for (let i = 0; i < 9; i++) {
        const age = elapsed - ((i * 7) % 9) * 0.025
        if (age <= 0) continue
        const x = pointer.burst + (i - 4) * 9 + 3 * Math.sin(i * 5)
        const apex = horizon * (0.69 + 0.28 * Math.cos(i * 2))
        ctx.globalAlpha = (1 - age / 2) ** 2
        ctx.drawImage(
          ray,
          x - 6,
          horizon - apex * (1 - Math.exp(-age * 4)),
          12,
          height
        )
      }
    }
    ctx.restore()
  }
}

const scenes = {
  'glyph-ember': glyphEmbers,
  aurora,
  meteors,
  'rising-lines': risingLines,
  'emoji-pop': emojiPop,
}

export function createBannerScene(
  preset: BannerEffectPreset,
  scene: BannerScene
): DrawFrame {
  const { ctx, width, height } = scene
  const draw = scenes[preset](scene)
  return (time, pointer) => {
    ctx.clearRect(0, 0, width, height)
    ctx.globalAlpha = 1
    draw(time, pointer)
  }
}
