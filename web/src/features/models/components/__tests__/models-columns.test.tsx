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
import assert from 'node:assert/strict'

import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { test } from 'vitest'

import type { Model, Vendor } from '../../types'
import { ModelsProvider } from '../models-provider'

const { renderToStaticMarkup } = await import('react-dom/server')
const { flexRender, getCoreRowModel, useReactTable } =
  await import('@tanstack/react-table')
const { useModelsColumns } = await import('../models-columns')
const i18n = createInstance()
await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })

const vendor: Vendor = {
  id: 1,
  name: 'Sand.ai',
  status: 1,
  created_time: 0,
  updated_time: 0,
}
const model: Model = {
  id: 1,
  model_name: 'MAGI-2',
  name_rule: 0,
  sync_official: 0,
  status: 1,
  created_time: 0,
  updated_time: 0,
}

function MetadataCells(props: { model: Model; vendor: Vendor }) {
  const columns = useModelsColumns([props.vendor])
  const table = useReactTable({
    columns,
    data: [props.model],
    getCoreRowModel: getCoreRowModel(),
  })
  return table
    .getRowModel()
    .rows[0].getAllCells()
    .filter((cell) => ['model_name', 'vendor_id'].includes(cell.column.id))
    .map((cell) => (
      <div key={cell.id}>
        {flexRender(cell.column.columnDef.cell, cell.getContext())}
      </div>
    ))
}

function renderCells(row: Model, provider = vendor) {
  return renderToStaticMarkup(
    <I18nextProvider i18n={i18n}>
      <ModelsProvider>
        <MetadataCells model={row} vendor={provider} />
      </ModelsProvider>
    </I18nextProvider>
  )
}

test('model metadata uses the model name or vendor alias when no icon is configured', () => {
  assert.match(renderCells(model), /<svg[^>]*aria-label="Sand\.ai"/)
  const cells = renderCells({
    ...model,
    model_name: 'local-alias',
    vendor_id: vendor.id,
  })
  assert.equal(cells.match(/<svg[^>]*aria-label="Sand\.ai"/g)?.length, 2)
})

test('model metadata respects manual vendor and model icons before guessing from MAGI-2', () => {
  const row = { ...model, vendor_id: vendor.id }
  const customVendor = { ...vendor, icon: 'Muse' }
  assert.doesNotMatch(
    renderCells(row, customVendor),
    /<svg[^>]*aria-label="Sand\.ai"/
  )
  const cells = renderCells({ ...row, icon: 'Sand.ai.Color' }, customVendor)
  assert.match(cells, /<svg[^>]*aria-label="Sand\.ai"/)
  assert.match(cells, /src="\/muse\.png"/)
})
