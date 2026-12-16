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
export {
  GlobalBanner,
  GlobalBannerFrame,
  GlobalBannerHost,
} from './global-banner'
export {
  getGlobalBannerView,
  useActiveModelPromotions,
  useGlobalBanner,
} from './use-global-banner'
export {
  MARKETING_BANNER_ICON_NAMES,
  MARKETING_BANNER_ICON_OPTIONS,
} from './marketing-banner-icons'
export { MarketingBannerIcon } from './marketing-banner-icon'
export { BannerEffect } from './banner-effect'
export {
  BANNER_EFFECT_PRESETS,
  BANNER_EMOJI_THEMES,
  DEFAULT_EMOJI_DENSITY,
  DEFAULT_EMOJI_THEME,
  MAX_EMOJI_DENSITY,
  MIN_EMOJI_DENSITY,
  resolveBannerEffectPreset,
  resolveBannerEmojiTheme,
  resolveEmojiDensity,
} from './types'
export {
  getBannerEffectColors,
  getReadableTextColor,
  safeHexColor,
} from './banner-colors'
export type {
  BannerConfig,
  BannerEffectPreset,
  BannerEmojiTheme,
  FreeModelBannerStyle,
  GlobalBannerData,
  GlobalBannerView,
  ModelPromotion,
} from './types'
export type {
  BannerIconName,
  MarketingBannerIconName,
} from './marketing-banner-icons'
