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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { ServerLogFiles } from '../server-log-files'

vi.mock('@/lib/api', () => ({ api: { get: vi.fn(), delete: vi.fn() } }))

test('refreshes log file usage after confirmed cleanup', async () => {
  const user = userEvent.setup()
  const before = {
    enabled: true,
    log_dir: '/logs',
    file_count: 12,
    total_size: 2048,
  }
  const after = { ...before, file_count: 10, total_size: 1024 }
  vi.mocked(api.get)
    .mockResolvedValueOnce({ data: { success: true, data: before } })
    .mockResolvedValueOnce({ data: { success: true, data: after } })
  vi.mocked(api.delete).mockResolvedValue({
    data: { success: true, data: { deleted_count: 2, freed_bytes: 1024 } },
  })

  render(<ServerLogFiles />)
  expect(await screen.findByText('2 KB')).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Clean Up Log Files' }))
  expect(api.delete).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: 'Confirm Cleanup' }))
  expect(api.delete).toHaveBeenCalledWith(
    '/api/performance/logs?mode=by_count&value=10'
  )
  expect(await screen.findByText('1 KB')).toBeVisible()
  expect(screen.queryByText('2 KB')).not.toBeInTheDocument()
})
