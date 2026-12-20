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
import { useEffect, useReducer, useState } from 'react'

import { api } from '@/lib/api'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

// Keep the last successful snapshot on screen if a refresh fails. The
// maintenance page must remain usable even when a diagnostics endpoint fails.
export function usePerformanceData<T>(resource: 'stats' | 'logs') {
  const [snapshot, setSnapshot] = useState<T | null>(null)
  const [revision, refresh] = useReducer((value: number) => value + 1, 0)
  useEffect(() => {
    let active = true
    api
      .get<{ success: boolean; data: T }>(`/api/performance/${resource}`)
      .then(({ data }) => {
        if (active) setSnapshot(requireServerSuccess(data).data)
      })
      .catch((error) => {
        if (active) handleServerError(error)
      })
    return () => {
      active = false
    }
  }, [resource, revision])
  return [snapshot, refresh] as const
}
