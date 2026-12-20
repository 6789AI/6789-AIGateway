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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { RenameDeploymentDialog } from '../rename-deployment-dialog'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it('discards an unsaved deployment name when the dialog closes or the current name changes', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { available: true } },
  })
  const user = userEvent.setup()
  const client = new QueryClient()
  const props = {
    open: true,
    onOpenChange: vi.fn(),
    deploymentId: 1,
    currentName: 'inference',
  }
  const { rerender } = render(<RenameDeploymentDialog {...props} />, {
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  })
  const input = await screen.findByRole('textbox')
  await user.clear(input)
  await user.type(input, 'draft')
  expect(input).toHaveValue('draft')

  rerender(<RenameDeploymentDialog {...props} open={false} />)
  rerender(<RenameDeploymentDialog {...props} />)
  const reopened = await screen.findByRole('textbox')
  expect(reopened).toHaveValue('inference')

  await user.clear(reopened)
  rerender(<RenameDeploymentDialog {...props} currentName='inference-v2' />)
  expect(screen.getByRole('textbox')).toHaveValue('inference-v2')
  client.clear()
})
