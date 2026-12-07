package service

// Phí sàn theo kỳ: mức phí (admin), gán mức cho giảng viên / tổ chức (admin), xem mức và hoá đơn của mình, tạo hoá
// đơn cho kỳ chọn (đối tác). Thanh toán hoá đơn ở platform_fee_payment.go, job kỳ ở platform_fee_period_job.go.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

// platformFeeFirstDueDefault — hạn kỳ đầu khi admin gán mức mà không chọn ngày: đủ 30 ngày báo trước đã chốt.
const platformFeeFirstDueDefault = 30 * 24 * time.Hour

var (
	ErrPlatformFeeTierNotFound = apperr.NotFound("Không tìm thấy mức phí sàn.")
	ErrPlatformFeeTierInactive = apperr.BadRequestCode("PLATFORM_FEE_TIER_INACTIVE", "Mức phí này đã ngừng áp dụng.")
	ErrPlatformFeeTierTarget   = apperr.BadRequestCode("PLATFORM_FEE_TIER_TARGET", "Mức phí không dành cho loại đối tác này (giảng viên / trung tâm).")
	ErrPlatformFeeTierInUse    = apperr.ConflictCode("PLATFORM_FEE_TIER_IN_USE", "Mức phí đang được gán cho đối tác, hãy chuyển họ sang mức khác trước khi xoá.")
	ErrPlatformFeeOwnerMissing = apperr.NotFound("Không tìm thấy giảng viên / trung tâm.")
	ErrPlatformFeeNotEnforced  = apperr.NotFound("Bạn chưa được gán mức phí sàn nên chưa cần đóng phí.")
	ErrPlatformFeeSubNotFound  = &apperr.KnownError{Status: 404, Code: "PLATFORM_FEE_SUBSCRIPTION_NOT_FOUND", Message: "Không tìm thấy đăng ký phí sàn."}
	ErrPlatformFeeInvoiceNF    = apperr.NotFound("Không tìm thấy hoá đơn phí sàn.")
	ErrPlatformFeeBadPaidUntil = apperr.BadRequestCode("PLATFORM_FEE_INVALID_DUE", "Hạn đóng phí phải ở tương lai.")
	// ErrPlatformFeeShortNotice — luật đã chốt: đối tác được báo trước ít nhất 30 ngày trước khi bị khoá.
	ErrPlatformFeeShortNotice = apperr.BadRequestCode("PLATFORM_FEE_SHORT_NOTICE",
		"Hạn đóng phí phải cách hôm nay ít nhất 30 ngày (luật báo trước 30 ngày). Chọn \"cho phép hạn ngắn\" nếu thật sự cần.")
	ErrPlatformFeeNotPartner = apperr.ForbiddenCode("PLATFORM_FEE_NOT_PARTNER", "Chỉ giảng viên hoặc người được giao quản lý phí sàn của trung tâm mới xem / đóng được phí sàn.")
)

// platformFeeNotifications — phần NotificationService dùng ở đây.
type platformFeeNotifications interface {
	SendNotification(req dto.CreateNotificationDTO) error
}

type PlatformFeeService struct {
	repo          *repository.PlatformFeeRepository
	lock          *PlatformFeeLock
	bank          TransactionServiceInterface
	notifications platformFeeNotifications
	now           func() time.Time
	// completionNotifier: socket payment_status + thông báo in-app khi hoá đơn được trả (dùng chung với đơn hàng, nạp
	// xu). nil = chỉ gửi thông báo in-app trực tiếp.
	completionNotifier *PaymentCompletionNotifier
}

// NewPlatformFeeService: bank nil = chưa cấu hình tra cứu ngân hàng (kiểm tra thanh toán trả 503).
func NewPlatformFeeService(repo *repository.PlatformFeeRepository, lock *PlatformFeeLock, bank TransactionServiceInterface, notifications platformFeeNotifications) *PlatformFeeService {
	return &PlatformFeeService{repo: repo, lock: lock, bank: bank, notifications: notifications, now: time.Now}
}

// SetCompletionNotifier nối kênh báo thanh toán hoàn tất dùng chung (gọi một lần lúc khởi tạo).
func (s *PlatformFeeService) SetCompletionNotifier(n *PaymentCompletionNotifier) {
	s.completionNotifier = n
}

// PlatformFeeOwner — đối tác đang thao tác (suy từ vai đang chọn trong token).
type PlatformFeeOwner struct {
	Type string
	ID   uuid.UUID
}

// ResolvePlatformFeeOwner: vai TEACHER -> giảng viên là chính user; vai khác -> tổ chức feeOrgID nếu có. feeOrgID PHẢI là
// tổ chức đang chọn mà user đã được kiểm quyền phí sàn qua org role (middleware.PlatformFeeOrgAccess: ORG_PLATFORM_FEE_MANAGE
// để đóng, thêm ORG_FINANCE_VIEW để xem), không phải active_org_id thô của token. nil = không có phí sàn tổ chức.
func ResolvePlatformFeeOwner(activeRole string, userID uuid.UUID, feeOrgID *uuid.UUID) (PlatformFeeOwner, error) {
	if strings.ToUpper(strings.TrimSpace(activeRole)) == "TEACHER" {
		return PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: userID}, nil
	}
	if feeOrgID != nil && *feeOrgID != uuid.Nil {
		return PlatformFeeOwner{Type: model.PlatformFeeTargetOrg, ID: *feeOrgID}, nil
	}
	return PlatformFeeOwner{}, ErrPlatformFeeNotPartner
}

// ===== Mức phí (admin) =====

func (s *PlatformFeeService) ListTiers(ctx context.Context, target string, activeOnly bool) ([]dto.PlatformFeeTierResponse, error) {
	tiers, err := s.repo.ListTiers(ctx, target, activeOnly)
	if err != nil {
		return nil, err
	}
	counts, err := s.repo.CountSubscriptionsByTier(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]dto.PlatformFeeTierResponse, 0, len(tiers))
	for i := range tiers {
		r := platformFeeTierResponse(&tiers[i])
		n := counts[tiers[i].ID]
		r.SubscriptionCount = &n
		out = append(out, *r)
	}
	return out, nil
}

func (s *PlatformFeeService) CreateTier(ctx context.Context, req dto.PlatformFeeTierRequest) (*dto.PlatformFeeTierResponse, error) {
	if err := validatePlatformFeePrices(req.MonthlyPrice, req.QuarterlyPrice, req.YearlyPrice); err != nil {
		return nil, err
	}
	tier := model.PlatformFeeTier{
		Target: req.Target, Name: strings.TrimSpace(req.Name), Scale: strings.TrimSpace(req.Scale), Description: req.Description,
		MonthlyPrice: req.MonthlyPrice, QuarterlyPrice: req.QuarterlyPrice, YearlyPrice: req.YearlyPrice, IsActive: true,
	}
	if req.IsActive != nil {
		tier.IsActive = *req.IsActive
	}
	if err := s.repo.DB().WithContext(ctx).Create(&tier).Error; err != nil {
		return nil, err
	}
	return platformFeeTierResponse(&tier), nil
}

// UpdateTier sửa mức phí. Không đổi được đối tượng (target) khi mức đang được gán: đăng ký của giảng viên không được
// trỏ sang mức của trung tâm. Đổi giá thì hoá đơn đang chờ của mức bị huỷ (lý do TIER_CHANGED): đối tác tạo hoá đơn
// mới theo giá mới, không trả được theo giá cũ.
func (s *PlatformFeeService) UpdateTier(ctx context.Context, id uuid.UUID, req dto.PlatformFeeTierRequest) (*dto.PlatformFeeTierResponse, error) {
	if err := validatePlatformFeePrices(req.MonthlyPrice, req.QuarterlyPrice, req.YearlyPrice); err != nil {
		return nil, err
	}
	tier, err := s.repo.GetTier(ctx, id)
	if err != nil {
		return nil, err
	}
	if tier == nil {
		return nil, ErrPlatformFeeTierNotFound
	}
	if tier.Target != req.Target {
		counts, err := s.repo.CountSubscriptionsByTier(ctx)
		if err != nil {
			return nil, err
		}
		if counts[id] > 0 {
			return nil, ErrPlatformFeeTierTarget
		}
	}
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Đọc lại dưới khoá dòng: so giá với bản đang lưu và chặn hoá đơn mới đọc giá cũ (createInvoice khoá FOR SHARE).
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(tier, "id = ?", id).Error; err != nil {
			return err
		}
		repriced := !tier.MonthlyPrice.Equal(req.MonthlyPrice) || !tier.QuarterlyPrice.Equal(req.QuarterlyPrice) || !tier.YearlyPrice.Equal(req.YearlyPrice)
		tier.Target, tier.Name, tier.Scale, tier.Description = req.Target, strings.TrimSpace(req.Name), strings.TrimSpace(req.Scale), req.Description
		tier.MonthlyPrice, tier.QuarterlyPrice, tier.YearlyPrice = req.MonthlyPrice, req.QuarterlyPrice, req.YearlyPrice
		if req.IsActive != nil {
			tier.IsActive = *req.IsActive
		}
		if err := tx.Save(tier).Error; err != nil {
			return err
		}
		if !repriced {
			return nil
		}
		return repository.CancelPendingInvoicesTx(tx, model.PlatformInvoiceCancelTierChanged, s.now(), "tier_id = ?", tier.ID)
	})
	if err != nil {
		return nil, err
	}
	return platformFeeTierResponse(tier), nil
}

// DeleteTier xoá mềm mức phí chưa gán cho ai.
func (s *PlatformFeeService) DeleteTier(ctx context.Context, id uuid.UUID) error {
	tier, err := s.repo.GetTier(ctx, id)
	if err != nil {
		return err
	}
	if tier == nil {
		return ErrPlatformFeeTierNotFound
	}
	counts, err := s.repo.CountSubscriptionsByTier(ctx)
	if err != nil {
		return err
	}
	if counts[id] > 0 {
		return ErrPlatformFeeTierInUse
	}
	return s.repo.DB().WithContext(ctx).Delete(tier).Error
}

// ===== Gán mức (admin) =====

// Assign gán hoặc đổi mức cho một đối tác. Gán lần đầu: hạn kỳ đầu = paid_until gửi lên, mặc định now + 30 ngày
// (không có dùng thử: đây là thời gian báo trước, đối tác phải trả trước hạn này để không bị khoá). Đổi mức: giữ hạn đã
// trả, chỉ đổi khi admin gửi paid_until. Hoá đơn đang chờ của mức cũ bị huỷ (giá không còn đúng); hoá đơn đã trả giữ.
//
// Luật báo trước 30 ngày: hạn gán lần đầu, hoặc hạn bị rút ngắn, phải >= now + 30 ngày, trừ khi admin gửi
// force_short_notice (handler ghi nhật ký quản trị). Gia hạn thêm (kể cả cho đối tác đang bị khoá) không bị giới hạn.
// Thông báo "đã gán mức" đã nêu hạn nên được tính là mốc nhắc tương ứng: đối tác không nhận thêm mốc 30 ngày trùng lặp.
func (s *PlatformFeeService) Assign(ctx context.Context, actorID uuid.UUID, req dto.PlatformFeeAssignRequest) (*dto.PlatformSubscriptionResponse, error) {
	now := s.now()
	period := req.Period
	if period == "" {
		period = model.PlatformFeePeriodMonthly
	}
	if _, err := platformFeePeriodMonths(period); err != nil {
		return nil, err
	}
	if req.PaidUntil != nil && !req.PaidUntil.After(now) {
		return nil, ErrPlatformFeeBadPaidUntil
	}
	shortNotice := req.PaidUntil != nil && req.PaidUntil.Before(now.Add(platformFeeFirstDueDefault))
	tier, err := s.repo.GetTier(ctx, req.TierID)
	if err != nil {
		return nil, err
	}
	if tier == nil {
		return nil, ErrPlatformFeeTierNotFound
	}
	if !tier.IsActive {
		return nil, ErrPlatformFeeTierInactive
	}
	if tier.Target != req.OwnerType {
		return nil, ErrPlatformFeeTierTarget
	}
	exists, err := s.repo.OwnerExists(ctx, req.OwnerType, req.OwnerID)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrPlatformFeeOwnerMissing
	}

	var subID uuid.UUID
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var sub model.PlatformSubscription
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&sub, "owner_type = ? AND owner_id = ?", req.OwnerType, req.OwnerID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if shortNotice && !req.ForceShortNotice {
				return ErrPlatformFeeShortNotice
			}
			paidUntil := now.Add(platformFeeFirstDueDefault)
			if req.PaidUntil != nil {
				paidUntil = *req.PaidUntil
			}
			sub = model.PlatformSubscription{OwnerType: req.OwnerType, OwnerID: req.OwnerID, TierID: tier.ID, Period: period,
				Status: model.PlatformSubscriptionActive, PaidUntil: paidUntil, AssignedBy: &actorID}
			if err := tx.Create(&sub).Error; err != nil {
				return err
			}
			subID = sub.ID
			return nil
		}
		if err != nil {
			return err
		}
		oldTierID := sub.TierID
		if shortNotice && req.PaidUntil.Before(sub.PaidUntil) && !req.ForceShortNotice {
			return ErrPlatformFeeShortNotice
		}
		updates := map[string]any{"tier_id": tier.ID, "period": period, "assigned_by": actorID}
		if req.PaidUntil != nil {
			// Admin đặt hạn mới: neo chu kỳ theo hạn mới.
			updates["anchor_day"] = nil
			updates["paid_until"] = *req.PaidUntil
			updates["status"] = model.PlatformSubscriptionActive
			updates["locked_at"] = nil
		}
		if err := tx.Model(&sub).Updates(updates).Error; err != nil {
			return err
		}
		if oldTierID != tier.ID {
			if err := repository.CancelPendingInvoicesTx(tx, model.PlatformInvoiceCancelTierChanged, now, "subscription_id = ?", sub.ID); err != nil {
				return err
			}
		}
		subID = sub.ID
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.lock.Invalidate(req.OwnerType, req.OwnerID)
	sub, err := s.repo.GetSubscription(ctx, subID)
	if err != nil {
		return nil, err
	}
	content := fmt.Sprintf("Mức phí sàn của bạn: %s. Hạn đóng phí: %s. Vào trang Phí sàn để chọn kỳ và thanh toán.",
		tier.Name, formatPlatformFeeDate(sub.PaidUntil))
	if level := platformFeeNoticeLevel(platformFeeDaysLeft(sub.PaidUntil, now), false); level >= 0 && s.claimNotice(ctx, sub, level) {
		content += fmt.Sprintf(" Còn %d ngày; hết hạn mà chưa đóng phí thì tài khoản bị khoá và học viên không học được.",
			platformFeeDaysLeft(sub.PaidUntil, now))
	}
	s.notifyOwner(ctx, sub, "Phí sàn: bạn đã được gán mức phí", content)
	return s.subscriptionResponse(ctx, sub)
}

// Unassign bỏ áp phí sàn cho đối tác (không còn bị khoá). Hoá đơn đang chờ bị huỷ (lý do UNASSIGNED; tiền tới sau đó
// theo mã cũ vào hàng đối soát); lịch sử hoá đơn đã trả giữ. Khoá dòng đăng ký TRƯỚC rồi mới đụng hoá đơn — cùng thứ tự
// với payInvoiceTx — nên chạy song song với job đối chiếu không deadlock.
func (s *PlatformFeeService) Unassign(ctx context.Context, subID uuid.UUID) error {
	var sub *model.PlatformSubscription
	err := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		sub, err = repository.LockSubscriptionTx(tx, subID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrPlatformFeeSubNotFound
		}
		if err != nil {
			return err
		}
		if err := repository.CancelPendingInvoicesTx(tx, model.PlatformInvoiceCancelUnassigned, s.now(), "subscription_id = ?", sub.ID); err != nil {
			return err
		}
		return tx.Delete(&model.PlatformSubscription{}, "id = ?", sub.ID).Error
	})
	if err != nil {
		return err
	}
	s.lock.Invalidate(sub.OwnerType, sub.OwnerID)
	return nil
}

// ListSubscriptions — admin: state = "" | active | expiring | expired; withinDays cho "expiring" (mặc định 30).
func (s *PlatformFeeService) ListSubscriptions(ctx context.Context, ownerType, state string, withinDays, page, pageSize int) (*dto.PlatformSubscriptionListResponse, error) {
	page, pageSize = normalizePlatformFeePage(page, pageSize)
	if withinDays <= 0 {
		withinDays = 30
	}
	subs, total, err := s.repo.ListSubscriptions(ctx, repository.SubscriptionFilter{OwnerType: ownerType, State: state,
		WithinDays: withinDays, Now: s.now(), Page: page, PageSize: pageSize})
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(subs))
	for i := range subs {
		ids[i] = subs[i].ID
	}
	pending, err := s.repo.CountPendingInvoices(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := &dto.PlatformSubscriptionListResponse{Items: make([]dto.PlatformSubscriptionResponse, 0, len(subs)), Total: total, Page: page, PageSize: pageSize}
	for i := range subs {
		r := s.subscriptionResponseWith(ctx, &subs[i], pending[subs[i].ID])
		out.Items = append(out.Items, *r)
	}
	return out, nil
}

// ListInvoicesAdmin — admin xem hoá đơn của một đăng ký (subID nil = mọi đăng ký).
func (s *PlatformFeeService) ListInvoicesAdmin(ctx context.Context, subID *uuid.UUID, status string, page, pageSize int) (*dto.PlatformFeeInvoiceListResponse, error) {
	page, pageSize = normalizePlatformFeePage(page, pageSize)
	invs, total, err := s.repo.ListInvoices(ctx, subID, status, page, pageSize)
	if err != nil {
		return nil, err
	}
	out := platformFeeInvoiceList(invs, total, page, pageSize)
	// Admin cần biết hoá đơn của ai; một đối tác thường có nhiều hoá đơn trong trang nên tra tên một lần cho mỗi đối tác.
	names := map[uuid.UUID]string{}
	for i := range out.Items {
		owner := out.Items[i].OwnerID
		name, ok := names[owner]
		if !ok {
			name = s.ownerName(ctx, out.Items[i].OwnerType, owner)
			names[owner] = name
		}
		out.Items[i].OwnerName = name
	}
	return out, nil
}

// ===== Đối tác =====

// My — mức phí, hạn, trạng thái khoá của đối tác đang đăng nhập.
func (s *PlatformFeeService) My(ctx context.Context, owner PlatformFeeOwner) (*dto.PlatformFeeMyResponse, error) {
	out := &dto.PlatformFeeMyResponse{OwnerType: owner.Type, OwnerID: owner.ID, OwnerName: s.ownerName(ctx, owner.Type, owner.ID)}
	sub, err := s.repo.GetSubscriptionByOwner(ctx, owner.Type, owner.ID)
	if err != nil {
		return nil, err
	}
	if sub == nil {
		return out, nil
	}
	out.Enforced = true
	out.Subscription, err = s.subscriptionResponse(ctx, sub)
	return out, err
}

func (s *PlatformFeeService) MyInvoices(ctx context.Context, owner PlatformFeeOwner, status string, page, pageSize int) (*dto.PlatformFeeInvoiceListResponse, error) {
	page, pageSize = normalizePlatformFeePage(page, pageSize)
	sub, err := s.repo.GetSubscriptionByOwner(ctx, owner.Type, owner.ID)
	if err != nil {
		return nil, err
	}
	if sub == nil {
		return &dto.PlatformFeeInvoiceListResponse{Items: []dto.PlatformFeeInvoiceResponse{}, Page: page, PageSize: pageSize}, nil
	}
	invs, total, err := s.repo.ListInvoices(ctx, &sub.ID, status, page, pageSize)
	if err != nil {
		return nil, err
	}
	out := platformFeeInvoiceList(invs, total, page, pageSize)
	// Tiền chuyển vào hoá đơn đã huỷ / sai số tiền chờ admin đối soát: đối tác phải thấy tiền đã tới, không chỉ "Đã huỷ".
	ids := make([]uuid.UUID, len(invs))
	for i := range invs {
		ids[i] = invs[i].ID
	}
	open, err := s.repo.InvoicesWithOpenReview(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range out.Items {
		out.Items[i].ReviewPending = open[out.Items[i].ID]
	}
	return out, nil
}

// CreateInvoice tạo (hoặc trả lại) hoá đơn đang chờ cho kỳ chọn. Mỗi đăng ký chỉ có tối đa một hoá đơn chờ còn hạn trả
// cho mỗi kỳ (khoá dòng đăng ký khi tạo), nên bấm nhiều lần không sinh nhiều mã thanh toán.
func (s *PlatformFeeService) CreateInvoice(ctx context.Context, owner PlatformFeeOwner, actorID uuid.UUID, period string) (*dto.PlatformFeeInvoiceResponse, error) {
	sub, err := s.repo.GetSubscriptionByOwner(ctx, owner.Type, owner.ID)
	if err != nil {
		return nil, err
	}
	if sub == nil {
		return nil, ErrPlatformFeeNotEnforced
	}
	inv, _, err := s.createInvoice(ctx, sub.ID, period, &actorID)
	if err != nil {
		return nil, err
	}
	return platformFeeInvoiceResponse(inv), nil
}

// createInvoice — dùng chung cho đối tác và job kỳ (createdBy nil). Trả hoá đơn chờ sẵn có của kỳ nếu có.
func (s *PlatformFeeService) createInvoice(ctx context.Context, subID uuid.UUID, period string, createdBy *uuid.UUID) (*model.PlatformFeeInvoice, bool, error) {
	months, err := platformFeePeriodMonths(period)
	if err != nil {
		return nil, false, err
	}
	var (
		inv     model.PlatformFeeInvoice
		created bool
	)
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		sub, err := repository.LockSubscriptionTx(tx, subID)
		if err != nil {
			return err
		}
		// Thứ tự khoá: đăng ký -> mức -> hoá đơn (UpdateTier: mức -> hoá đơn), nên huỷ hoá đơn quá hạn bên dưới không
		// tạo vòng chờ với việc đổi giá. FOR SHARE: đổi giá mức (UpdateTier giữ FOR UPDATE) xong trước thì đọc giá mới,
		// không thì đổi giá chờ hoá đơn này ghi xong rồi huỷ nó (TIER_CHANGED).
		var tier model.PlatformFeeTier
		if err := tx.Unscoped().Clauses(clause.Locking{Strength: "SHARE"}).First(&tier, "id = ?", sub.TierID).Error; err != nil {
			return err
		}
		now := s.now()
		// Hoá đơn chờ đã quá hạn trả của kỳ này bị huỷ (giá có thể đã cũ); chỉ dùng lại hoá đơn còn hạn.
		if err := repository.CancelPendingInvoicesTx(tx, model.PlatformInvoiceCancelExpired, now,
			"subscription_id = ? AND period = ? AND COALESCE(expires_at, created_at + interval '30 days') <= ?", sub.ID, period, now); err != nil {
			return err
		}
		if err := tx.Where("subscription_id = ? AND period = ? AND status = ?", sub.ID, period, model.PlatformInvoicePending).
			Order("created_at DESC").First(&inv).Error; err == nil {
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		amount, err := platformFeePeriodPrice(&tier, period)
		if err != nil {
			return err
		}
		if !amount.IsPositive() {
			return ErrPlatformFeeInvalidPrices
		}
		inv = model.PlatformFeeInvoice{SubscriptionID: sub.ID, OwnerType: sub.OwnerType, OwnerID: sub.OwnerID, TierID: tier.ID,
			TierName: tier.Name, Period: period, Months: months, Amount: amount, Currency: "VND",
			Status: model.PlatformInvoicePending, PaymentCode: generatePlatformFeePaymentCode(), CreatedBy: createdBy}
		expires := now.Add(repository.PlatformInvoiceTTL)
		inv.ExpiresAt = &expires
		created = true
		return tx.Create(&inv).Error
	})
	if err != nil {
		return nil, false, err
	}
	return &inv, created, nil
}

// GetMyInvoice — hoá đơn của chính đối tác (không phải của mình thì 404 như không tồn tại).
func (s *PlatformFeeService) GetMyInvoice(ctx context.Context, owner PlatformFeeOwner, id uuid.UUID) (*dto.PlatformFeeInvoiceResponse, error) {
	inv, err := s.ownInvoice(ctx, owner, id)
	if err != nil {
		return nil, err
	}
	return platformFeeInvoiceResponse(inv), nil
}

func (s *PlatformFeeService) ownInvoice(ctx context.Context, owner PlatformFeeOwner, id uuid.UUID) (*model.PlatformFeeInvoice, error) {
	inv, err := s.repo.GetInvoice(ctx, id)
	if err != nil {
		return nil, err
	}
	if inv == nil || inv.OwnerType != owner.Type || inv.OwnerID != owner.ID {
		return nil, ErrPlatformFeeInvoiceNF
	}
	return inv, nil
}

// AvailableTiers: các mức phí đang mở cho loại đối tác của owner (giảng viên thấy mức của giảng viên, tổ chức thấy mức
// của tổ chức) kèm giá từng kỳ, để đối tác xem trước khi được gán. Không trả số đối tác đang dùng mỗi mức (dữ liệu của admin).
func (s *PlatformFeeService) AvailableTiers(ctx context.Context, owner PlatformFeeOwner) ([]dto.PlatformFeeTierResponse, error) {
	tiers, err := s.repo.ListTiers(ctx, owner.Type, true)
	if err != nil {
		return nil, err
	}
	out := make([]dto.PlatformFeeTierResponse, 0, len(tiers))
	for i := range tiers {
		out = append(out, *platformFeeTierResponse(&tiers[i]))
	}
	return out, nil
}

// ===== Trình bày =====

func platformFeeTierResponse(t *model.PlatformFeeTier) *dto.PlatformFeeTierResponse {
	r := &dto.PlatformFeeTierResponse{ID: t.ID, Target: t.Target, Name: t.Name, Scale: t.Scale, Description: t.Description,
		MonthlyPrice: t.MonthlyPrice, QuarterlyPrice: t.QuarterlyPrice, YearlyPrice: t.YearlyPrice, IsActive: t.IsActive,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt}
	for _, p := range model.PlatformFeePeriods {
		months, _ := platformFeePeriodMonths(p)
		amount, _ := platformFeePeriodPrice(t, p)
		r.Options = append(r.Options, dto.PlatformFeePeriodOption{Period: p, Months: months, Amount: amount,
			MonthlyEquivalent: amount.Div(decimal.NewFromInt(int64(months))).Round(0), Saving: platformFeeSaving(t, p)})
	}
	return r
}

func (s *PlatformFeeService) subscriptionResponse(ctx context.Context, sub *model.PlatformSubscription) (*dto.PlatformSubscriptionResponse, error) {
	pending, err := s.repo.CountPendingInvoices(ctx, []uuid.UUID{sub.ID})
	if err != nil {
		return nil, err
	}
	return s.subscriptionResponseWith(ctx, sub, pending[sub.ID]), nil
}

func (s *PlatformFeeService) subscriptionResponseWith(ctx context.Context, sub *model.PlatformSubscription, pending int64) *dto.PlatformSubscriptionResponse {
	now := s.now()
	r := &dto.PlatformSubscriptionResponse{ID: sub.ID, OwnerType: sub.OwnerType, OwnerID: sub.OwnerID,
		OwnerName: s.ownerName(ctx, sub.OwnerType, sub.OwnerID), Period: sub.Period, Status: sub.Status,
		Locked: !now.Before(sub.PaidUntil), PaidUntil: sub.PaidUntil, DaysLeft: platformFeeDaysLeft(sub.PaidUntil, now),
		LockedAt: sub.LockedAt, PendingInvoices: pending, CreatedAt: sub.CreatedAt, UpdatedAt: sub.UpdatedAt}
	if r.Locked {
		r.Status = model.PlatformSubscriptionLocked
	}
	if sub.Tier != nil {
		r.Tier = platformFeeTierResponse(sub.Tier)
	}
	return r
}

func (s *PlatformFeeService) ownerName(ctx context.Context, ownerType string, id uuid.UUID) string {
	if ownerType == model.PlatformFeeTargetOrg {
		return s.repo.OrgName(ctx, id)
	}
	return s.repo.UserDisplayName(ctx, id)
}

// platformFeeDaysLeft: số ngày còn lại (làm tròn lên), 0 khi đã hết hạn.
func platformFeeDaysLeft(paidUntil, now time.Time) int {
	if !now.Before(paidUntil) {
		return 0
	}
	d := paidUntil.Sub(now)
	days := int(d / (24 * time.Hour))
	if d%(24*time.Hour) > 0 {
		days++
	}
	return days
}

func platformFeeInvoiceResponse(inv *model.PlatformFeeInvoice) *dto.PlatformFeeInvoiceResponse {
	bankName, accountNumber, accountName := bankTransferAccountInfo()
	return &dto.PlatformFeeInvoiceResponse{ID: inv.ID, SubscriptionID: inv.SubscriptionID, OwnerType: inv.OwnerType, OwnerID: inv.OwnerID,
		TierID: inv.TierID, TierName: inv.TierName, Period: inv.Period, Months: inv.Months, Amount: inv.Amount, Currency: inv.Currency,
		Status: inv.Status, PaymentCode: inv.PaymentCode,
		BankTransferInfo: &dto.BankTransferInfo{BankName: bankName, AccountNumber: accountNumber, AccountName: accountName,
			Content: "40STUDY " + inv.PaymentCode},
		CreatedAt: inv.CreatedAt, PaidAt: inv.PaidAt, PeriodStart: inv.PeriodStart, PeriodEnd: inv.PeriodEnd,
		ExpiresAt: platformFeeInvoiceExpiry(inv), CancelledAt: inv.CancelledAt, CancelReason: inv.CancelReason}
}

func platformFeeInvoiceList(invs []model.PlatformFeeInvoice, total int64, page, pageSize int) *dto.PlatformFeeInvoiceListResponse {
	out := &dto.PlatformFeeInvoiceListResponse{Items: make([]dto.PlatformFeeInvoiceResponse, 0, len(invs)), Total: total, Page: page, PageSize: pageSize}
	for i := range invs {
		out.Items = append(out.Items, *platformFeeInvoiceResponse(&invs[i]))
	}
	return out
}

func normalizePlatformFeePage(page, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	pageSize = utils.ClampPageSize(pageSize, 20, 100)
	return page, pageSize
}

func formatPlatformFeeDate(t time.Time) string {
	return t.In(bankTimeZone()).Format("02/01/2006")
}

// platformFeeVND: "1.500.000đ".
func platformFeeVND(d decimal.Decimal) string {
	s := d.Round(0).String()
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String() + "đ"
	}
	return b.String() + "đ"
}

// SearchOwners — admin tìm giảng viên / tổ chức để gán mức phí.
func (s *PlatformFeeService) SearchOwners(ctx context.Context, ownerType, q string) ([]repository.PlatformFeeOwnerCandidate, error) {
	if ownerType != model.PlatformFeeTargetTeacher && ownerType != model.PlatformFeeTargetOrg {
		return nil, apperr.BadRequestCode("PLATFORM_FEE_INVALID_TARGET", "Loại đối tác phải là TEACHER hoặc ORG.")
	}
	q = strings.TrimSpace(q)
	if len([]rune(q)) > 100 {
		q = string([]rune(q)[:100])
	}
	return s.repo.SearchOwners(ctx, ownerType, q, 20)
}
