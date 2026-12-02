package service

// Thanh toán hoá đơn phí sàn: cùng cơ chế với đơn hàng và nạp xu. Đối tác chuyển khoản QR với nội dung chứa mã thanh
// toán; Go hỏi dịch vụ giao dịch (Python, sao kê MB) giao dịch ghi có nào nhắc tới mã đó, rồi mới ghi nhận. Không bao
// giờ tin lời gọi của người dùng. Một giao dịch ngân hàng chỉ được tiêu thụ một lần trên toàn hệ thống
// (bank_transaction_usages, loại "platform_fee_invoice"). Trả xong cộng dồn paid_until của đăng ký và mở khoá ngay.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

var (
	// ErrPlatformFeeBankUnavailable — chưa tra được ngân hàng (lỗi, timeout, chưa cấu hình). Không phải "chưa trả".
	ErrPlatformFeeBankUnavailable = &apperr.KnownError{Status: 503, Code: "ERR_PAYMENT_PROVIDER_UNAVAILABLE",
		Message: "Hệ thống đối chiếu ngân hàng đang tạm gián đoạn nên chưa xác minh được khoản chuyển. Vui lòng thử lại sau ít phút."}
	// ErrPlatformFeeAmountMismatch — có khoản chuyển nhắc mã nhưng không khoản nào đúng số tiền hoá đơn.
	ErrPlatformFeeAmountMismatch = apperr.ConflictCode("PLATFORM_FEE_AMOUNT_MISMATCH",
		"Đã thấy khoản chuyển với mã này nhưng số tiền không khớp hoá đơn. Vui lòng liên hệ quản trị viên để được đối soát.")
	// ErrPlatformFeeInvoicePaid — hoá đơn đã trả (đọc lại hoá đơn để lấy kết quả).
	errPlatformFeeInvoiceProcessed = errors.New("platform fee invoice already processed")
	errPlatformFeeTxnUsed          = errors.New("bank transaction already used")
)

const (
	// platformFeeSweepWindow — hoá đơn chờ tạo trong khoảng này được job nền đối chiếu. Job kỳ tạo hoá đơn 30 ngày trước
	// hạn nên cửa sổ dài hơn đơn hàng; hoá đơn cũ hơn vẫn được ghi nhận khi đối tác bấm kiểm tra.
	platformFeeSweepWindow = 40 * 24 * time.Hour
	// platformFeeSweepMaxLookups — trần số hoá đơn mỗi lượt.
	platformFeeSweepMaxLookups = 50
	// platformFeeSweepMaxBankErrors — ngân hàng lỗi liên tiếp chừng này lần thì dừng lượt.
	platformFeeSweepMaxBankErrors = 3
)

// generatePlatformFeePaymentCode: mã nội dung chuyển khoản của hoá đơn phí sàn (cùng khuôn mã PAY của đơn hàng).
func generatePlatformFeePaymentCode() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return fmt.Sprintf("PFEE%s%s", time.Now().Format("060102150405"), hex.EncodeToString(b)[:8])
}

// VerifyMyInvoice — đối tác bấm "Tôi đã chuyển khoản" / web hỏi trạng thái. Chưa thấy tiền thì trả hoá đơn như cũ
// (PENDING), không phải lỗi.
func (s *PlatformFeeService) VerifyMyInvoice(ctx context.Context, owner PlatformFeeOwner, id uuid.UUID) (*dto.PlatformFeeInvoiceResponse, error) {
	inv, err := s.ownInvoice(ctx, owner, id)
	if err != nil {
		return nil, err
	}
	return s.verifyInvoice(ctx, inv)
}

// VerifyInvoiceAdmin — admin đối chiếu hộ một hoá đơn bất kỳ.
func (s *PlatformFeeService) VerifyInvoiceAdmin(ctx context.Context, id uuid.UUID) (*dto.PlatformFeeInvoiceResponse, error) {
	inv, err := s.repo.GetInvoice(ctx, id)
	if err != nil {
		return nil, err
	}
	if inv == nil {
		return nil, ErrPlatformFeeInvoiceNF
	}
	return s.verifyInvoice(ctx, inv)
}

// verifyInvoice: hoá đơn PENDING hoặc CANCELLED (bị huỷ khi admin đổi mức nhưng đối tác đã lỡ chuyển theo mã cũ: vẫn
// ghi nhận, không để mất tiền) được đối chiếu; PAID trả nguyên.
func (s *PlatformFeeService) verifyInvoice(ctx context.Context, inv *model.PlatformFeeInvoice) (*dto.PlatformFeeInvoiceResponse, error) {
	if inv.Status == model.PlatformInvoicePaid {
		return platformFeeInvoiceResponse(inv), nil
	}
	if s.bank == nil {
		log.Printf("[PLATFORM-FEE] verify %s: chưa cấu hình dịch vụ tra cứu ngân hàng", inv.ID)
		return nil, ErrPlatformFeeBankUnavailable
	}
	now := s.now()
	lookupCtx, cancel := context.WithTimeout(ctx, bankLookupTimeout)
	result, err := s.bank.CheckTransaction(lookupCtx, inv.PaymentCode, startOfBankDay(inv.CreatedAt.Add(-time.Minute)), endOfBankDay(now))
	cancel()
	if err != nil {
		log.Printf("[PLATFORM-FEE] verify %s: tra cứu ngân hàng lỗi: %v", inv.ID, err)
		return nil, ErrPlatformFeeBankUnavailable
	}
	if result.Status == "error" {
		log.Printf("[PLATFORM-FEE] verify %s: ngân hàng trả lỗi: %s", inv.ID, result.ErrorMessage)
		return nil, ErrPlatformFeeBankUnavailable
	}
	txns := result.AllTransactions()
	if len(txns) == 0 {
		return platformFeeInvoiceResponse(inv), nil
	}
	var (
		chosen   string
		paidAt   = now
		matching bool
	)
	for _, t := range txns {
		amount, err := decimal.NewFromString(t.Amount)
		if err != nil || !amount.Equal(inv.Amount) || t.TransactionID == "" || (t.Currency != "" && t.Currency != inv.Currency) {
			continue
		}
		matching = true
		var used int64
		if err := s.repo.DB().WithContext(ctx).Model(&model.BankTransactionUsage{}).
			Where("bank_transaction_id = ?", t.TransactionID).Count(&used).Error; err != nil {
			return nil, err
		}
		if used > 0 {
			continue
		}
		chosen = t.TransactionID
		// Hạn được tính từ lúc tiền vào (không phải lúc bấm kiểm tra): trả trước hạn mà kiểm tra sau hạn vẫn được cộng
		// dồn đúng. Ngày giao dịch không đọc được hoặc ở tương lai thì dùng thời điểm hiện tại.
		if at, ok := parseBankTransactionDate(t.TransactionDate); ok && at.Before(now) {
			paidAt = at
		}
		break
	}
	if chosen == "" {
		if !matching {
			log.Printf("[PLATFORM-FEE] verify %s: có %d khoản nhắc mã nhưng không khoản nào đúng số tiền %s", inv.ID, len(txns), inv.Amount)
			return nil, ErrPlatformFeeAmountMismatch
		}
		// Mọi khoản đúng số tiền đều đã được dùng cho khoản thanh toán khác: coi như chưa thấy khoản mới.
		return platformFeeInvoiceResponse(inv), nil
	}
	paid, paidUntil, err := s.payInvoice(ctx, inv.ID, chosen, paidAt)
	if errors.Is(err, errPlatformFeeInvoiceProcessed) || errors.Is(err, errPlatformFeeTxnUsed) {
		fresh, rerr := s.repo.GetInvoice(ctx, inv.ID)
		if rerr == nil && fresh != nil {
			return platformFeeInvoiceResponse(fresh), nil
		}
	}
	if err != nil {
		return nil, err
	}
	out := platformFeeInvoiceResponse(paid)
	out.PaidUntil = &paidUntil
	return out, nil
}

// payInvoice ghi nhận hoá đơn đã trả bằng giao dịch bankTxnID lúc paidAt, trong MỘT transaction:
//  1. chuyển hoá đơn sang PAID có điều kiện (chỉ một request/job thắng; bên thua RowsAffected=0 -> huỷ toàn bộ);
//  2. tiêu thụ giao dịch ngân hàng (unique: một giao dịch không trả được hai khoản);
//  3. khoá dòng đăng ký, cộng dồn paid_until, mở khoá, đặt lại chuỗi nhắc hạn.
func (s *PlatformFeeService) payInvoice(ctx context.Context, invoiceID uuid.UUID, bankTxnID string, paidAt time.Time) (*model.PlatformFeeInvoice, time.Time, error) {
	var (
		inv       model.PlatformFeeInvoice
		paidUntil time.Time
	)
	now := s.now()
	err := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Thứ tự khoá: đăng ký rồi mới tới hoá đơn, cùng thứ tự với Assign/Unassign (khoá đăng ký rồi huỷ hoá đơn chờ),
		// để hai luồng không khoá chéo nhau (deadlock).
		if err := tx.First(&inv, "id = ?", invoiceID).Error; err != nil {
			return err
		}
		if inv.Status == model.PlatformInvoicePaid {
			return errPlatformFeeInvoiceProcessed
		}
		sub, err := repository.LockSubscriptionTx(tx, inv.SubscriptionID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// Admin đã bỏ áp rồi gán lại sau khi hoá đơn được tạo: tiền vẫn cộng vào đăng ký hiện tại của cùng chủ.
			sub, err = repository.LockSubscriptionByOwnerTx(tx, inv.OwnerType, inv.OwnerID)
			if err == nil && sub == nil {
				// Chủ không còn bị áp phí: không tự ghi nhận, admin đối soát tay (giao dịch chưa bị tiêu thụ).
				return ErrPlatformFeeSubNotFound
			}
		}
		if err != nil {
			return err
		}
		guard := tx.Model(&model.PlatformFeeInvoice{}).
			Where("id = ? AND status IN ?", invoiceID, []string{model.PlatformInvoicePending, model.PlatformInvoiceCancelled}).
			Updates(map[string]any{"status": model.PlatformInvoicePaid, "paid_at": paidAt, "bank_transaction_id": bankTxnID,
				"subscription_id": sub.ID})
		if guard.Error != nil {
			return guard.Error
		}
		if guard.RowsAffected == 0 {
			return errPlatformFeeInvoiceProcessed
		}
		if err := tx.Create(&model.BankTransactionUsage{BankTransactionID: bankTxnID,
			ReferenceType: model.BankTransactionReferencePlatformInvoice, ReferenceID: invoiceID}).Error; err != nil {
			if errors.Is(err, gorm.ErrDuplicatedKey) {
				return errPlatformFeeTxnUsed
			}
			return err
		}
		start, end := extendPaidUntil(sub.PaidUntil, paidAt, now, inv.Months)
		paidUntil = end
		if err := tx.Model(&model.PlatformSubscription{}).Where("id = ?", sub.ID).Updates(map[string]any{
			"paid_until": end, "status": model.PlatformSubscriptionActive, "locked_at": nil,
			"notice_paid_until": nil, "notice_level": nil,
		}).Error; err != nil {
			return err
		}
		inv.SubscriptionID = sub.ID
		inv.Status = model.PlatformInvoicePaid
		inv.PaidAt = &paidAt
		inv.PeriodStart, inv.PeriodEnd = &start, &end
		return tx.Model(&model.PlatformFeeInvoice{}).Where("id = ?", inv.ID).
			Updates(map[string]any{"period_start": start, "period_end": end}).Error
	})
	if err != nil {
		return nil, time.Time{}, err
	}
	s.lock.Invalidate(inv.OwnerType, inv.OwnerID)
	if sub, err := s.repo.GetSubscription(ctx, inv.SubscriptionID); err == nil && sub != nil {
		s.notifyOwnerTyped(ctx, sub, "payment_success", "Đã nhận phí sàn",
			fmt.Sprintf("Đã nhận %s phí sàn (%s). Hạn mới: %s.", platformFeeVND(inv.Amount), platformFeePeriodLabel(inv.Period),
				formatPlatformFeeDate(paidUntil)), &inv.ID)
	}
	if s.onPaid != nil {
		s.onPaid(&inv, paidUntil)
	}
	return &inv, paidUntil, nil
}

// PlatformFeeSweepResult — số liệu một lượt đối chiếu hoá đơn phí sàn.
type PlatformFeeSweepResult struct {
	Checked, Paid, Errors, BankErrors int
	BankDown                          bool
}

// ReconcilePendingInvoices đối chiếu các hoá đơn đang chờ với ngân hàng (job nền), để hoá đơn đã chuyển khoản được
// ghi nhận và mở khoá dù đối tác đã đóng trang thanh toán.
func (s *PlatformFeeService) ReconcilePendingInvoices(ctx context.Context, now time.Time) PlatformFeeSweepResult {
	var res PlatformFeeSweepResult
	if s.bank == nil {
		return res
	}
	pending, err := s.repo.ListPendingInvoicesSince(ctx, now.Add(-platformFeeSweepWindow), platformFeeSweepMaxLookups)
	if err != nil {
		res.Errors++
		log.Printf("[PLATFORM-FEE-SWEEP] liệt kê hoá đơn chờ lỗi: %v", err)
		return res
	}
	consecutive := 0
	for i := range pending {
		if ctx.Err() != nil {
			return res
		}
		out, err := s.verifyInvoice(ctx, &pending[i])
		res.Checked++
		switch {
		case errors.Is(err, ErrPlatformFeeBankUnavailable):
			res.Errors++
			res.BankErrors++
			consecutive++
			if consecutive >= platformFeeSweepMaxBankErrors {
				res.BankDown = true
				return res
			}
			continue
		case err != nil:
			res.Errors++
		case out != nil && out.Status == model.PlatformInvoicePaid:
			res.Paid++
		}
		consecutive = 0
	}
	return res
}

// ===== Thông báo =====

// platformFeeRecipients: giảng viên (chính user) hoặc mọi chủ (ORG_OWNER) của tổ chức.
func (s *PlatformFeeService) platformFeeRecipients(ctx context.Context, sub *model.PlatformSubscription) []uuid.UUID {
	if sub.OwnerType == model.PlatformFeeTargetTeacher {
		return []uuid.UUID{sub.OwnerID}
	}
	ids, err := s.repo.OrgOwnerUserIDs(ctx, sub.OwnerID)
	if err != nil {
		log.Printf("[PLATFORM-FEE] tra chủ tổ chức %s lỗi: %v", sub.OwnerID, err)
	}
	return ids
}

func (s *PlatformFeeService) notifyOwner(ctx context.Context, sub *model.PlatformSubscription, title, content string) {
	s.notifyOwnerTyped(ctx, sub, "system", title, content, nil)
}

// notifyOwnerTyped gửi thông báo in-app cho đối tác. Lỗi chỉ ghi log: thông báo hỏng không được đổi kết quả thanh toán.
func (s *PlatformFeeService) notifyOwnerTyped(ctx context.Context, sub *model.PlatformSubscription, notificationType, title, content string, invoiceID *uuid.UUID) {
	if s.notifications == nil || sub == nil {
		return
	}
	recipients := s.platformFeeRecipients(ctx, sub)
	if len(recipients) == 0 {
		return
	}
	refType, refID := "platform_subscription", sub.ID
	if invoiceID != nil {
		refType, refID = model.BankTransactionReferencePlatformInvoice, *invoiceID
	}
	if err := s.notifications.SendNotification(dto.CreateNotificationDTO{Title: title, Content: content,
		NotificationType: notificationType, ReferenceType: &refType, ReferenceID: &refID, UserIDs: recipients}); err != nil {
		log.Printf("[PLATFORM-FEE] gửi thông báo cho đăng ký %s lỗi: %v", sub.ID, err)
	}
}

func platformFeePeriodLabel(period string) string {
	switch period {
	case model.PlatformFeePeriodQuarterly:
		return "1 quý"
	case model.PlatformFeePeriodYearly:
		return "1 năm"
	}
	return "1 tháng"
}
