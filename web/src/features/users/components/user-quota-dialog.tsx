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
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { getCurrencyDisplay, getCurrencyLabel } from '@/lib/currency'
import { parseQuotaFromDollars } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { cn } from '@/lib/utils'
import {
  formatWalletQuota,
  MAX_WALLET_QUOTA,
  MAX_WALLET_BALANCE,
} from '@/lib/wallet-quota'

import { adjustUserQuota } from '../api'
import type { QuotaAdjustMode } from '../types'

interface UserQuotaDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  userId: number
  currentQuota: bigint | null
  onSuccess: () => void
}

export function UserQuotaDialog(props: UserQuotaDialogProps) {
  const { t, i18n } = useTranslation()
  const [mode, setMode] = useState<QuotaAdjustMode>('add')
  const [amount, setAmount] = useState('')
  const [loading, setLoading] = useState(false)

  const { meta: currencyMeta } = getCurrencyDisplay()
  const currencyLabel = getCurrencyLabel()
  const tokensOnly = currencyMeta.kind === 'tokens'

  const amountValue = Number(amount)
  const quotaValue = parseQuotaFromDollars(amountValue)
  const current = props.currentQuota
  const delta = Number.isSafeInteger(quotaValue) ? BigInt(quotaValue) : 0n
  let balance = delta
  if (current !== null && mode !== 'override') {
    balance = mode === 'add' ? current + delta : current - delta
  }
  const exceedsLimit =
    Math.abs(quotaValue) > MAX_WALLET_QUOTA ||
    balance > MAX_WALLET_BALANCE ||
    balance < -MAX_WALLET_BALANCE ||
    (current !== null &&
      (current > MAX_WALLET_BALANCE || current < -MAX_WALLET_BALANCE))
  const valid =
    amount.trim() !== '' &&
    Number.isFinite(amountValue) &&
    Number.isSafeInteger(quotaValue) &&
    !exceedsLimit &&
    (!tokensOnly || Number.isInteger(amountValue)) &&
    (mode === 'override'
      ? quotaValue !== 0 || /^-?0+(\.0*)?$/.test(amount)
      : quotaValue > 0)
  const options = {
    language: i18n.resolvedLanguage || i18n.language,
    precise: true,
  }
  const currentText = formatWalletQuota(current, undefined, options)
  let preview = `${t('Current quota')}: ${currentText}`
  if (valid && current !== null) {
    const amountText = formatWalletQuota(delta, undefined, options)
    if (mode === 'override') {
      preview += ` → ${amountText}`
    } else {
      const sign = mode === 'add' ? '+' : '-'
      preview += `  ${sign}${amountText} = ${formatWalletQuota(balance, undefined, options)}`
    }
  }

  const handleConfirm = async () => {
    if (!valid || loading || current === null) return
    setLoading(true)
    try {
      const result = await adjustUserQuota({
        id: props.userId,
        action: 'add_quota',
        mode,
        value: quotaValue,
      })
      if (result.success) {
        toast.success(t('Quota adjusted successfully'))
        setAmount('')
        setMode('add')
        props.onOpenChange(false)
        props.onSuccess()
      } else {
        handleServerError(result, t('Failed to adjust quota'))
      }
    } catch (e: unknown) {
      handleServerError(e, t('Failed to adjust quota'))
    } finally {
      setLoading(false)
    }
  }

  const handleCancel = () => {
    setAmount('')
    setMode('add')
    props.onOpenChange(false)
  }

  const placeholder = tokensOnly
    ? t('Enter amount in tokens')
    : t('Enter amount in {{currency}}', { currency: currencyLabel })

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Adjust Quota')}
      description={t('Select an operation mode and enter the amount')}
      contentHeight='auto'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button variant='outline' onClick={handleCancel}>
            {t('Cancel')}
          </Button>
          <Button
            onClick={handleConfirm}
            disabled={loading || !valid || current === null}
          >
            {loading ? t('Processing...') : t('Confirm')}
          </Button>
        </>
      }
    >
      <div className='space-y-4'>
        <div className='text-muted-foreground text-sm break-all'>{preview}</div>

        <div className='space-y-2'>
          <Label>{t('Mode')}</Label>
          <div className='flex gap-1'>
            {(['add', 'subtract', 'override'] as const).map((m) => (
              <Button
                key={m}
                type='button'
                variant='outline'
                size='sm'
                className={cn(
                  mode === m &&
                    'bg-primary text-primary-foreground hover:bg-primary/90 hover:text-primary-foreground'
                )}
                onClick={() => {
                  setMode(m)
                  setAmount('')
                }}
              >
                {m === 'add' && t('Add')}
                {!(m === 'add') && m === 'subtract' && t('Subtract')}
                {!(m === 'add') && !(m === 'subtract') && t('Override')}
              </Button>
            ))}
          </div>
        </div>

        <div className='space-y-2'>
          <Label>
            {t('Amount')} ({currencyLabel})
          </Label>
          <Input
            type='number'
            step={tokensOnly ? 1 : 0.000001}
            min={mode === 'override' ? undefined : 0}
            placeholder={placeholder}
            aria-invalid={!!amount && !valid}
            value={amount}
            onChange={(e) => setAmount(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') handleConfirm()
            }}
          />
          {amount && !valid && (
            <p className='text-destructive text-sm' role='alert'>
              {exceedsLimit
                ? t('Wallet quota limit exceeded')
                : t('Invalid adjustment parameters')}
            </p>
          )}
        </div>
      </div>
    </Dialog>
  )
}
