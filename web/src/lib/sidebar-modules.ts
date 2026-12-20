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
import * as z from 'zod'

import { isSafeHeaderNavHref, parseHeaderNavBoolean } from './nav-modules'

const SIDEBAR_LINK_SECTIONS = ['chat', 'console', 'personal', 'admin'] as const
export type SidebarLinkSection = (typeof SIDEBAR_LINK_SECTIONS)[number]
export const MAX_SIDEBAR_LINKS = 20
export const MAX_SIDEBAR_LABEL_LENGTH = 40

export function isSidebarLinkSection(
  section: string
): section is SidebarLinkSection {
  return SIDEBAR_LINK_SECTIONS.some((name) => name === section)
}

const sidebarLabelSchema = z
  .string()
  .trim()
  .max(MAX_SIDEBAR_LABEL_LENGTH, 'Maximum 40 characters.')

const sidebarLinkSchema = z.looseObject({
  key: z.string().regex(/^custom-[a-zA-Z0-9-]{1,64}$/),
  label: sidebarLabelSchema.min(1, 'Required'),
  href: z
    .string()
    .trim()
    .min(1, 'Required')
    .refine((href) => {
      if (/\p{Cc}/u.test(href) || !isSafeHeaderNavHref(href)) return false
      // URL() silently repairs an empty host or empty credentials.
      return (
        href.startsWith('/') || /^https?:\/\/[^/?#@]+(?:[/?#]|$)/i.test(href)
      )
    }, 'Invalid navigation URL.'),
  enabled: z.boolean(),
})

type SidebarCustomLinks = SidebarModulesAdminConfig['customLinks']

function parseSidebarCustomLinks(raw: unknown): SidebarCustomLinks {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return {}
  const links: SidebarCustomLinks = {}
  for (const [section, items] of Object.entries(raw)) {
    if (!isSidebarLinkSection(section) || !Array.isArray(items)) continue
    const seen = new Set<string>()
    for (const item of items.slice(0, MAX_SIDEBAR_LINKS)) {
      if (!item || typeof item !== 'object') continue
      const result = sidebarLinkSchema.safeParse({ enabled: true, ...item })
      if (!result.success || seen.has(result.data.key)) continue
      seen.add(result.data.key)
      links[section] ??= []
      links[section].push(result.data)
    }
  }
  return links
}

export const sidebarModulesSchema = z.object({
  // Keep unknown metadata apart from the switch values consumed by the UI.
  metadata: z.record(z.string(), z.unknown()).optional(),
  sections: z.record(z.string(), z.record(z.string(), z.boolean())),
  moduleLabels: z.partialRecord(
    z.enum(SIDEBAR_LINK_SECTIONS),
    z.record(z.string(), sidebarLabelSchema)
  ),
  customLinks: z.partialRecord(
    z.enum(SIDEBAR_LINK_SECTIONS),
    z.array(sidebarLinkSchema).max(MAX_SIDEBAR_LINKS)
  ),
})

export type SidebarModulesAdminConfig = z.infer<typeof sidebarModulesSchema>
type SidebarSections = SidebarModulesAdminConfig['sections']

const DEFAULT_SECTIONS: SidebarSections = {
  chat: {
    enabled: true,
    playground: true,
    chat: true,
  },
  console: {
    enabled: true,
    detail: true,
    token: true,
    log: true,
    troubleshooting: true,
    audit: true,
    midjourney: true,
    task: true,
  },
  personal: {
    enabled: true,
    topup: true,
    redemptionTopup: true,
    personal: true,
    security: true,
  },
  admin: {
    enabled: true,
    channel: true,
    models: true,
    redemption: true,
    user: true,
    setting: true,
    subscription: true,
  },
}

export const SIDEBAR_MODULES_DEFAULT: SidebarModulesAdminConfig = {
  sections: DEFAULT_SECTIONS,
  moduleLabels: {},
  customLinks: {},
}

// Overview shares the dashboard switch. System Info is gated by role only.
// Keep their display names independent of the visibility configuration.
function normalizeSidebarLabels(
  raw: unknown
): SidebarModulesAdminConfig['moduleLabels'] {
  const labels: SidebarModulesAdminConfig['moduleLabels'] = {}
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return labels
  for (const [section, entries] of Object.entries(raw)) {
    if (
      !isSidebarLinkSection(section) ||
      !entries ||
      typeof entries !== 'object' ||
      Array.isArray(entries)
    ) {
      continue
    }
    for (const [key, value] of Object.entries(entries)) {
      const known =
        key === 'title' ||
        (section === 'console' && key === 'overview') ||
        (section === 'admin' && key === 'systemInfo') ||
        (key !== 'enabled' && Object.hasOwn(DEFAULT_SECTIONS[section], key))
      if (!known) continue
      const label = sidebarLabelSchema.safeParse(value)
      if (!label.success || !label.data) continue
      labels[section] ??= {}
      labels[section][key] = label.data
    }
  }
  return labels
}

export function parseSidebarModulesAdmin(
  value: string | null | undefined
): SidebarModulesAdminConfig {
  const sections: SidebarSections = structuredClone(DEFAULT_SECTIONS)
  if (typeof value !== 'string' || !value.trim()) {
    return { sections, moduleLabels: {}, customLinks: {} }
  }

  try {
    const parsed = JSON.parse(value) as Record<string, unknown>
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return { sections, moduleLabels: {}, customLinks: {} }
    }
    const metadata: Record<string, unknown> = {}
    for (const [key, raw] of Object.entries(parsed)) {
      if (
        key === 'customLinks' ||
        key === 'moduleLabels' ||
        Object.hasOwn(Object.prototype, key)
      ) {
        continue
      }
      const known = Object.hasOwn(sections, key)
      if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
        if (!known) metadata[key] = raw
        continue
      }
      if (
        !known &&
        typeof (raw as Record<string, unknown>).enabled !== 'boolean'
      ) {
        metadata[key] = raw
        continue
      }
      const section = known ? sections[key] : { enabled: true }
      const extras: Record<string, unknown> = {}
      for (const [module, flag] of Object.entries(raw)) {
        if (Object.hasOwn(Object.prototype, module)) continue
        if (!Object.hasOwn(section, module) && typeof flag !== 'boolean') {
          extras[module] = flag
          continue
        }
        section[module] = parseHeaderNavBoolean(flag, section[module] ?? true)
      }
      if (Object.keys(extras).length) metadata[key] = extras
      sections[key] = section
    }
    return {
      ...(Object.keys(metadata).length && { metadata }),
      sections,
      moduleLabels: normalizeSidebarLabels(parsed.moduleLabels),
      customLinks: parseSidebarCustomLinks(parsed.customLinks),
    }
  } catch {
    return { sections, moduleLabels: {}, customLinks: {} }
  }
}

export function serializeSidebarModulesAdmin(
  config: SidebarModulesAdminConfig
): string {
  const links = Object.entries(config.customLinks).filter(
    ([, items]) => items.length
  )
  const moduleLabels = normalizeSidebarLabels(config.moduleLabels)
  const settings = { ...config.metadata }
  for (const [key, flags] of Object.entries(config.sections)) {
    const extra = settings[key]
    settings[key] =
      extra && typeof extra === 'object' ? { ...extra, ...flags } : flags
  }
  return JSON.stringify({
    ...settings,
    ...(Object.keys(moduleLabels).length && { moduleLabels }),
    ...(links.length && { customLinks: Object.fromEntries(links) }),
  })
}
