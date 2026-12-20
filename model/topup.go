package model

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type TopUp struct {
	Id              int     `json:"id"`
	UserId          int     `json:"user_id" gorm:"index"`
	Amount          int64   `json:"amount"`
	Money           float64 `json:"money"`
	TradeNo         string  `json:"trade_no" gorm:"unique;type:varchar(255);index"`
	PaymentMethod   string  `json:"payment_method" gorm:"type:varchar(50)"`
	PaymentProvider string  `json:"payment_provider" gorm:"type:varchar(50);default:''"`
	CreateTime      int64   `json:"create_time"`
	CompleteTime    int64   `json:"complete_time"`
	Status          string  `json:"status"`

	// NULL on legacy orders. Preserve Amount/Money semantics for old readers.
	CreditedQuota  *int   `json:"-"`
	StripeAmount   int64  `json:"-"` // minor units, before checkout codes until paid
	StripeCurrency string `json:"-" gorm:"type:varchar(3)"`
}

const (
	PaymentMethodStripe       = "stripe"
	PaymentMethodCreem        = "creem"
	PaymentMethodWaffo        = "waffo"
	PaymentMethodWaffoPancake = "waffo_pancake"
	PaymentMethodBalance      = "balance"
)

const (
	PaymentProviderEpay         = "epay"
	PaymentProviderStripe       = "stripe"
	PaymentProviderCreem        = "creem"
	PaymentProviderWaffo        = "waffo"
	PaymentProviderWaffoPancake = "waffo_pancake"
	PaymentProviderBalance      = "balance"
)

var (
	ErrPaymentAmountMismatch = errors.New("payment amount mismatch")
	ErrPaymentMethodMismatch = errors.New("payment method mismatch")
	ErrTopUpNotFound         = errors.New("topup not found")
	ErrTopUpStatusInvalid    = errors.New("topup status invalid")
	// The quota errors reach the web console, so they carry message keys.
	ErrInvalidTopUpQuota        error = common.NewMessage("Invalid top-up quota")
	ErrTopUpQuotaLimitExceeded  error = common.NewMessage("Top-up quota limit exceeded")
	ErrWalletQuotaLimitExceeded error = common.NewMessage("Wallet quota limit exceeded")
)

func (topUp *TopUp) Insert() error {
	var err error
	err = DB.Create(topUp).Error
	return err
}

func topUpQuotaMaxCurrent(creditedQuota int) (int, error) {
	if creditedQuota <= 0 || creditedQuota > common.MaxWalletQuota {
		return 0, ErrInvalidTopUpQuota
	}
	return common.MaxWalletBalance - creditedQuota, nil
}

// ValidateTopUpQuotaCapacity performs the user-facing pre-payment check. The
// settlement path repeats the same invariant with an atomic conditional
// update, because the wallet balance can change after checkout creation.
func ValidateTopUpQuotaCapacity(userId int, creditedQuota int) error {
	if creditedQuota > common.MaxTopUpQuota {
		return ErrInvalidTopUpQuota
	}
	maxCurrentQuota, err := topUpQuotaMaxCurrent(creditedQuota)
	if err != nil {
		return err
	}

	var user User
	if err := DB.Select("quota").Where("id = ?", userId).First(&user).Error; err != nil {
		return err
	}
	if user.Quota > maxCurrentQuota {
		return ErrTopUpQuotaLimitExceeded
	}
	return nil
}

// creditTopUpQuota atomically enforces the wallet ceiling while adding quota.
// Keeping the predicate and increment in one UPDATE prevents two
// concurrent callbacks from both passing a separate read/check.
func creditTopUpQuota(tx *gorm.DB, userId int, creditedQuota int, updates map[string]any) error {
	maxCurrentQuota, err := topUpQuotaMaxCurrent(creditedQuota)
	if err != nil {
		return err
	}

	updateFields := make(map[string]any, len(updates)+1)
	maps.Copy(updateFields, updates)
	updateFields["quota"] = gorm.Expr("quota + ?", creditedQuota)

	result := tx.Model(&User{}).
		Where("id = ? AND quota <= ?", userId, maxCurrentQuota).
		Updates(updateFields)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}

	var count int64
	if err := tx.Model(&User{}).Where("id = ?", userId).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return gorm.ErrRecordNotFound
	}
	return ErrTopUpQuotaLimitExceeded
}

func (topUp *TopUp) Update() error {
	var err error
	err = DB.Save(topUp).Error
	return err
}

func GetTopUpById(id int) *TopUp {
	var topUp *TopUp
	var err error
	err = DB.Where("id = ?", id).First(&topUp).Error
	if err != nil {
		return nil
	}
	return topUp
}

func GetTopUpByTradeNo(tradeNo string) *TopUp {
	var topUp *TopUp
	var err error
	err = DB.Where("trade_no = ?", tradeNo).First(&topUp).Error
	if err != nil {
		return nil
	}
	return topUp
}

func UpdatePendingTopUpStatus(tradeNo string, expectedPaymentProvider string, targetStatus string) error {
	if tradeNo == "" {
		return errors.New("payment order number not provided")
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	return DB.Transaction(func(tx *gorm.DB) error {
		topUp := &TopUp{}
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if expectedPaymentProvider != "" && topUp.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}

		topUp.Status = targetStatus
		return tx.Save(topUp).Error
	})
}

// New orders carry their confirmed quantity, including for manual completion.
// Existing orders have no snapshot and keep their original conversion rules.
func topUpQuota(topUp *TopUp) (int, error) {
	if topUp == nil {
		return 0, errors.New("充值订单为空")
	}
	// PaymentMethod may be a custom checkout label. It cannot identify how
	// to interpret Amount and Money on an unattributed legacy order.
	switch topUp.PaymentProvider {
	case PaymentProviderEpay, PaymentProviderStripe, PaymentProviderCreem, PaymentProviderWaffo, PaymentProviderWaffoPancake:
	default:
		return 0, ErrPaymentMethodMismatch
	}
	if topUp.CreditedQuota != nil {
		quota := *topUp.CreditedQuota
		if quota <= 0 || quota > common.MaxTopUpQuota {
			return 0, ErrInvalidTopUpQuota
		}
		return quota, nil
	}
	quotaDecimal := decimal.NewFromInt(topUp.Amount)
	if topUp.PaymentProvider == PaymentProviderStripe {
		if math.IsNaN(topUp.Money) || math.IsInf(topUp.Money, 0) {
			return 0, ErrInvalidTopUpQuota
		}
		quotaDecimal = decimal.NewFromFloat(topUp.Money)
	}
	if topUp.PaymentProvider != PaymentProviderCreem {
		unit := common.QuotaPerUnit
		if unit <= 0 || math.IsNaN(unit) || math.IsInf(unit, 0) {
			return 0, ErrInvalidTopUpQuota
		}
		quotaDecimal = quotaDecimal.Mul(decimal.NewFromFloat(unit))
	}
	quota, err := common.TopUpQuotaFromDecimalStrict(quotaDecimal)
	if err != nil || quota <= 0 {
		return 0, ErrInvalidTopUpQuota
	}
	return quota, nil
}

// markTopUpSuccessTx performs a compare-and-swap status transition. SQLite
// does not support row-level FOR UPDATE locks, so the status predicate is also
// required to prevent duplicate credits when callbacks arrive on two nodes.
func markTopUpSuccessTx(tx *gorm.DB, topUp *TopUp, paymentMethod string) (bool, error) {
	if tx == nil || topUp == nil || topUp.Id <= 0 {
		return false, errors.New("充值订单为空")
	}
	if topUp.CompleteTime != 0 {
		return false, ErrTopUpStatusInvalid
	}
	completeTime := common.GetTimestamp()
	updates := map[string]any{
		"complete_time": completeTime,
		"status":        common.TopUpStatusSuccess,
	}
	if paymentMethod != "" {
		updates["payment_method"] = paymentMethod
	}
	result := tx.Model(&TopUp{}).
		Where("id = ? AND status = ?", topUp.Id, common.TopUpStatusPending).
		Updates(updates)
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		return false, nil
	}
	topUp.CompleteTime = completeTime
	topUp.Status = common.TopUpStatusSuccess
	if paymentMethod != "" {
		topUp.PaymentMethod = paymentMethod
	}
	return true, nil
}

var epayAmountPattern = regexp.MustCompile(`^[0-9]{1,18}(\.[0-9]{1,2})?$`)

// Compare to the same two-decimal representation sent to Epay. Missing,
// over-precise or malformed values in a signed callback must fail closed.
func epayAmountMatches(expected float64, reported string) bool {
	if !epayAmountPattern.MatchString(reported) {
		return false
	}
	actual, err := decimal.NewFromString(reported)
	if err != nil || !actual.IsPositive() {
		return false
	}
	want, err := decimal.NewFromString(strconv.FormatFloat(expected, 'f', 2, 64))
	return err == nil && actual.Equal(want)
}

// CompleteEpayTopUp atomically completes an Epay order, credits the user and
// issues the referral reward. A repeated callback for an already successful
// order is treated as an idempotent no-op.
func CompleteEpayTopUp(tradeNo string, actualPaymentMethod string) (*TopUp, int, error) {
	return completeEpayTopUp(tradeNo, actualPaymentMethod, nil)
}

func completeEpayTopUp(tradeNo string, actualPaymentMethod string, reported *string) (*TopUp, int, error) {
	if tradeNo == "" {
		return nil, 0, errors.New("未提供支付单号")
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}
	topUp := &TopUp{}
	quotaToAdd := 0
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if topUp.PaymentProvider != PaymentProviderEpay {
			return ErrPaymentMethodMismatch
		}
		if reported != nil && !epayAmountMatches(topUp.Money, *reported) {
			return ErrPaymentAmountMismatch
		}
		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}
		quota, err := topUpQuota(topUp)
		if err != nil {
			return err
		}
		quotaToAdd = quota
		marked, err := markTopUpSuccessTx(tx, topUp, actualPaymentMethod)
		if err != nil {
			return err
		}
		if !marked {
			quotaToAdd = 0
			return nil
		}
		if err := creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil); err != nil {
			return err
		}
		_, err = grantAffiliateRewardTx(tx, topUp.UserId, AffiliateRewardSourcePayment, topUp.TradeNo, quotaToAdd)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, common.LogText("epay topup"))
	return topUp, quotaToAdd, nil
}

// RechargeEpay 原子完成易支付订单：订单行锁、状态校验、成功更新与用户额度增加
// 在同一个事务内完成，因此同一订单的并发/重复回调（包括多实例部署下）最多充值一次。
// alreadyDone=true 表示订单此前已完成，本次为幂等重复回调。
// 进程内的 LockOrder 只是优化，正确性由本函数的数据库行锁保证。
func RechargeEpay(tradeNo string, actualPaymentMethod string, callerIp string) (alreadyDone bool, err error) {
	return rechargeEpay(tradeNo, actualPaymentMethod, callerIp, nil)
}

func RechargeEpayCallback(tradeNo, actualPaymentMethod, callerIp, reported string) (bool, error) {
	return rechargeEpay(tradeNo, actualPaymentMethod, callerIp, &reported)
}

func rechargeEpay(tradeNo, actualPaymentMethod, callerIp string, reported *string) (bool, error) {
	topUp, quotaToAdd, err := completeEpayTopUp(tradeNo, actualPaymentMethod, reported)
	if err != nil {
		return false, err
	}
	if quotaToAdd == 0 {
		return true, nil
	}
	common.SysLog(common.LogText("Epay top-up succeeded trade_no=%s user_id=%d quota_to_add=%d money=%.2f", topUp.TradeNo, topUp.UserId, quotaToAdd, topUp.Money))
	RecordTopupLog(topUp.UserId, common.NewMessage("Online top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%f", topUp.Money)}), callerIp, topUp.PaymentMethod, PaymentProviderEpay)
	return false, nil
}

// Stripe uses minor units for payment amounts, not payout amounts.
// See https://docs.stripe.com/currencies#zero-decimal
func StripeMinorUnitScale(currency string) int32 {
	switch currency {
	case "bif", "clp", "djf", "gnf", "jpy", "kmf", "krw", "mga", "pyg", "rwf", "vnd", "vuv", "xaf", "xof", "xpf":
		return 0
	default:
		return 2
	}
}

// PaymentAmount returns the checkout amount for billing history without
// changing Money, which older Stripe settlement code reads as credit units.
func (topUp *TopUp) PaymentAmount() float64 {
	if topUp.PaymentProvider == PaymentProviderStripe && topUp.StripeCurrency != "" {
		return decimal.New(topUp.StripeAmount, -StripeMinorUnitScale(topUp.StripeCurrency)).InexactFloat64()
	}
	return topUp.Money
}

type StripeReceipt struct {
	Currency          string
	Subtotal          int64
	Total             int64
	PromotionDiscount int64
}

func Recharge(referenceId string, customerId string, callerIp string) error {
	return RechargeStripe(referenceId, customerId, callerIp, StripeReceipt{})
}

func RechargeStripe(referenceId, customerId, callerIp string, receipt StripeReceipt) (err error) {
	if referenceId == "" {
		return errors.New("payment order number not provided")
	}

	var quota int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(refCol+" = ?", referenceId).First(topUp).Error
		if err != nil {
			return errors.New("top-up order not found")
		}

		if topUp.PaymentProvider != PaymentProviderStripe {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}
		if topUp.CreditedQuota != nil {
			// Validate the session's original subtotal. Only Stripe-authorized
			// promotion codes may reduce it after the checkout was created.
			if topUp.StripeCurrency == "" || topUp.StripeCurrency != receipt.Currency ||
				topUp.StripeAmount <= 0 || topUp.StripeAmount != receipt.Subtotal ||
				receipt.Total <= 0 || receipt.Total > receipt.Subtotal ||
				receipt.Subtotal-receipt.Total != receipt.PromotionDiscount {
				return ErrPaymentAmountMismatch
			}
		}
		marked, err := markTopUpSuccessTx(tx, topUp, "")
		if err != nil || !marked {
			return err
		}
		if topUp.CreditedQuota != nil && topUp.StripeAmount != receipt.Total {
			if err := tx.Model(topUp).Update("stripe_amount", receipt.Total).Error; err != nil {
				return err
			}
			topUp.StripeAmount = receipt.Total
		}
		quota, err = topUpQuota(topUp)
		if err != nil {
			return err
		}

		if err := creditTopUpQuota(tx, topUp.UserId, quota, map[string]any{
			"stripe_customer": customerId,
		}); err != nil {
			return err
		}
		_, err = grantAffiliateRewardTx(tx, topUp.UserId, AffiliateRewardSourcePayment, topUp.TradeNo, quota)
		return err
	})

	if err != nil {
		common.SysError(common.LogText("topup failed: %s", err.Error()))
		return errors.New("top-up failed")
	}
	if quota == 0 {
		return nil
	}
	syncCreditUserQuotaCache(topUp.UserId, quota, common.LogText("stripe topup"))

	RecordTopupLog(topUp.UserId, common.NewMessage("Online top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(quota), "amount": topUp.PaymentAmount()}), callerIp, topUp.PaymentMethod, PaymentMethodStripe)

	return nil
}

// topUpQueryWindowSeconds 限制充值记录查询的时间窗口（秒）。
const topUpQueryWindowSeconds int64 = 30 * 24 * 60 * 60

// topUpQueryCutoff 返回允许查询的最早 create_time（秒级 Unix 时间戳）。
func topUpQueryCutoff() int64 {
	return common.GetTimestamp() - topUpQueryWindowSeconds
}

func GetUserTopUps(userId int, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	// Start transaction
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	cutoff := topUpQueryCutoff()

	// Get total count within transaction
	err = tx.Model(&TopUp{}).Where("user_id = ? AND create_time >= ?", userId, cutoff).Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Get paginated topups within same transaction
	err = tx.Where("user_id = ? AND create_time >= ?", userId, cutoff).Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Commit transaction
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// GetAllTopUps 获取全平台的充值记录（管理员使用，不限制时间窗口）
func GetAllTopUps(pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	if err = tx.Model(&TopUp{}).Count(&total).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// searchTopUpCountHardLimit 搜索充值记录时 COUNT 的安全上限，
// 防止对超大表执行无界 COUNT 触发 DoS。
const searchTopUpCountHardLimit = 10000

// SearchUserTopUps 按订单号搜索某用户的充值记录
func SearchUserTopUps(userId int, keyword string, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	query := tx.Model(&TopUp{}).Where("user_id = ? AND create_time >= ?", userId, topUpQueryCutoff())
	if keyword != "" {
		pattern, perr := sanitizeLikePattern(keyword)
		if perr != nil {
			tx.Rollback()
			return nil, 0, perr
		}
		query = query.Where("trade_no LIKE ? ESCAPE '!'", pattern)
	}

	if err = query.Limit(searchTopUpCountHardLimit).Count(&total).Error; err != nil {
		tx.Rollback()
		common.SysError(common.LogText("failed to count search topups: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search top-up records")
	}

	if err = query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		common.SysError(common.LogText("failed to search topups: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search top-up records")
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}
	return topups, total, nil
}

// SearchAllTopUps 按订单号搜索全平台充值记录（管理员使用，不限制时间窗口）
func SearchAllTopUps(keyword string, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	query := tx.Model(&TopUp{})
	if keyword != "" {
		pattern, perr := sanitizeLikePattern(keyword)
		if perr != nil {
			tx.Rollback()
			return nil, 0, perr
		}
		query = query.Where("trade_no LIKE ? ESCAPE '!'", pattern)
	}

	if err = query.Limit(searchTopUpCountHardLimit).Count(&total).Error; err != nil {
		tx.Rollback()
		common.SysError(common.LogText("failed to count search topups: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search top-up records")
	}

	if err = query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		common.SysError(common.LogText("failed to search topups: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search top-up records")
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}
	return topups, total, nil
}

type ManualTopUpCompletionResult struct {
	Completed              bool `json:"completed"`
	CreditedQuota          int  `json:"credited_quota"`
	AffiliateRebateGranted bool `json:"affiliate_rebate_granted"`
	AffiliateRebateQuota   int  `json:"affiliate_rebate_quota"`
}

// ManualCompleteTopUp 管理员手动完成订单并给用户充值。
func ManualCompleteTopUp(tradeNo string, callerIp string, grantAffiliateRebate bool) (ManualTopUpCompletionResult, error) {
	completion := ManualTopUpCompletionResult{}
	if tradeNo == "" {
		return completion, common.NewMessage("Order number not provided")
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	var userId int
	var quotaToAdd int
	var payMoney float64
	var paymentMethod string

	err := DB.Transaction(func(tx *gorm.DB) error {
		topUp := &TopUp{}
		// 行级锁，避免并发补单
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return common.NewMessage("Top-up order does not exist")
		}

		// 幂等处理：已成功直接返回
		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		if topUp.Status != common.TopUpStatusPending {
			return common.NewMessage("Order is not pending payment and cannot be completed")
		}

		var err error
		quotaToAdd, err = topUpQuota(topUp)
		if err != nil {
			return err
		}

		// 标记完成
		marked, err := markTopUpSuccessTx(tx, topUp, "")
		if err != nil {
			return err
		}
		if !marked {
			quotaToAdd = 0
			return nil
		}
		completion.Completed = true
		completion.CreditedQuota = quotaToAdd

		// 增加用户额度（立即写库，保持一致性）
		if err := creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil); err != nil {
			return err
		}
		if grantAffiliateRebate {
			rewardQuota, err := grantAffiliateRewardTx(tx, topUp.UserId, AffiliateRewardSourcePayment, topUp.TradeNo, quotaToAdd)
			if err != nil {
				return err
			}
			completion.AffiliateRebateQuota = rewardQuota
			completion.AffiliateRebateGranted = rewardQuota > 0
		}

		userId = topUp.UserId
		payMoney = topUp.PaymentAmount()
		paymentMethod = topUp.PaymentMethod
		return nil
	})

	if err != nil {
		return ManualTopUpCompletionResult{}, err
	}

	// 已完成订单是幂等空操作，不应使用默认 userId=0 写出误导性的补单日志。
	if !completion.Completed {
		return completion, nil
	}

	// 事务外记录日志，避免阻塞
	syncCreditUserQuotaCache(userId, quotaToAdd, common.LogText("manual topup"))
	RecordTopupLog(userId, common.NewMessage("Administrator completed the order, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%f", payMoney)}), callerIp, paymentMethod, "admin")
	return completion, nil
}
func RechargeCreem(referenceId string, customerEmail string, customerName string, callerIp string) (err error) {
	if referenceId == "" {
		return errors.New("payment order number not provided")
	}

	var quota int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(refCol+" = ?", referenceId).First(topUp).Error
		if err != nil {
			return errors.New("top-up order not found")
		}

		if topUp.PaymentProvider != PaymentProviderCreem {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}
		marked, err := markTopUpSuccessTx(tx, topUp, "")
		if err != nil || !marked {
			return err
		}
		quota, err = topUpQuota(topUp)
		if err != nil {
			return err
		}

		// 构建更新字段，优先使用邮箱，如果邮箱为空则使用用户名
		updateFields := map[string]any{}

		// 如果有客户邮箱，尝试更新用户邮箱（仅当用户邮箱为空时）
		if customerEmail != "" {
			// 先检查用户当前邮箱是否为空
			var user User
			err = tx.Where("id = ?", topUp.UserId).First(&user).Error
			if err != nil {
				return err
			}

			// 如果用户邮箱为空，则更新为支付时使用的邮箱
			if user.Email == "" {
				updateFields["email"] = customerEmail
			}
		}

		if err := creditTopUpQuota(tx, topUp.UserId, quota, updateFields); err != nil {
			return err
		}
		_, err = grantAffiliateRewardTx(tx, topUp.UserId, AffiliateRewardSourcePayment, topUp.TradeNo, quota)
		return err
	})

	if err != nil {
		common.SysError(common.LogText("creem topup failed: %s", err.Error()))
		return errors.New("top-up failed")
	}
	if quota == 0 {
		return nil
	}
	syncCreditUserQuotaCache(topUp.UserId, quota, common.LogText("creem topup"))

	RecordTopupLog(topUp.UserId, common.NewMessage("{{provider}} top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"provider": "Creem", "quota": quota, "amount": fmt.Sprintf("%.2f", topUp.Money)}), callerIp, topUp.PaymentMethod, PaymentMethodCreem)

	return nil
}

func RechargeWaffo(tradeNo string, callerIp string) (err error) {
	if tradeNo == "" {
		return errors.New("payment order number not provided")
	}

	var quotaToAdd int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error
		if err != nil {
			return errors.New("top-up order not found")
		}

		if topUp.PaymentProvider != PaymentProviderWaffo {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil // 幂等：已成功直接返回
		}

		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}
		marked, err := markTopUpSuccessTx(tx, topUp, "")
		if err != nil || !marked {
			return err
		}
		quotaToAdd, err = topUpQuota(topUp)
		if err != nil {
			return err
		}

		if err := creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil); err != nil {
			return err
		}
		_, err = grantAffiliateRewardTx(tx, topUp.UserId, AffiliateRewardSourcePayment, topUp.TradeNo, quotaToAdd)
		return err
	})

	if err != nil {
		common.SysError(common.LogText("waffo topup failed: %s", err.Error()))
		return errors.New("top-up failed")
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, common.LogText("waffo topup"))

	if quotaToAdd > 0 {
		RecordTopupLog(topUp.UserId, common.NewMessage("{{provider}} top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"provider": "Waffo", "quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%.2f", topUp.Money)}), callerIp, topUp.PaymentMethod, PaymentMethodWaffo)
	}

	return nil
}

func RechargeWaffoPancake(tradeNo string) (err error) {
	if tradeNo == "" {
		return errors.New("payment order number not provided")
	}

	var quotaToAdd int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error
		if err != nil {
			return errors.New("top-up order not found")
		}

		if topUp.PaymentProvider != PaymentProviderWaffoPancake {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}
		marked, err := markTopUpSuccessTx(tx, topUp, "")
		if err != nil || !marked {
			return err
		}
		quotaToAdd, err = topUpQuota(topUp)
		if err != nil {
			return err
		}

		if err := creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil); err != nil {
			return err
		}
		_, err = grantAffiliateRewardTx(tx, topUp.UserId, AffiliateRewardSourcePayment, topUp.TradeNo, quotaToAdd)
		return err
	})

	if err != nil {
		common.SysError(common.LogText("waffo pancake topup failed: %s", err.Error()))
		return errors.New("top-up failed")
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, common.LogText("waffo pancake topup"))

	if quotaToAdd > 0 {
		RecordLog(topUp.UserId, LogTypeTopup, common.NewMessage("{{provider}} top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"provider": "Waffo Pancake", "quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%.2f", topUp.Money)}))
	}

	return nil
}
