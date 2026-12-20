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
  ArrowUpRight01Icon,
  Cancel01Icon,
  Search01Icon,
} from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import { useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader } from '@/components/ui/card'
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from '@/components/ui/empty'
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from '@/components/ui/input-group'

import { isHttpCode, searchTroubleshooting } from './search'

export function TroubleshootingPage() {
  const { t } = useTranslation()
  const [query, setQuery] = useState('')
  const [selectedId, setSelectedId] = useState<string>()
  const searchRef = useRef<HTMLInputElement>(null)
  const lookupTitleId = useId()
  const detailId = useId()
  const detailTitleId = useId()
  const entries = searchTroubleshooting(query, t)
  const selected = entries.find(({ id }) => id === selectedId) ?? entries[0]
  const searchLabel = t('Search by status code or error message')

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Troubleshooting')}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='grid max-w-6xl gap-5 py-2 sm:py-3'>
          <InputGroup className='bg-background h-11 max-w-2xl'>
            <InputGroupInput
              ref={searchRef}
              aria-label={searchLabel}
              autoComplete='off'
              onChange={(event) => setQuery(event.target.value)}
              placeholder={searchLabel}
              type='search'
              value={query}
              className='[&::-webkit-search-cancel-button]:appearance-none'
            />
            <InputGroupAddon>
              <HugeiconsIcon aria-hidden='true' icon={Search01Icon} />
            </InputGroupAddon>
            {query && (
              <InputGroupAddon align='inline-end'>
                <InputGroupButton
                  aria-label={t('Clear search')}
                  size='icon-xs'
                  onClick={() => {
                    setQuery('')
                    searchRef.current?.focus()
                  }}
                >
                  <HugeiconsIcon aria-hidden='true' icon={Cancel01Icon} />
                </InputGroupButton>
              </InputGroupAddon>
            )}
          </InputGroup>

          {selected ? (
            <div className='grid min-w-0 items-start gap-4 md:grid-cols-[15.5rem_minmax(0,1fr)] lg:grid-cols-[18rem_minmax(0,1fr)]'>
              <div
                className='bg-muted/35 border-border/70 overflow-hidden rounded-xl border'
                aria-labelledby={lookupTitleId}
                role='region'
              >
                <h3
                  className='text-muted-foreground px-3.5 pt-3.5 pb-1.5 text-sm font-medium'
                  id={lookupTitleId}
                >
                  {t('Quick lookup')}
                </h3>
                <ul className='max-h-44 space-y-1 overflow-y-auto p-2 md:max-h-[min(65svh,39rem)]'>
                  {entries.map((entry) => (
                    <li key={entry.id}>
                      <Button
                        aria-controls={detailId}
                        aria-pressed={selected.id === entry.id}
                        className='aria-pressed:border-primary/20 aria-pressed:bg-primary/10 h-auto min-h-9 w-full justify-start px-2.5 py-2 text-start whitespace-normal aria-pressed:font-semibold'
                        onClick={() => setSelectedId(entry.id)}
                        type='button'
                        variant='ghost'
                      >
                        {isHttpCode(entry.id) && (
                          <span className='shrink-0 font-mono text-xs tabular-nums'>
                            {entry.id}
                          </span>
                        )}
                        <span>{t(entry.title)}</span>
                      </Button>
                    </li>
                  ))}
                </ul>
              </div>

              <Card aria-labelledby={detailTitleId} id={detailId} role='region'>
                <CardHeader className='gap-3 border-b px-5 sm:px-6'>
                  <Badge
                    className='h-auto max-w-full font-mono leading-relaxed break-all whitespace-normal'
                    variant='secondary'
                  >
                    {selected.id}
                  </Badge>
                  <h3 className='text-xl font-semibold' id={detailTitleId}>
                    {t(selected.title)}
                  </h3>
                </CardHeader>
                <CardContent className='space-y-5 px-5 pt-1 pb-1 sm:px-6'>
                  <section className='space-y-1.5'>
                    <h4 className='font-medium'>{t('Common causes')}</h4>
                    <p className='text-muted-foreground text-sm/relaxed'>
                      {t(selected.cause)}
                    </p>
                  </section>
                  <section className='space-y-1.5'>
                    <h4 className='font-medium'>{t('What to check')}</h4>
                    <ul className='text-muted-foreground list-disc space-y-1 ps-5 text-sm/relaxed'>
                      {selected.steps.map((step) => (
                        <li key={step}>{t(step)}</li>
                      ))}
                    </ul>
                  </section>
                  {selected.sourceUrl && (
                    <Button
                      className='-ms-2.5'
                      render={
                        <a
                          href={selected.sourceUrl}
                          rel='noreferrer'
                          target='_blank'
                        />
                      }
                      variant='link'
                    >
                      {t('Error documentation')}
                      <HugeiconsIcon
                        aria-hidden='true'
                        data-icon='inline-end'
                        icon={ArrowUpRight01Icon}
                      />
                    </Button>
                  )}
                </CardContent>
              </Card>
            </div>
          ) : (
            <Empty className='min-h-48 border' role='status'>
              <EmptyHeader>
                <EmptyMedia variant='icon'>
                  <HugeiconsIcon aria-hidden='true' icon={Search01Icon} />
                </EmptyMedia>
                <EmptyTitle>{t('No matching errors')}</EmptyTitle>
                <EmptyDescription>
                  {t(
                    'Try a status code such as 429 or a keyword such as timeout.'
                  )}
                </EmptyDescription>
              </EmptyHeader>
            </Empty>
          )}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
