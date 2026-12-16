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
import { ExternalLink, Link2 } from 'lucide-react'
import { useMemo } from 'react'

import { normalizeHref } from '@/components/layout/lib/url-utils'
import type { NavGroup, NavItem, NavLink } from '@/components/layout/types'
import { useStatus } from '@/hooks/use-status'
import { resolveLegacyRoute } from '@/lib/legacy-route'
import { ROLE } from '@/lib/roles'
import {
  isSidebarLinkSection,
  parseSidebarModulesAdmin,
  type SidebarModulesAdminConfig,
} from '@/lib/sidebar-modules'
import { useAuthStore } from '@/stores/auth-store'

import { getSidebarModuleRoute } from './sidebar-module-routes'

type SidebarSections = SidebarModulesAdminConfig['sections']
type SidebarModulesUserConfig = SidebarSections | null

/**
 * Parse user-level sidebar_modules. Returns null when the value is empty,
 * invalid, or otherwise unusable — the caller treats null as "do not narrow",
 * so legacy users with an empty sidebar_modules field keep the full admin view.
 */
function parseUserSidebarConfig(
  value: string | null | undefined
): SidebarModulesUserConfig {
  if (!value || value.trim() === '') {
    return null
  }
  try {
    const parsed = JSON.parse(value) as SidebarSections
    if (!parsed || typeof parsed !== 'object') return null
    return parsed
  } catch {
    return null
  }
}

/**
 * Check if a module is enabled. Admin config is the first (authoritative)
 * layer: if admin disables a section/module it is always hidden. User config
 * is a second narrower layer: it can only further hide what admin allowed.
 * A null user config means "do not narrow" (legacy/empty users).
 */
function isModuleEnabled(
  url: string,
  adminConfig: SidebarSections,
  userConfig: SidebarModulesUserConfig
): boolean {
  const mapping = getSidebarModuleRoute(url)
  if (!mapping) {
    // No mapping config, default to visible (e.g. system settings and new features)
    return true
  }

  const { section, module } = mapping
  const adminSection = adminConfig[section]
  const adminAllowed = Boolean(
    adminSection && adminSection.enabled && adminSection[module] === true
  )
  if (!adminAllowed) return false

  if (!userConfig) return true

  const userSection = userConfig[section]
  if (!userSection) return true
  if (userSection.enabled === false) return false
  return userSection[module] !== false
}

function getModuleLabel(
  url: string,
  labels: SidebarModulesAdminConfig['moduleLabels']
): string | undefined {
  // Overview shares the dashboard switch, and System Info only has a role gate.
  if (url === '/dashboard/overview') return labels.console?.overview
  if (url === '/system-info') return labels.admin?.systemInfo
  const route = getSidebarModuleRoute(url)
  if (!route || !isSidebarLinkSection(route.section)) return undefined
  return labels[route.section]?.[route.module]
}

export function getSidebarSection(group: NavGroup) {
  const section = group.id === 'general' ? 'console' : group.id
  return section && isSidebarLinkSection(section) ? section : undefined
}

export function getSidebarItemDisplay(
  item: NavItem,
  config: SidebarModulesAdminConfig,
  userConfig: SidebarModulesUserConfig = null
) {
  const path = item.type === 'chat-presets' ? '/chat' : item.url
  if (!path) return { title: item.title, visible: true }

  const urls = (item.configUrls ?? [path]).filter((url): url is string => !!url)
  const visible = urls.filter((url) =>
    isModuleEnabled(url, config.sections, userConfig)
  )
  // Shared entries prefer the first enabled label. The color editor also
  // needs a name when all the routes for an entry are hidden.
  const title = (visible.length ? visible : urls)
    .map((url) => getModuleLabel(url, config.moduleLabels))
    .find(Boolean)
  return { title: title ?? item.title, visible: visible.length > 0 }
}

function resolveNavGroup(
  group: NavGroup,
  config: SidebarModulesAdminConfig,
  userConfig: SidebarModulesUserConfig
): NavGroup {
  const { sections: adminConfig, customLinks, moduleLabels } = config
  const items: NavItem[] = []
  for (const item of group.items) {
    if (item.items) {
      const subItems = item.items.filter((subItem) =>
        isModuleEnabled(subItem.url as string, adminConfig, userConfig)
      )
      if (subItems.length) items.push({ ...item, items: subItems })
      continue
    }

    const { title, visible } = getSidebarItemDisplay(item, config, userConfig)
    if (!visible) continue
    items.push(title === item.title ? item : { ...item, title })
  }

  const section = getSidebarSection(group)
  if (!section) return { ...group, items }
  const customTitle = moduleLabels[section]?.title
  const result = {
    ...group,
    title: customTitle ?? group.title,
    hasCustomTitle: Boolean(customTitle),
    items,
  }
  const preferences = userConfig?.[section]
  if (!adminConfig[section]?.enabled || preferences?.enabled === false) {
    return result
  }

  for (const link of customLinks[section] ?? []) {
    if (!link.enabled || preferences?.[link.key] === false) continue

    const item: NavLink = {
      customLinkKey: link.key,
      title: link.label,
      url: link.href,
      icon: Link2,
    }
    const sitePath = link.href.startsWith('/')
    const destination = new URL(link.href, 'https://sidebar.invalid')
    if (
      sitePath ||
      (typeof window !== 'undefined' &&
        destination.origin === window.location.origin)
    ) {
      // Pasted URLs to this site inherit the same rules as relative paths.
      const legacyHref = resolveLegacyRoute(link.href)
      const path = normalizeHref(
        legacyHref
          ? new URL(legacyHref, destination).pathname
          : destination.pathname
      ).toLowerCase()
      const base = `/${path.split('/')[1]}`
      const target = getSidebarModuleRoute(path) ? path : base
      if (!isModuleEnabled(target, adminConfig, userConfig)) continue
      if (base === '/system-info' || base === '/system-settings') {
        item.requiredRole = ROLE.SUPER_ADMIN
      } else if (getSidebarModuleRoute(target)?.section === 'admin') {
        item.requiredRole = ROLE.ADMIN
      }
    }
    if (!sitePath) {
      item.externalUrl = link.href
      item.icon = ExternalLink
    }
    items.push(item)
  }

  return result
}

/**
 * Read the shared admin × user sidebar_modules config.
 *
 * Two layers, AND-combined:
 *   1. Admin (status.SidebarModulesAdmin) — authoritative, falls back to
 *      built-in defaults when empty/invalid. Disabling here hides the
 *      item for everyone regardless of user preference.
 *   2. User (auth.user.sidebar_modules) — narrower overlay, null sentinel
 *      means "don't narrow". A section/module is only hidden if the user
 *      explicitly set it to false; undefined fields default to visible so
 *      legacy users with empty sidebar_modules keep the full admin view.
 *      The overlay is also skipped entirely when the backend tells us the
 *      user cannot configure sidebar_settings (e.g. root accounts), so a
 *      stale historical value cannot lock them out of entries they have no
 *      UI to restore.
 */
function useSidebarSettings() {
  const { status } = useStatus()
  const preferences = useAuthStore(({ auth }) =>
    auth.user?.permissions?.sidebar_settings === false
      ? null
      : auth.user?.sidebar_modules
  )

  const adminConfig = useMemo(
    () =>
      parseSidebarModulesAdmin(
        status?.SidebarModulesAdmin as string | null | undefined
      ),
    [status?.SidebarModulesAdmin]
  )

  const userConfig = useMemo(
    () => parseUserSidebarConfig(preferences),
    [preferences]
  )
  return { adminConfig, userConfig }
}

export function useSidebarConfig(navGroups: NavGroup[]): NavGroup[] {
  const { adminConfig, userConfig } = useSidebarSettings()
  return useMemo(
    () =>
      navGroups
        .map((group) => resolveNavGroup(group, adminConfig, userConfig))
        .filter((group) => group.items.length > 0), // Only show navigation groups with visible items
    [navGroups, adminConfig, userConfig]
  )
}

/**
 * Check whether a single route is visible under the current sidebar_modules
 * config. Used by entries living outside the sidebar (e.g. the profile
 * dropdown's wallet link) so they honour the same "wallet display" toggle.
 */
export function useIsSidebarModuleVisible(url: string): boolean {
  const { adminConfig, userConfig } = useSidebarSettings()
  return isModuleEnabled(url, adminConfig.sections, userConfig)
}
