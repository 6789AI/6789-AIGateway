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
  createTable,
  type RowData,
  type TableOptions,
  type TableState,
} from '@tanstack/react-table'
import { useState } from 'react'

// Drive the core table with React state. Controlled slices always take
// precedence, while pagination, selection and filters can also be internal.
export function useTableInstance<TData extends RowData>(
  options: TableOptions<TData>
) {
  const [table] = useState(() =>
    createTable<TData>({
      renderFallbackValue: null,
      ...options,
      state: options.state ?? {},
      onStateChange: () => {},
    })
  )
  const [state, setState] = useState<TableState>(table.initialState)
  // Keep the instance (and its row caches) stable when options change.
  table.setOptions((previous) => ({
    ...previous,
    ...options,
    state: { ...state, ...options.state },
    onStateChange: (update) => {
      setState(update)
      options.onStateChange?.(update)
    },
  }))
  return table
}
