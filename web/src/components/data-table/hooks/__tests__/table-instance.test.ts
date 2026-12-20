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
  getCoreRowModel,
  getFilteredRowModel,
  getSortedRowModel,
} from '@tanstack/react-table'
import { act, renderHook } from '@testing-library/react'
import { expect, it, vi } from 'vitest'

import { useTableInstance } from '../use-table-instance'

it('preserves selection and sorting when a parent changes the filter', () => {
  const data = [{ name: 'beta' }, { name: 'gamma' }, { name: 'alpha' }]
  const onStateChange = vi.fn()
  const { result, rerender } = renderHook(
    (filter: string) =>
      useTableInstance({
        data,
        columns: [{ accessorKey: 'name' }],
        state: { columnFilters: filter ? [{ id: 'name', value: filter }] : [] },
        getCoreRowModel: getCoreRowModel(),
        getFilteredRowModel: getFilteredRowModel(),
        getSortedRowModel: getSortedRowModel(),
        getRowId: (row) => row.name,
        onStateChange,
      }),
    { initialProps: '' }
  )
  act(() => {
    result.current.getColumn('name')?.toggleSorting(false)
    result.current.getRow('beta').toggleSelected(true)
  })
  expect(onStateChange).toHaveBeenCalled()
  expect(result.current.getRowModel().rows.map((row) => row.id)).toEqual([
    'alpha',
    'beta',
    'gamma',
  ])
  rerender('am')
  expect(result.current.getRowModel().rows.map((row) => row.id)).toEqual([
    'gamma',
  ])
  expect(result.current.getFilteredSelectedRowModel().rows).toHaveLength(0)
  rerender('')
  expect(result.current.getRowModel().rows.map((row) => row.id)).toEqual([
    'alpha',
    'beta',
    'gamma',
  ])
  expect(
    result.current.getFilteredSelectedRowModel().rows.map((row) => row.id)
  ).toEqual(['beta'])
})
