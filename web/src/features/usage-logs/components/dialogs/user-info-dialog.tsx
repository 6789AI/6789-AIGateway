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
import { Loader2 } from 'lucide-react'
import { type ReactNode, useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Label } from '@/components/ui/label'
import { formatCompactNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { formatWalletQuota } from '@/lib/wallet-quota'

import { getUserInfo } from '../../api'
import type { UserInfo } from '../../types'

interface UserInfoDialogProps {
  userId: number | null
  open: boolean
  onOpenChange: (open: boolean) => void
}

function InfoItem({ label, value }: { label: string; value: string | number }) {
  return (
    <div className='space-y-1.5'>
      <Label className='text-muted-foreground text-xs'>{label}</Label>
      <div className='text-sm font-semibold break-all'>{value}</div>
    </div>
  )
}

export function UserInfoDialog({
  userId,
  open,
  onOpenChange,
}: UserInfoDialogProps) {
  const { t, i18n } = useTranslation()
  const language = i18n.resolvedLanguage || i18n.language
  const [userInfo, setUserInfo] = useState<UserInfo | null>(null)
  const [isLoading, setIsLoading] = useState(false)
  const requestSequenceRef = useRef(0)

  const fetchUserInfo = useCallback(
    async (id: number) => {
      const requestSequence = ++requestSequenceRef.current
      setIsLoading(true)
      setUserInfo(null)
      try {
        const result = await getUserInfo(id)
        if (requestSequence !== requestSequenceRef.current) {
          return
        }
        if (result.success) {
          setUserInfo(result.data || null)
        } else {
          handleServerError(result, t('Failed to fetch user information'))
        }
      } catch (error) {
        handleServerError(error, t('Failed to fetch user information'))
      } finally {
        if (requestSequence === requestSequenceRef.current) {
          setIsLoading(false)
        }
      }
    },
    [t]
  )

  useEffect(() => {
    if (open && userId) {
      const scheduledSequence = ++requestSequenceRef.current
      queueMicrotask(() => {
        if (scheduledSequence === requestSequenceRef.current) {
          void fetchUserInfo(userId)
        }
      })
      return
    }

    requestSequenceRef.current += 1
  }, [open, userId, fetchUserInfo])

  let dialogContent: ReactNode
  if (isLoading) {
    dialogContent = (
      <div className='flex items-center justify-center py-8'>
        <Loader2 className='text-muted-foreground size-6 animate-spin' />
      </div>
    )
  } else if (userInfo) {
    dialogContent = (
      <div className='space-y-4 py-4'>
        {/* Basic Info */}
        <div className='grid grid-cols-2 gap-4'>
          <InfoItem label={t('Username')} value={userInfo.username} />
          {userInfo.display_name && (
            <InfoItem label={t('Display Name')} value={userInfo.display_name} />
          )}
        </div>

        {/* Balance Info */}
        <div className='grid grid-cols-2 gap-4'>
          <InfoItem
            label={t('Balance')}
            value={formatWalletQuota(userInfo.quota, userInfo.quota_exact, {
              language,
            })}
          />
          <InfoItem
            label={t('Used Quota')}
            value={formatWalletQuota(
              userInfo.used_quota,
              userInfo.used_quota_exact,
              { language }
            )}
          />
        </div>

        {/* Promotion usage */}
        {userInfo.free_usage_limit !== undefined && (
          <div className='grid grid-cols-2 gap-4'>
            <InfoItem
              label={t('Free Usage Remaining')}
              value={formatCompactNumber(userInfo.free_usage_remaining ?? 0)}
            />
            <InfoItem
              label={t('Free Usage Limit')}
              value={formatCompactNumber(userInfo.free_usage_limit)}
            />
            <InfoItem
              label={t('Free Usage Used')}
              value={formatCompactNumber(userInfo.free_usage_used ?? 0)}
            />
          </div>
        )}

        {/* Statistics */}
        <div className='grid grid-cols-2 gap-4'>
          <InfoItem
            label={t('Request Count')}
            value={formatCompactNumber(userInfo.request_count)}
          />
          {userInfo.group && (
            <InfoItem label={t('User Group')} value={userInfo.group} />
          )}
        </div>

        {/* Invitation Info */}
        {(userInfo.aff_code ||
          userInfo.aff_count !== undefined ||
          (userInfo.aff_quota !== undefined && userInfo.aff_quota > 0)) && (
          <>
            <div className='grid grid-cols-2 gap-4'>
              {userInfo.aff_code && (
                <InfoItem
                  label={t('Invitation Code')}
                  value={userInfo.aff_code}
                />
              )}
              {userInfo.aff_count !== undefined && (
                <InfoItem
                  label={t('Invited Users')}
                  value={formatCompactNumber(userInfo.aff_count)}
                />
              )}
            </div>

            {userInfo.aff_quota !== undefined && userInfo.aff_quota > 0 && (
              <InfoItem
                label={t('Invitation Quota')}
                value={formatWalletQuota(
                  userInfo.aff_quota,
                  userInfo.aff_quota_exact,
                  { language }
                )}
              />
            )}
          </>
        )}

        {/* Remark */}
        {userInfo.remark && (
          <div className='space-y-1.5'>
            <Label className='text-muted-foreground text-xs'>
              {t('Remark')}
            </Label>
            <div className='text-sm leading-relaxed font-semibold break-words'>
              {userInfo.remark}
            </div>
          </div>
        )}
      </div>
    )
  } else {
    dialogContent = (
      <div className='text-muted-foreground py-8 text-center text-sm'>
        {t('No user information available')}
      </div>
    )
  }

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('User Information')}
      description={t(
        'View detailed information about this user including balance, usage statistics, and invitation details.'
      )}
      contentClassName='sm:max-w-lg'
      contentHeight='auto'
      bodyClassName='space-y-4'
    >
      {dialogContent}
    </Dialog>
  )
}
