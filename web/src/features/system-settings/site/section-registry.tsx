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
import {
  resolveBannerEffectPreset,
  resolveBannerEmojiTheme,
  resolveEmojiDensity,
} from '@/features/global-banner'
import { parseSidebarNavColors } from '@/lib/navigation-colors'

import { SystemInfoSection } from '../general/system-info-section'
import {
  parseHeaderNavModules,
  parseSidebarModulesAdmin,
  serializeHeaderNavModules,
  serializeSidebarModulesAdmin,
} from '../maintenance/config'
import { HeaderNavigationSection } from '../maintenance/header-navigation-section'
import { NoticeSection } from '../maintenance/notice-section'
import { SidebarColorsSection } from '../maintenance/sidebar-colors-section'
import { SidebarModulesSection } from '../maintenance/sidebar-modules-section'
import type { SiteSettings } from '../types'
import { createSectionRegistry } from '../utils/section-registry'

const SITE_SECTIONS = [
  {
    id: 'system-info',
    titleKey: 'System Information',
    build: (settings: SiteSettings) => (
      <SystemInfoSection
        defaultValues={{
          SystemName: settings.SystemName,
          Logo: settings.Logo,
          Footer: settings.Footer,
          About: settings.About,
          HomePageContent: settings.HomePageContent,
          ServerAddress: settings.ServerAddress,
          TaskPublicAddress: settings.TaskPublicAddress,
          general_setting: {
            docs_link: settings['general_setting.docs_link'],
          },
          legal: {
            user_agreement: settings['legal.user_agreement'],
            privacy_policy: settings['legal.privacy_policy'],
          },
        }}
      />
    ),
  },
  {
    id: 'notice',
    titleKey: 'Global banners',
    build: (settings: SiteSettings) => (
      <NoticeSection
        defaultValues={{
          Notice: settings.Notice ?? '',
          GlobalBannerEnabled: settings['global_banner.enabled'],
          GlobalBannerContent: settings['global_banner.content'],
          GlobalBannerBackgroundColor:
            settings['global_banner.background_color'],
          GlobalBannerTextColor: settings['global_banner.text_color'],
          GlobalBannerIcon: settings['global_banner.icon'],
          GlobalBannerEffectEnabled: settings['global_banner.effect_enabled'],
          GlobalBannerEffectPreset: resolveBannerEffectPreset(
            settings['global_banner.effect_preset']
          ),
          GlobalBannerEffectEmojiTheme: resolveBannerEmojiTheme(
            settings['global_banner.effect_emoji_theme']
          ),
          GlobalBannerEffectEmojiDensity: resolveEmojiDensity(
            settings['global_banner.effect_emoji_density']
          ),
          GlobalBannerEffectColor: settings['global_banner.effect_color'],
          GlobalBannerEffectHighlightColor:
            settings['global_banner.effect_highlight_color'],
          GlobalBannerCountdownEnabled:
            settings['global_banner.countdown_enabled'],
          GlobalBannerCountdownEndAt:
            settings['global_banner.countdown_end_at'],
          GlobalBannerLinkURL: settings['global_banner.link_url'],
          GlobalBannerButtonText: settings['global_banner.button_text'],
          GlobalBannerButtonColor: settings['global_banner.button_color'],
          MarketingBannerEnabled: settings['marketing_banner.enabled'],
          MarketingBannerContent: settings['marketing_banner.content'],
          MarketingBannerBackgroundColor:
            settings['marketing_banner.background_color'],
          MarketingBannerTextColor: settings['marketing_banner.text_color'],
          MarketingBannerIcon: settings['marketing_banner.icon'],
          MarketingBannerEffectEnabled:
            settings['marketing_banner.effect_enabled'],
          MarketingBannerEffectPreset: resolveBannerEffectPreset(
            settings['marketing_banner.effect_preset']
          ),
          MarketingBannerEffectEmojiTheme: resolveBannerEmojiTheme(
            settings['marketing_banner.effect_emoji_theme']
          ),
          MarketingBannerEffectEmojiDensity: resolveEmojiDensity(
            settings['marketing_banner.effect_emoji_density']
          ),
          MarketingBannerEffectColor: settings['marketing_banner.effect_color'],
          MarketingBannerEffectHighlightColor:
            settings['marketing_banner.effect_highlight_color'],
          MarketingBannerCountdownEnabled:
            settings['marketing_banner.countdown_enabled'],
          MarketingBannerCountdownEndAt:
            settings['marketing_banner.countdown_end_at'],
          MarketingBannerLinkURL: settings['marketing_banner.link_url'],
          MarketingBannerButtonText: settings['marketing_banner.button_text'],
          MarketingBannerButtonColor: settings['marketing_banner.button_color'],
        }}
      />
    ),
  },
  {
    id: 'header-navigation',
    titleKey: 'Header navigation',
    build: (settings: SiteSettings) => {
      const headerNavConfig = parseHeaderNavModules(settings.HeaderNavModules)
      const headerNavSerialized = serializeHeaderNavModules(headerNavConfig)
      return (
        <HeaderNavigationSection
          config={headerNavConfig}
          initialSerialized={headerNavSerialized}
        />
      )
    },
  },
  {
    id: 'sidebar-modules',
    titleKey: 'Sidebar modules',
    build: (settings: SiteSettings) => {
      const sidebarConfig = parseSidebarModulesAdmin(
        settings.SidebarModulesAdmin
      )
      const sidebarSerialized = serializeSidebarModulesAdmin(sidebarConfig)
      return (
        <SidebarModulesSection
          config={sidebarConfig}
          initialSerialized={sidebarSerialized}
        />
      )
    },
  },
  {
    id: 'sidebar-colors',
    titleKey: 'Sidebar colors',
    build: (settings: SiteSettings) => {
      const config = parseSidebarNavColors(settings.SidebarNavColors)
      return (
        <SidebarColorsSection
          modules={parseSidebarModulesAdmin(settings.SidebarModulesAdmin)}
          config={config}
          initialSerialized={JSON.stringify(config)}
        />
      )
    },
  },
] as const

export type SiteSectionId = (typeof SITE_SECTIONS)[number]['id']

const siteRegistry = createSectionRegistry<SiteSectionId, SiteSettings>({
  sections: SITE_SECTIONS,
  defaultSection: 'system-info',
  basePath: '/system-settings/site',
  urlStyle: 'path',
})

export const SITE_SECTION_IDS = siteRegistry.sectionIds
export const SITE_DEFAULT_SECTION = siteRegistry.defaultSection
export const getSiteSectionNavItems = siteRegistry.getSectionNavItems
export const getSiteSectionContent = siteRegistry.getSectionContent
export const getSiteSectionMeta = siteRegistry.getSectionMeta
