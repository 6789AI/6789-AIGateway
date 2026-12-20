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
import { normalizeHref } from '@/components/layout/lib/url-utils'
import { resolveLegacyRoute } from '@/lib/legacy-route'
import { ROLE } from '@/lib/roles'

export type SidebarModuleRoute = {
  section: string
  module: string
}

const sidebarModuleRoutes: Record<string, SidebarModuleRoute> = {
  '/chat': { section: 'chat', module: 'chat' },
  '/playground': { section: 'chat', module: 'playground' },
  '/dashboard': { section: 'console', module: 'detail' },
  '/dashboard/overview': { section: 'console', module: 'detail' },
  '/dashboard/models': { section: 'console', module: 'detail' },
  '/dashboard/users': { section: 'console', module: 'detail' },
  '/keys': { section: 'console', module: 'token' },
  '/usage-logs': { section: 'console', module: 'log' },
  '/usage-logs/audit': { section: 'console', module: 'audit' },
  '/usage-logs/common': { section: 'console', module: 'log' },
  '/troubleshooting': { section: 'console', module: 'troubleshooting' },
  '/usage-logs/drawing': { section: 'console', module: 'midjourney' },
  '/usage-logs/task': { section: 'console', module: 'task' },
  '/security': { section: 'personal', module: 'security' },
  '/wallet': { section: 'personal', module: 'topup' },
  '/redemption-topup': {
    section: 'personal',
    module: 'redemptionTopup',
  },
  '/profile': { section: 'personal', module: 'personal' },
  '/channels': { section: 'admin', module: 'channel' },
  '/models': { section: 'admin', module: 'models' },
  '/models/metadata': { section: 'admin', module: 'models' },
  '/models/deployments': { section: 'admin', module: 'models' },
  '/users': { section: 'admin', module: 'user' },
  '/redemption-codes': { section: 'admin', module: 'redemption' },
  '/subscriptions': { section: 'admin', module: 'subscription' },
  '/system-settings': { section: 'admin', module: 'setting' },
  '/system-settings/site': { section: 'admin', module: 'setting' },
}

export function getSidebarModuleRoute(
  url: string
): SidebarModuleRoute | undefined {
  return sidebarModuleRoutes[url]
}

// Same-origin custom links must respect the role and visibility rules of
// their destination, including old console routes and nested pages.
export function localNavigationTarget(href: string) {
  const destination = new URL(href, 'https://sidebar.invalid')
  if (
    !href.startsWith('/') &&
    (typeof window === 'undefined' ||
      destination.origin !== window.location.origin)
  ) {
    return null
  }
  const legacy = resolveLegacyRoute(href)
  const path = normalizeHref(
    legacy ? new URL(legacy, destination).pathname : destination.pathname
  ).toLowerCase()
  const base = `/${path.split('/')[1]}`
  const target = getSidebarModuleRoute(path) ? path : base
  if (
    [
      '/system-info',
      '/system-settings',
      '/task-plugins',
      '/request-processing',
    ].includes(base)
  ) {
    return { target, requiredRole: ROLE.SUPER_ADMIN }
  }
  if (getSidebarModuleRoute(target)?.section === 'admin') {
    return { target, requiredRole: ROLE.ADMIN }
  }
  return { target, requiredRole: undefined }
}
