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

import { FAQSection } from '../faq-section'

const save = vi.fn().mockResolvedValue(undefined)
vi.mock('../../hooks/use-update-option', () => ({
  useUpdateOption: () => ({ mutateAsync: save, isPending: false }),
}))

test('FAQ edits survive a visibility change and refresh when the saved list changes', async () => {
  const user = userEvent.setup()
  const first = { question: 'Legacy question', answer: 'Original answer' }
  const data = JSON.stringify([first])
  const { rerender } = render(<FAQSection enabled data={data} />)
  await user.click(screen.getByRole('button', { name: 'Add FAQ' }))
  await user.type(screen.getByRole('textbox', { name: 'Question' }), 'Draft')
  await user.type(screen.getByRole('textbox', { name: 'Answer' }), 'New answer')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  await screen.findByText('Draft')

  rerender(<FAQSection enabled={false} data={data} />)
  expect(screen.getByRole('switch')).not.toBeChecked()
  await user.click(screen.getByRole('button', { name: 'Save Settings' }))
  const [option] = save.mock.calls[0]
  expect(option.key).toBe('console_setting.faq')
  expect(JSON.parse(option.value)).toEqual([
    { ...first, id: 1 },
    { id: 2, question: 'Draft', answer: 'New answer' },
  ])

  rerender(
    <FAQSection
      enabled
      data={JSON.stringify([{ ...first, answer: 'Revised answer' }])}
    />
  )
  expect(screen.getByRole('switch')).toBeChecked()
  expect(screen.getByText('Revised answer')).toBeVisible()
  expect(screen.queryByText('Draft')).not.toBeInTheDocument()
})
