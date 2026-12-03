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
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/grpc"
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
	// platformFeeInvoiceGrace — hoá đơn chờ quá hạn trả chừng này mới bị job huỷ, để khoản chuyển sát hạn (tiền vào
	// trước hạn, ngân hàng / job ghi nhận sau) vẫn được tự ghi nhận.
	platformFeeInvoiceGrace = 24 * time.Hour
	// platformFeeReviewWindow — hoá đơn bị huỷ trong khoảng này vẫn được job dò khoản chuyển theo mã cũ để đưa vào hàng
	// đối soát (không bao giờ tự cộng hạn).
	platformFeeReviewWindow = 7 * 24 * time.Hour
	// platformFeeSweepMaxLookups — trần số hoá đơn mỗi lượt (xoay vòng theo last_checked_at).
	platformFeeSweepMaxLookups = 50
	// platformFeeSweepMaxBankErrors — ngân hàng lỗi liên tiếp chừng này lần thì dừng lượt.
	platformFeeSweepMaxBankErrors = 3
)

// platformFeeInvoiceExpiry — hạn trả của hoá đơn (dòng cũ chưa có expires_at: created_at + 30 ngày).
func platformFeeInvoiceExpiry(inv *model.PlatformFeeInvoice) time.Time {
	if inv.ExpiresAt != nil {
		return *inv.ExpiresAt
	}
	return inv.CreatedAt.Add(repository.PlatformInvoiceTTL)
}

// generatePlatformFeePaymentCode: mã nội dung chuyển khoản của hoá đơn phí sàn (cùng khuôn mã PAY của đơn hàng).
func generatePlatformFeePaymentCode() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	// Viết HOA toàn bộ như mã PAY của đơn hàng: người chuyển hay gõ HOA nội dung chuyển khoản (xem generatePaymentCode).
	return strings.ToUpper(fmt.Sprintf("PFEE%s%s", time.Now().Format("060102150405"), hex.EncodeToString(b)[:8]))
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

// verifyInvoice đối chiếu một hoá đơn với ngân hàng. Chỉ hoá đơn PENDING được tự ghi nhận, và chỉ với khoản chuyển
// tới trước hạn trả của hoá đơn. Khoản chuyển cho hoá đơn đã huỷ / hết hạn, hoặc sai số tiền, KHÔNG bao giờ tự cộng hạn:
// được ghi vào hàng đối soát (platform_fee_payment_reviews) và báo admin để cộng hạn hoặc hoàn tiền.
func (s *PlatformFeeService) verifyInvoice(ctx context.Context, inv *model.PlatformFeeInvoice) (*dto.PlatformFeeInvoiceResponse, error) {
	if inv.Status == model.PlatformInvoicePaid {
		return platformFeeInvoiceResponse(inv), nil
	}
	now := s.now()
	txns, err := s.lookupInvoiceTransactions(ctx, inv, now)
	if err != nil {
		return nil, err
	}
	if len(txns) == 0 {
		return platformFeeInvoiceResponse(inv), nil
	}
	if inv.Status != model.PlatformInvoicePending {
		return s.reviewResponse(ctx, inv, txns, model.PlatformPaymentReviewInvoiceCancelled)
	}
	expiry := platformFeeInvoiceExpiry(inv)
	var (
		chosen   *grpc.BankTransaction
		paidAt   = now
		matching bool
		late     []grpc.BankTransaction
		wrong    []grpc.BankTransaction
	)
	for i := range txns {
		t := txns[i]
		amount, err := decimal.NewFromString(t.Amount)
		if err != nil || !amount.Equal(inv.Amount) || t.TransactionID == "" || (t.Currency != "" && t.Currency != inv.Currency) {
			wrong = append(wrong, t)
			continue
		}
		matching = true
		free, err := s.bankTxnFree(ctx, t.TransactionID)
		if err != nil {
			return nil, err
		}
		if !free {
			continue
		}
		// Hạn được tính từ lúc tiền vào (không phải lúc bấm kiểm tra): trả trước hạn mà kiểm tra sau hạn vẫn được cộng
		// dồn đúng. Ngày giao dịch không đọc được hoặc ở tương lai thì dùng thời điểm hiện tại.
		at := now
		if parsed, ok := parseBankTransactionDate(t.TransactionDate); ok && parsed.Before(now) {
			at = parsed
		}
		if !at.Before(expiry) {
			late = append(late, t)
			continue
		}
		chosen, paidAt = &t, at
		break
	}
	if chosen == nil {
		if len(late) > 0 {
			// Tiền tới sau hạn trả: giá / kỳ có thể đã đổi, không tự ghi nhận.
			return s.reviewResponse(ctx, inv, late, model.PlatformPaymentReviewInvoiceCancelled)
		}
		if !matching {
			log.Printf("[PLATFORM-FEE] verify %s: có %d khoản nhắc mã nhưng không khoản nào đúng số tiền %s", inv.ID, len(txns), inv.Amount)
			s.recordReviews(ctx, inv, wrong, model.PlatformPaymentReviewAmountMismatch)
			return nil, ErrPlatformFeeAmountMismatch
		}
		// Mọi khoản đúng số tiền đều đã được dùng / đã vào hàng đối soát: coi như chưa thấy khoản mới.
		return platformFeeInvoiceResponse(inv), nil
	}
	paid, paidUntil, err := s.payInvoice(ctx, inv.ID, chosen.TransactionID, paidAt, false)
	if errors.Is(err, errPlatformFeeInvoiceProcessed) || errors.Is(err, errPlatformFeeTxnUsed) {
		fresh, rerr := s.repo.GetInvoice(ctx, inv.ID)
		if rerr != nil || fresh == nil {
			return nil, err
		}
		if fresh.Status == model.PlatformInvoiceCancelled {
			// Hoá đơn vừa bị huỷ (trả hoá đơn khác, đổi mức) giữa lúc tra và lúc ghi: đưa khoản này vào đối soát.
			return s.reviewResponse(ctx, fresh, []grpc.BankTransaction{*chosen}, model.PlatformPaymentReviewInvoiceCancelled)
		}
		return platformFeeInvoiceResponse(fresh), nil
	}
	if errors.Is(err, ErrPlatformFeeSubNotFound) {
		s.recordReviews(ctx, inv, []grpc.BankTransaction{*chosen}, model.PlatformPaymentReviewNoSubscription)
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	out := platformFeeInvoiceResponse(paid)
	out.PaidUntil = &paidUntil
	return out, nil
}

// lookupInvoiceTransactions: các khoản ghi có nhắc mã thanh toán của hoá đơn, từ ngày tạo hoá đơn tới hôm nay. Cửa sổ
// bị chặn vì hoá đơn chờ hết hạn sau 30 ngày và hoá đơn huỷ chỉ được dò thêm 7 ngày.
func (s *PlatformFeeService) lookupInvoiceTransactions(ctx context.Context, inv *model.PlatformFeeInvoice, now time.Time) ([]grpc.BankTransaction, error) {
	if s.bank == nil {
		log.Printf("[PLATFORM-FEE] verify %s: chưa cấu hình dịch vụ tra cứu ngân hàng", inv.ID)
		return nil, ErrPlatformFeeBankUnavailable
	}
	lookupCtx, cancel := context.WithTimeout(ctx, bankLookupTimeout)
	defer cancel()
	result, err := s.bank.CheckTransaction(lookupCtx, inv.PaymentCode, startOfBankDay(inv.CreatedAt.Add(-time.Minute)), endOfBankDay(now))
	if err != nil {
		log.Printf("[PLATFORM-FEE] verify %s: tra cứu ngân hàng lỗi: %v", inv.ID, err)
		return nil, ErrPlatformFeeBankUnavailable
	}
	if result.Status == "error" {
		log.Printf("[PLATFORM-FEE] verify %s: ngân hàng trả lỗi: %s", inv.ID, result.ErrorMessage)
		return nil, ErrPlatformFeeBankUnavailable
	}
	return result.AllTransactions(), nil
}

// bankTxnFree: giao dịch chưa được dùng cho khoản thanh toán nào và chưa nằm trong hàng đối soát.
func (s *PlatformFeeService) bankTxnFree(ctx context.Context, txnID string) (bool, error) {
	var used int64
	if err := s.repo.DB().WithContext(ctx).Model(&model.BankTransactionUsage{}).
		Where("bank_transaction_id = ?", txnID).Count(&used).Error; err != nil {
		return false, err
	}
	if used > 0 {
		return false, nil
	}
	reviewed, err := s.repo.PaymentReviewExists(ctx, txnID)
	return !reviewed, err
}

// payInvoice ghi nhận hoá đơn đã trả bằng giao dịch bankTxnID lúc paidAt (một transaction), rồi báo đối tác.
// allowCancelled chỉ dành cho admin xử lý hàng đối soát.
func (s *PlatformFeeService) payInvoice(ctx context.Context, invoiceID uuid.UUID, bankTxnID string, paidAt time.Time, allowCancelled bool) (*model.PlatformFeeInvoice, time.Time, error) {
	var (
		inv       *model.PlatformFeeInvoice
		paidUntil time.Time
	)
	err := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		inv, paidUntil, err = s.payInvoiceTx(tx, invoiceID, bankTxnID, paidAt, allowCancelled)
		return err
	})
	if err != nil {
		return nil, time.Time{}, err
	}
	s.afterInvoicePaid(ctx, inv, paidUntil)
	return inv, paidUntil, nil
}

// payInvoiceTx, trong transaction tx:
//  1. khoá dòng đăng ký TRƯỚC (cùng thứ tự với Assign / Unassign / createInvoice: đăng ký rồi mới tới hoá đơn, nên
//     các luồng không khoá chéo nhau);
//  2. chuyển hoá đơn sang PAID có điều kiện (chỉ PENDING; admin đối soát được phép CANCELLED) — chỉ một bên thắng;
//  3. tiêu thụ giao dịch ngân hàng (unique: một giao dịch không trả được hai khoản);
//  4. cộng dồn paid_until theo ngày neo, mở khoá, đặt lại chuỗi nhắc hạn;
//  5. huỷ mọi hoá đơn chờ khác của đăng ký (giá / kỳ của chúng không còn đúng sau lần gia hạn này).
func (s *PlatformFeeService) payInvoiceTx(tx *gorm.DB, invoiceID uuid.UUID, bankTxnID string, paidAt time.Time, allowCancelled bool) (*model.PlatformFeeInvoice, time.Time, error) {
	now := s.now()
	var inv model.PlatformFeeInvoice
	if err := tx.First(&inv, "id = ?", invoiceID).Error; err != nil {
		return nil, time.Time{}, err
	}
	if inv.Status == model.PlatformInvoicePaid {
		return nil, time.Time{}, errPlatformFeeInvoiceProcessed
	}
	sub, err := repository.LockSubscriptionTx(tx, inv.SubscriptionID)
	if errors.Is(err, gorm.ErrRecordNotFound) && allowCancelled {
		// Admin đối soát hoá đơn của đăng ký đã bị bỏ áp rồi gán lại: cộng vào đăng ký hiện tại của cùng chủ.
		var current model.PlatformSubscription
		err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&current, "owner_type = ? AND owner_id = ?", inv.OwnerType, inv.OwnerID).Error
		sub = &current
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, time.Time{}, ErrPlatformFeeSubNotFound
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	payable := []string{model.PlatformInvoicePending}
	if allowCancelled {
		payable = append(payable, model.PlatformInvoiceCancelled)
	}
	guard := tx.Model(&model.PlatformFeeInvoice{}).Where("id = ? AND status IN ?", invoiceID, payable).
		Updates(map[string]any{"status": model.PlatformInvoicePaid, "paid_at": paidAt, "bank_transaction_id": bankTxnID,
			"subscription_id": sub.ID})
	if guard.Error != nil {
		return nil, time.Time{}, guard.Error
	}
	if guard.RowsAffected == 0 {
		return nil, time.Time{}, errPlatformFeeInvoiceProcessed
	}
	if err := tx.Create(&model.BankTransactionUsage{BankTransactionID: bankTxnID,
		ReferenceType: model.BankTransactionReferencePlatformInvoice, ReferenceID: invoiceID}).Error; err != nil {
		if isUniqueViolation(err) {
			return nil, time.Time{}, errPlatformFeeTxnUsed
		}
		return nil, time.Time{}, err
	}
	anchor := 0
	if sub.AnchorDay != nil {
		anchor = *sub.AnchorDay
	}
	start, end, anchor := extendPaidUntil(sub.PaidUntil, paidAt, now, inv.Months, anchor)
	if err := tx.Model(&model.PlatformSubscription{}).Where("id = ?", sub.ID).Updates(map[string]any{
		"paid_until": end, "anchor_day": anchor, "status": model.PlatformSubscriptionActive, "locked_at": nil,
		"notice_paid_until": nil, "notice_level": nil,
	}).Error; err != nil {
		return nil, time.Time{}, err
	}
	if err := tx.Model(&model.PlatformFeeInvoice{}).Where("id = ?", inv.ID).
		Updates(map[string]any{"period_start": start, "period_end": end}).Error; err != nil {
		return nil, time.Time{}, err
	}
	if err := repository.CancelPendingInvoicesTx(tx, model.PlatformInvoiceCancelSuperseded, now,
		"subscription_id = ? AND id <> ?", sub.ID, inv.ID); err != nil {
		return nil, time.Time{}, err
	}
	inv.SubscriptionID = sub.ID
	inv.Status = model.PlatformInvoicePaid
	inv.PaidAt = &paidAt
	inv.BankTransactionID = &bankTxnID
	inv.PeriodStart, inv.PeriodEnd = &start, &end
	return &inv, end, nil
}

// afterInvoicePaid — sau commit: bỏ cache khoá, báo đối tác qua kênh thanh toán dùng chung (socket payment_status để
// hộp thoại QR đang mở cập nhật ngay + thông báo in-app payment_success). Gọi đúng một lần cho mỗi hoá đơn: chỉ bên
// thắng khoá ghi PAID mới tới đây.
func (s *PlatformFeeService) afterInvoicePaid(ctx context.Context, inv *model.PlatformFeeInvoice, paidUntil time.Time) {
	s.lock.Invalidate(inv.OwnerType, inv.OwnerID)
	sub, err := s.repo.GetSubscription(ctx, inv.SubscriptionID)
	if err != nil || sub == nil {
		return
	}
	title := "Đã nhận phí sàn"
	content := fmt.Sprintf("Đã nhận %s phí sàn (%s). Hạn mới: %s.", platformFeeVND(inv.Amount), platformFeePeriodLabel(inv.Period),
		formatPlatformFeeDate(paidUntil))
	if s.completionNotifier == nil {
		s.notifyOwnerTyped(ctx, sub, "payment_success", title, content, &inv.ID)
		return
	}
	paidAt := s.now()
	if inv.PaidAt != nil {
		paidAt = *inv.PaidAt
	}
	s.completionNotifier.Notify(PaymentCompleted{Kind: PaymentKindPlatformFeeInvoice, ReferenceID: inv.ID, Amount: inv.Amount,
		PaidAt: paidAt, Recipients: s.platformFeeRecipients(ctx, sub), Title: title, Content: content})
}
