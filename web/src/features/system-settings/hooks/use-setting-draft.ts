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
import { useState } from 'react'

// An unrelated settings refresh must not discard local edits. Reset only
// when the saved value itself changes, before rendering the form fields.
export function useSettingDraft<Source, Draft>(
  source: Source,
  initial: (value: Source) => Draft
) {
  const [previous, setPrevious] = useState(source)
  const [draft, setDraft] = useState(() => initial(source))
  if (!Object.is(source, previous)) {
    setPrevious(source)
    setDraft(initial(source))
  }
  return [draft, setDraft] as const
}
