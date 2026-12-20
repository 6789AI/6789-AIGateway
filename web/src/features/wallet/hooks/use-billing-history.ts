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
import i18next from 'i18next'
import { useState, useEffect, useCallback, useMemo, useReducer } from 'react'
import { toast } from 'sonner'

import { useIsAdmin } from '@/hooks/use-admin'
import { useDebounce } from '@/hooks/use-debounce'
import { formatQuota } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import {
  getUserBillingHistory,
  getAllBillingHistory,
  completeOrder,
  isApiSuccess,
} from '../api'
import type { TopupRecord } from '../types'

// ============================================================================
// Billing History Hook
// ============================================================================

interface UseBillingHistoryOptions {
  /** Initial page number */
  initialPage?: number
  /** Initial page size */
  initialPageSize?: number
}

export function useBillingHistory(options: UseBillingHistoryOptions = {}) {
  const { initialPage = 1, initialPageSize = 10 } = options
  const isAdmin = useIsAdmin()

  const [page, setPage] = useState(initialPage)
  const [pageSize, setPageSize] = useState(initialPageSize)
  const [keyword, setKeyword] = useState('')
  const debouncedKeyword = useDebounce(keyword)
  const [revision, refresh] = useReducer((value: number) => value + 1, 0)
  const [completing, setCompleting] = useState(false)
  const query = useMemo(
    () => ({ isAdmin, page, pageSize, keyword: debouncedKeyword, revision }),
    [isAdmin, page, pageSize, debouncedKeyword, revision]
  )
  const [history, setHistory] = useState<{
    query: typeof query
    records: TopupRecord[]
    total: number
  }>()
  const loading = keyword !== debouncedKeyword || query !== history?.query

  useEffect(() => {
    if (keyword !== query.keyword) return
    let cancelled = false
    const getHistory = query.isAdmin
      ? getAllBillingHistory
      : getUserBillingHistory
    void getHistory(query.page, query.pageSize, query.keyword)
      .then((response) => {
        if (cancelled) return
        if (!isApiSuccess(response) || !response.data) {
          handleServerError(
            response,
            i18next.t('Failed to load billing history')
          )
          setHistory({ query, records: [], total: 0 })
          return
        }
        setHistory({
          query,
          records: response.data.items || [],
          total: response.data.total || 0,
        })
      })
      .catch((error: unknown) => {
        if (cancelled) return
        handleServerError(error, i18next.t('Failed to load billing history'))
        setHistory({ query, records: [], total: 0 })
      })
    return () => {
      cancelled = true
    }
  }, [query, keyword])

  /**
   * Complete a pending order (admin only)
   */
  const handleCompleteOrder = useCallback(
    async (tradeNo: string, grantAffiliateRebate: boolean) => {
      if (!isAdmin) {
        toast.error(i18next.t('Admin access required'))
        return false
      }

      setCompleting(true)
      try {
        const response = await completeOrder({
          trade_no: tradeNo,
          grant_affiliate_rebate: grantAffiliateRebate,
        })
        if (isApiSuccess(response)) {
          if (!grantAffiliateRebate) {
            toast.success(
              i18next.t('Order completed without a referral rebate')
            )
          } else if (response.data?.affiliate_rebate_granted) {
            toast.success(
              i18next.t(
                'Order completed with a referral rebate of {{amount}}',
                {
                  amount: formatQuota(response.data.affiliate_rebate_quota),
                }
              )
            )
          } else {
            toast.success(
              i18next.t('Order completed; no referral rebate was applicable')
            )
          }
          // Refresh the list
          refresh()
          return true
        } else {
          handleServerError(response, i18next.t('Failed to complete order'))
          return false
        }
      } catch (error) {
        handleServerError(error, i18next.t('Failed to complete order'))
        return false
      } finally {
        setCompleting(false)
      }
    },
    [isAdmin, refresh]
  )

  /**
   * Change page
   */
  const handlePageChange = useCallback((newPage: number) => {
    setPage(newPage)
  }, [])

  /**
   * Change page size
   */
  const handlePageSizeChange = useCallback((newPageSize: number) => {
    setPageSize(newPageSize)
    setPage(1) // Reset to first page when changing page size
  }, [])

  /**
   * Search by keyword
   */
  const handleSearch = useCallback((newKeyword: string) => {
    setKeyword(newKeyword)
    setPage(1) // Reset to first page when searching
  }, [])

  return {
    records: loading ? [] : history.records,
    total: loading ? 0 : history.total,
    page,
    pageSize,
    keyword,
    loading,
    completing,
    isAdmin,
    handlePageChange,
    handlePageSizeChange,
    handleSearch,
    handleCompleteOrder,
    refresh,
  }
}
