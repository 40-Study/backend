package service

// Hàng đối soát phí sàn: khoản chuyển nhắc mã hoá đơn nhưng không được tự ghi nhận (hoá đơn đã huỷ / hết hạn, sai số
// tiền, chủ không còn đăng ký). Hệ thống không bao giờ tự cộng hạn cho các khoản này; admin được báo và quyết định cộng
// hạn (ghi nhận hoá đơn theo kỳ của nó) hoặc đã hoàn tiền. Cả hai đều tiêu thụ giao dịch ngân hàng để nó không trả được
// khoản nào khác.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/grpc"
	"study.com/v1/internal/model"
)

var (
	ErrPlatformFeeReviewNotFound = apperr.NotFound("Không tìm thấy khoản chuyển cần đối soát.")
	ErrPlatformFeeReviewResolved = apperr.ConflictCode("PLATFORM_FEE_REVIEW_RESOLVED", "Khoản chuyển này đã được xử lý.")
	ErrPlatformFeeReviewTxnUsed  = apperr.ConflictCode("PLATFORM_FEE_TXN_USED",
		"Giao dịch này đã được ghi nhận cho một hoá đơn, không xử lý đối soát được nữa. Kiểm tra lại hoá đơn của đối tác.")
	ErrPlatformFeeReviewPaid = apperr.ConflictCode("PLATFORM_FEE_INVOICE_ALREADY_PAID",
		"Hoá đơn này đã được trả bằng khoản chuyển khác, không cộng hạn lần nữa. Hãy hoàn tiền khoản chuyển này.")
)

// reviewResponse ghi các khoản chuyển vào hàng đối soát rồi trả hoá đơn (không đổi) kèm cờ review_pending.
func (s *PlatformFeeService) reviewResponse(ctx context.Context, inv *model.PlatformFeeInvoice, txns []grpc.BankTransaction, reason string) (*dto.PlatformFeeInvoiceResponse, error) {
	pending := s.recordReviews(ctx, inv, txns, reason)
	out := platformFeeInvoiceResponse(inv)
	out.ReviewPending = pending
	return out, nil
}

// recordReviews ghi mỗi khoản chuyển chưa dùng vào hàng đối soát (mỗi giao dịch một lần) và báo admin khi có mục mới.
// Trả true khi hoá đơn có ít nhất một khoản đang chờ đối soát. Lỗi chỉ ghi log: đây là đường báo động, không được
// làm hỏng kết quả kiểm tra.
func (s *PlatformFeeService) recordReviews(ctx context.Context, inv *model.PlatformFeeInvoice, txns []grpc.BankTransaction, reason string) bool {
	pending, created := false, 0
	for _, t := range txns {
		if t.TransactionID == "" {
			continue
		}
		var used int64
		if err := s.repo.DB().WithContext(ctx).Model(&model.BankTransactionUsage{}).
			Where("bank_transaction_id = ?", t.TransactionID).Count(&used).Error; err != nil || used > 0 {
			continue
		}
		amount, err := decimal.NewFromString(t.Amount)
		if err != nil {
			amount = decimal.Zero
		}
		rv := &model.PlatformFeePaymentReview{InvoiceID: inv.ID, OwnerType: inv.OwnerType, OwnerID: inv.OwnerID,
			BankTransactionID: t.TransactionID, Amount: amount, Reason: reason, Status: model.PlatformPaymentReviewOpen}
		if at, ok := parseBankTransactionDate(t.TransactionDate); ok {
			rv.TransactionAt = &at
		}
		ok, err := s.repo.CreatePaymentReview(ctx, rv)
		if err != nil {
			log.Printf("[PLATFORM-FEE] ghi khoản cần đối soát (hoá đơn %s) lỗi: %v", inv.ID, err)
			continue
		}
		pending = true
		if ok {
			created++
		}
	}
	if created > 0 {
		log.Printf("[PLATFORM-FEE] hoá đơn %s: %d khoản chuyển cần admin đối soát (%s)", inv.ID, created, reason)
		s.notifyAdminsReview(ctx, inv, created, reason)
	}
	return pending
}

func (s *PlatformFeeService) notifyAdminsReview(ctx context.Context, inv *model.PlatformFeeInvoice, count int, reason string) {
	if s.notifications == nil {
		return
	}
	admins, err := s.repo.SystemAdminUserIDs(ctx)
	if err != nil || len(admins) == 0 {
		if err != nil {
			log.Printf("[PLATFORM-FEE] tra admin hệ thống lỗi: %v", err)
		}
		return
	}
	why := map[string]string{
		model.PlatformPaymentReviewInvoiceCancelled: "hoá đơn đã huỷ / hết hạn",
		model.PlatformPaymentReviewAmountMismatch:   "số tiền không khớp hoá đơn",
		model.PlatformPaymentReviewNoSubscription:   "đối tác không còn bị áp phí sàn",
		model.PlatformPaymentReviewDuplicate:        "hoá đơn đã được trả bằng khoản chuyển khác",
	}[reason]
	refType, refID := "platform_fee_invoice", inv.ID
	if err := s.notifications.SendNotification(dto.CreateNotificationDTO{
		Title: "Phí sàn: khoản chuyển cần đối soát",
		Content: fmt.Sprintf("%d khoản chuyển theo mã %s (%s) không được tự ghi nhận vì %s. Vào Phí sàn > Đối soát để cộng hạn hoặc hoàn tiền.",
			count, inv.PaymentCode, s.ownerName(ctx, inv.OwnerType, inv.OwnerID), why),
		NotificationType: "system", ReferenceType: &refType, ReferenceID: &refID, UserIDs: admins}); err != nil {
		log.Printf("[PLATFORM-FEE] báo admin khoản cần đối soát lỗi: %v", err)
	}
}

// ListPaymentReviews — admin: khoản chuyển cần đối soát (status "" | OPEN | RESOLVED).
func (s *PlatformFeeService) ListPaymentReviews(ctx context.Context, status string, page, pageSize int) (*dto.PlatformFeePaymentReviewListResponse, error) {
	page, pageSize = normalizePlatformFeePage(page, pageSize)
	rows, total, err := s.repo.ListPaymentReviews(ctx, status, page, pageSize)
	if err != nil {
		return nil, err
	}
	out := &dto.PlatformFeePaymentReviewListResponse{Items: make([]dto.PlatformFeePaymentReviewResponse, 0, len(rows)), Total: total, Page: page, PageSize: pageSize}
	for i := range rows {
		out.Items = append(out.Items, s.paymentReviewResponse(ctx, &rows[i]))
	}
	return out, nil
}

// ResolvePaymentReview — admin xử lý một khoản chuyển: EXTEND ghi nhận hoá đơn (kể cả đã huỷ) bằng giao dịch này và
// cộng hạn theo kỳ của hoá đơn; REFUND chỉ đóng mục và tiêu thụ giao dịch. Một transaction, khoá mục đối soát trước.
func (s *PlatformFeeService) ResolvePaymentReview(ctx context.Context, actorID, id uuid.UUID, req dto.PlatformFeeResolveReviewRequest) (*dto.PlatformFeePaymentReviewResponse, error) {
	var (
		rv        model.PlatformFeePaymentReview
		paid      *model.PlatformFeeInvoice
		paidUntil time.Time
	)
	now := s.now()
	err := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&rv, "id = ?", id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPlatformFeeReviewNotFound
			}
			return err
		}
		if rv.Status != model.PlatformPaymentReviewOpen {
			return ErrPlatformFeeReviewResolved
		}
		switch req.Action {
		case model.PlatformPaymentReviewExtend:
			paidAt := now
			if rv.TransactionAt != nil && rv.TransactionAt.Before(now) {
				paidAt = *rv.TransactionAt
			}
			var err error
			paid, paidUntil, err = s.payInvoiceTx(tx, rv.InvoiceID, rv.BankTransactionID, paidAt, true)
			if errors.Is(err, errPlatformFeeInvoiceProcessed) {
				return ErrPlatformFeeReviewPaid
			}
			if errors.Is(err, errPlatformFeeTxnUsed) {
				return ErrPlatformFeeReviewTxnUsed
			}
			if err != nil {
				return err
			}
		case model.PlatformPaymentReviewRefund:
			// Giao dịch đã có dòng sử dụng nghĩa là nó đã được ghi nhận ở đâu đó (vd trả hoá đơn qua đường tranh chấp):
			// không được đóng mục là "đã hoàn tiền" cho khoản tiền thực ra đã được cộng hạn.
			if err := tx.Create(&model.BankTransactionUsage{BankTransactionID: rv.BankTransactionID,
				ReferenceType: model.BankTransactionReferencePlatformInvoice, ReferenceID: rv.InvoiceID}).Error; err != nil {
				if errors.Is(err, gorm.ErrDuplicatedKey) {
					return ErrPlatformFeeReviewTxnUsed
				}
				return err
			}
		default:
			return apperr.BadRequestCode("PLATFORM_FEE_REVIEW_ACTION", "Hành động phải là EXTEND hoặc REFUND.")
		}
		action := req.Action
		rv.Status, rv.Resolution, rv.Note, rv.ResolvedBy, rv.ResolvedAt = model.PlatformPaymentReviewResolved, &action, req.Note, &actorID, &now
		return tx.Save(&rv).Error
	})
	if err != nil {
		return nil, err
	}
	log.Printf("[ADMIN-ACTION] user=%s xử lý khoản đối soát phí sàn %s (hoá đơn %s): %s", actorID, rv.ID, rv.InvoiceID, req.Action)
	if paid != nil {
		s.afterInvoicePaid(ctx, paid, paidUntil)
	}
	out := s.paymentReviewResponse(ctx, &rv)
	return &out, nil
}

func (s *PlatformFeeService) paymentReviewResponse(ctx context.Context, rv *model.PlatformFeePaymentReview) dto.PlatformFeePaymentReviewResponse {
	out := dto.PlatformFeePaymentReviewResponse{ID: rv.ID, InvoiceID: rv.InvoiceID, OwnerType: rv.OwnerType, OwnerID: rv.OwnerID,
		OwnerName: s.ownerName(ctx, rv.OwnerType, rv.OwnerID), BankTransactionID: rv.BankTransactionID, Amount: rv.Amount,
		TransactionAt: rv.TransactionAt, Reason: rv.Reason, Status: rv.Status, Resolution: rv.Resolution, Note: rv.Note,
		ResolvedBy: rv.ResolvedBy, ResolvedAt: rv.ResolvedAt, CreatedAt: rv.CreatedAt}
	if inv, err := s.repo.GetInvoice(ctx, rv.InvoiceID); err == nil && inv != nil {
		out.PaymentCode, out.InvoiceStatus, out.InvoiceAmount = inv.PaymentCode, inv.Status, inv.Amount
	}
	return out
}
