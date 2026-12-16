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
export type ModelPromotion = {
  model_name: string
  promotion_type: 'free' | 'discount' | 'fixed_price'
  price?: number
  discount_rate?: number
  ends_at?: number
}

export const BANNER_EFFECT_PRESETS = [
  'glyph-ember',
  'aurora',
  'meteors',
  'rising-lines',
  'emoji-pop',
] as const
export type BannerEffectPreset = (typeof BANNER_EFFECT_PRESETS)[number]

export const BANNER_EMOJI_THEMES = [
  'funny',
  'pets',
  'robots',
  'fruit',
  'snacks',
  'space',
  'mixed',
] as const
export type BannerEmojiTheme = (typeof BANNER_EMOJI_THEMES)[number]
export const DEFAULT_EMOJI_THEME = 'funny'

export function resolveBannerEmojiTheme(value: unknown): BannerEmojiTheme {
  return (
    BANNER_EMOJI_THEMES.find((theme) => theme === value) ?? DEFAULT_EMOJI_THEME
  )
}

export const DEFAULT_EMOJI_DENSITY = 5
export const MIN_EMOJI_DENSITY = 1
export const MAX_EMOJI_DENSITY = 10

export function resolveEmojiDensity(value: unknown): number {
  if (
    typeof value === 'number' &&
    Number.isInteger(value) &&
    value >= MIN_EMOJI_DENSITY &&
    value <= MAX_EMOJI_DENSITY
  ) {
    return value
  }
  return DEFAULT_EMOJI_DENSITY
}

export function resolveBannerEffectPreset(value: unknown): BannerEffectPreset {
  return (
    BANNER_EFFECT_PRESETS.find((preset) => preset === value) ?? 'glyph-ember'
  )
}

export type BannerConfig = {
  enabled: boolean
  content: string
  background_color: string
  text_color: string
  effect_enabled?: boolean
  effect_preset?: BannerEffectPreset
  effect_color?: string
  effect_highlight_color?: string
  effect_emoji_density?: number
  effect_emoji_theme?: BannerEmojiTheme
  icon: string
  countdown_enabled: boolean
  countdown_end_at: number
  link_url: string
  button_text: string
  button_color: string
}

export type FreeModelBannerStyle = Pick<
  BannerConfig,
  | 'background_color'
  | 'text_color'
  | 'effect_enabled'
  | 'effect_preset'
  | 'effect_color'
  | 'effect_highlight_color'
  | 'effect_emoji_density'
  | 'effect_emoji_theme'
  | 'icon'
  | 'link_url'
  | 'button_text'
  | 'button_color'
>

export type GlobalBannerData = {
  active: boolean
  global_banner?: BannerConfig
  free_model_banner: FreeModelBannerStyle
  server_time: number
  next_change_at?: number
  models?: ModelPromotion[] | null
  active_models?: ModelPromotion[] | null
}

export type GlobalBannerResponse = {
  success: boolean
  data: GlobalBannerData
}

export type GlobalBannerView = {
  visible: boolean
  globalBanner: BannerConfig
  freeModelBanner: FreeModelBannerStyle
  models: ModelPromotion[]
  activeModels: ModelPromotion[]
  globalRemainingSeconds: number | null
  promotionRemainingSeconds: number | null
}
