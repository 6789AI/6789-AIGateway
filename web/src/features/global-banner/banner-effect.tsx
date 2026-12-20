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
import { useEffect, useRef } from 'react'

import { useMediaQuery } from '@/hooks/use-media-query'
import { cn } from '@/lib/utils'

import { getBannerEffectColors, type BannerEffectColors } from './banner-colors'
import {
  resolveBannerEffectPreset,
  resolveBannerEmojiTheme,
  resolveEmojiDensity,
  type BannerEffectPreset,
  type BannerEmojiTheme,
} from './types'

type BannerEffectProps = Partial<BannerEffectColors> & {
  preset?: BannerEffectPreset
  backgroundColor: string
  emojiDensity?: number
  emojiTheme?: BannerEmojiTheme
}

export function BannerEffect(props: BannerEffectProps) {
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const reducedMotion = useMediaQuery('(prefers-reduced-motion: reduce)')
  const preset = resolveBannerEffectPreset(props.preset)
  const emojiDensity = resolveEmojiDensity(props.emojiDensity)
  const emojiTheme = resolveBannerEmojiTheme(props.emojiTheme)
  const { color, highlightColor } = getBannerEffectColors(
    preset,
    props.backgroundColor,
    props.color,
    props.highlightColor
  )

  useEffect(() => {
    const canvas = canvasRef.current
    const context = canvas?.getContext('2d')
    if (!canvas || !context) return

    let disposed = false
    let stop: (() => void) | undefined
    void import('./banner-animation')
      .then(({ animateBanner }) => {
        if (disposed) return
        stop = animateBanner(
          context,
          preset,
          { color, highlightColor, emojiDensity, emojiTheme },
          reducedMotion
        )
      })
      .catch(() => {
        // The banner remains usable with its configured solid color.
        if (!disposed) context.clearRect(0, 0, canvas.width, canvas.height)
      })
    return () => {
      disposed = true
      stop?.()
    }
  }, [preset, color, highlightColor, emojiDensity, emojiTheme, reducedMotion])

  return (
    <canvas
      ref={canvasRef}
      data-banner-effect={preset}
      aria-hidden='true'
      className={cn(
        'pointer-events-none absolute inset-0 -z-10 size-full',
        preset !== 'emoji-pop' &&
          '[mask-image:radial-gradient(ellipse_54%_75%_at_center,transparent_25%,#0003_52%,black_90%)]'
      )}
    />
  )
}
