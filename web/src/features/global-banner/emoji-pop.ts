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
import type { BannerScene } from './banner-scenes'
import type { BannerEmojiTheme } from './types'

// Separate by spaces so emoji with variation selectors stay together.
const collections = {
  funny: '🤣 🤪 😂 😜 🤓 🙃 😎 😏 👻 🐸 🙈 🥳 🤭 😆 🤡 🤠 😝 🤯'.split(' '),
  pets: '🐶 🐱 🐹 🐰 🐾 🦜 🐢 🐠 🐕 🐈 🐩 🐇 🦔 🐥 🐭 🐿️'.split(' '),
  robots: '🤖 👾 🦾 ⚙️ 🤖 🕹️ 🔋 🦿 👾 🔧 📡 🤖 💾 ⚡'.split(' '),
  fruit: '🍎 🍊 🍋 🍉 🍇 🍓 🍒 🍑 🥭 🍍 🥝 🍐 🍏 🍌 🫐 🥥'.split(' '),
  snacks: '🍿 🍩 🍟 🍕 🍔 🍪 🍫 🍦 🧁 🍭 🥨 🍰 🧇 🍙 🥐 🍬'.split(' '),
  space: '🚀 🛸 🪐 🌙 🌍 ⭐ 👽 🛰️ ☄️ 🌌 🌟 🌕 🌠 🧑‍🚀'.split(' '),
}

const emojiThemes: Record<BannerEmojiTheme, string[]> = {
  ...collections,
  mixed: Object.values(collections).flat(),
}
const columns = 16
const cell = 64

export function emojiPop(scene: BannerScene): (time: number) => void {
  const { ctx, width, height, contentWidth, emojiDensity } = scene
  // Keep the entire text, countdown and button area clear, even on mobile.
  const space = (width - contentWidth) / 2 - 2
  if (space < 10) return () => undefined

  const faces = emojiThemes[scene.emojiTheme]
  const atlas = document.createElement('canvas')
  atlas.width = Math.min(faces.length, columns) * cell
  atlas.height = Math.ceil(faces.length / columns) * cell
  const pen = atlas.getContext('2d')
  if (!pen) return () => undefined
  pen.font =
    '48px "Apple Color Emoji", "Segoe UI Emoji", "Noto Color Emoji", sans-serif'
  pen.textAlign = 'center'
  pen.textBaseline = 'middle'
  const sprites = faces.map((face, i) => {
    const x = (i % columns) * cell
    const y = Math.floor(i / columns) * cell
    pen.fillText(face, x + cell / 2, y + cell / 2)
    return { x, y }
  })

  // Draw without replacement so small banners see a variety of emoji.
  const available: typeof sprites = []

  // A slot can only contain one face. On narrow screens the frequency
  // increases with density even when there's room for just one per side.
  const count = Math.ceil((space * emojiDensity) / 340)
  const slot = space / count
  const size = Math.min(height * 0.82, slot)
  const pops = Array.from({ length: count * 2 }, (_, i) => ({
    center: (i < count ? 0 : width - space) + ((i % count) + 0.5) * slot,
    phase: 0.15 + Math.random() * 0.7,
    period: 2.9 - 0.17 * emojiDensity + Math.random() * 0.6,
    cycle: -1,
    sprite: sprites[0],
    offset: 0,
    tilt: 0,
    scale: 1,
  }))

  return (time) => {
    for (const pop of pops) {
      const t = time / pop.period + pop.phase
      if (pop.cycle !== Math.floor(t)) {
        pop.cycle = Math.floor(t)
        if (available.length === 0) available.push(...sprites)
        const index = Math.floor(Math.random() * available.length)
        pop.sprite = available.splice(index, 1)[0]
        pop.offset = (Math.random() - 0.5) * (slot - size)
        pop.tilt = (Math.random() - 0.5) * 0.9
        pop.scale = 0.72 + Math.random() * 0.28
      }
      const age = t - pop.cycle
      const arc = 4 * age * (1 - age)
      const scale = Math.min(1, arc * 2.4)
      const diameter = size * pop.scale * scale
      ctx.save()
      ctx.globalAlpha = scale
      ctx.translate(pop.center + pop.offset, height * (1.05 - 0.6 * arc))
      ctx.rotate(pop.tilt + Math.sin(age * Math.PI * 2) * 0.24)
      ctx.drawImage(
        atlas,
        pop.sprite.x,
        pop.sprite.y,
        cell,
        cell,
        -diameter / 2,
        -diameter / 2,
        diameter,
        diameter
      )
      ctx.restore()
    }
  }
}
