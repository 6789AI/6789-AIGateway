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
import { TROUBLESHOOTING_ENTRIES } from './catalog'

const MARKED_HTTP_STATUS =
  /\b(?:http(?:\/\d+(?:\.\d+)?)?(?:\s+status(?:[ _-]?code)?)?|(?:status|error)(?:[ _-]?code)?)["']?\s*[:=]?\s*["']?(\d{3})\b/gi
const UNSEGMENTED_TITLE =
  /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}]/u

function normalize(value: string) {
  return value
    .normalize('NFKC')
    .toLowerCase()
    .replaceAll(/[^\p{L}\p{M}\p{N}]+/gu, ' ')
    .trim()
}

export function isHttpCode(id: string) {
  return /^\d{3}$/.test(id)
}

export function searchTroubleshooting(
  query: string,
  translate: (key: string) => string
) {
  const source = query.normalize('NFKC')
  const normalizedQuery = normalize(source)
  if (!normalizedQuery) return TROUBLESHOOTING_ENTRIES

  const paddedQuery = ` ${normalizedQuery} `
  const gatewayMatches = TROUBLESHOOTING_ENTRIES.filter(
    ({ id }) => !isHttpCode(id) && paddedQuery.includes(` ${normalize(id)} `)
  )
  if (gatewayMatches.length > 0) return gatewayMatches

  const errorCodes = new Set(
    source.toLowerCase().match(/\b[a-z0-9]+(?:_[a-z0-9]+)+\b/g)
  )
  const aliasMatches = TROUBLESHOOTING_ENTRIES.filter(({ keywords }) =>
    keywords?.some((keyword) => errorCodes.has(keyword))
  )
  if (aliasMatches.length > 0) return aliasMatches

  // Prefer labeled status codes over unrelated numbers in the pasted message.
  const queryWords = normalizedQuery.split(' ')
  const isStatusList = queryWords.every(isHttpCode)
  const statusCodes = isStatusList
    ? queryWords
    : Array.from(source.matchAll(MARKED_HTTP_STATUS), (match) => match[1])
  const statusMatches = [...new Set(statusCodes)].flatMap((code) => {
    const entry = TROUBLESHOOTING_ENTRIES.find(({ id }) => id === code)
    return entry ? [entry] : []
  })
  if (isStatusList || statusMatches.length > 0) return statusMatches

  return TROUBLESHOOTING_ENTRIES.filter((entry) => {
    const aliases = [entry.title, ...(entry.keywords ?? [])].map(normalize)
    if (
      aliases.some(
        (alias) => alias.includes(' ') && paddedQuery.includes(` ${alias} `)
      )
    ) {
      return true
    }

    const messages = [entry.title, entry.cause, ...entry.steps]
    const translatedMessages = messages.map((message) => translate(message))
    const translatedTitle = normalize(translatedMessages[0])
    if (translatedTitle && translatedTitle !== aliases[0]) {
      const includesTitle = UNSEGMENTED_TITLE.test(translatedTitle)
        ? normalizedQuery.includes(translatedTitle)
        : paddedQuery.includes(` ${translatedTitle} `)
      if (includesTitle) return true
    }
    const searchable = normalize(
      [entry.id, ...aliases, ...messages, ...translatedMessages].join(' ')
    )
    return queryWords.every((word) => searchable.includes(word))
  })
}
