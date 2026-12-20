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
  DEFAULT_HEADER_NAV_LINKS,
  parseHeaderNavModules as parseModules,
  type HeaderNavModules,
  type HeaderNavLinkConfig,
} from '@/lib/nav-modules'

export {
  parseSidebarModulesAdmin,
  serializeSidebarModulesAdmin,
} from '@/lib/sidebar-modules'

export type HeaderNavModulesConfig = HeaderNavModules & {
  links: HeaderNavLinkConfig[]
}

export function parseHeaderNavModules(
  value: string | null | undefined
): HeaderNavModulesConfig {
  const modules = parseModules(value)
  return { ...modules, links: modules.links ?? DEFAULT_HEADER_NAV_LINKS }
}

export const HEADER_NAV_DEFAULT = parseHeaderNavModules(null)

export function serializeHeaderNavModules(
  config: HeaderNavModulesConfig
): string {
  return JSON.stringify(config)
}
