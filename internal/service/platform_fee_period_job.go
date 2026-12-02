package service

// Job kỳ phí sàn (chạy mỗi giờ, idempotent, an toàn khi nhiều instance cùng chạy):
//   - còn <= 30 ngày tới hạn: tạo sẵn hoá đơn cho kỳ mặc định của đăng ký (nếu chưa có hoá đơn chờ cho kỳ đó);
//   - nhắc hạn theo mốc 30 ngày (đã chốt: báo trước ít nhất 30 ngày), 7 ngày, 1 ngày; mỗi mốc gửi đúng một lần cho
//     mỗi hạn paid_until (gia hạn thì chuỗi nhắc bắt đầu lại);
//   - hết hạn: ghi LOCKED + locked_at và báo khoá một lần. Bản thân việc khoá không chờ job: PlatformFeeLock tính từ
//     paid_until nên đối tác bị khoá đúng lúc hết hạn;
//   - đăng ký còn ghi LOCKED nhưng đã có hạn mới: đưa về ACTIVE.

import (
	"context"
	"fmt"
	"log"
	"time"

	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// platformFeeNoticeLevels — các mốc nhắc (số ngày trước hạn), từ xa tới gần. 0 = thông báo đã khoá.
var platformFeeNoticeLevels = []int{30, 7, 1}

const platformFeePeriodJobBatch = 500

// PlatformFeePeriodResult — số liệu một lượt job kỳ.
type PlatformFeePeriodResult struct {
	Invoices, Notices, Locked, Unlocked, Errors int
}

// platformFeeNoticeLevel: mốc nhắc phải đạt với số ngày còn lại; -1 = chưa tới mốc nào; 0 = đã hết hạn.
func platformFeeNoticeLevel(daysLeft int, locked bool) int {
	if locked {
		return 0
	}
	level := -1
	for _, l := range platformFeeNoticeLevels {
		if daysLeft <= l {
			level = l
		}
	}
	return level
}

// RunPeriodJob — một lượt job kỳ tại thời điểm now. Duyệt hết đăng ký sắp hết hạn và đăng ký hết hạn chưa xử lý theo
// trang keyset (paid_until, id), nên số đăng ký lớn không làm mốc nhắc của đăng ký ở cuối danh sách bị bỏ lỡ.
func (s *PlatformFeeService) RunPeriodJob(ctx context.Context, now time.Time) PlatformFeePeriodResult {
	var res PlatformFeePeriodResult
	horizon := now.AddDate(0, 0, platformFeeNoticeLevels[0])
	pages := []func(after *repository.SubscriptionCursor) ([]model.PlatformSubscription, error){
		func(after *repository.SubscriptionCursor) ([]model.PlatformSubscription, error) {
			return s.repo.ListExpiringSubscriptions(ctx, now, horizon, after, platformFeePeriodJobBatch)
		},
		func(after *repository.SubscriptionCursor) ([]model.PlatformSubscription, error) {
			return s.repo.ListExpiredUnprocessed(ctx, now, after, platformFeePeriodJobBatch)
		},
	}
	for _, page := range pages {
		var after *repository.SubscriptionCursor
		for {
			if ctx.Err() != nil {
				return res
			}
			subs, err := page(after)
			if err != nil {
				res.Errors++
				log.Printf("[PLATFORM-FEE-JOB] liệt kê đăng ký tới hạn lỗi: %v", err)
				break
			}
			for i := range subs {
				if ctx.Err() != nil {
					return res
				}
				s.processDueSubscription(ctx, &subs[i], now, &res)
			}
			if len(subs) < platformFeePeriodJobBatch {
				break
			}
			last := subs[len(subs)-1]
			after = &repository.SubscriptionCursor{PaidUntil: last.PaidUntil, ID: last.ID}
		}
	}

	stale, err := s.repo.ListLockedButPaid(ctx, now, platformFeePeriodJobBatch)
	if err != nil {
		res.Errors++
		log.Printf("[PLATFORM-FEE-JOB] liệt kê đăng ký cần mở khoá lỗi: %v", err)
		return res
	}
	for i := range stale {
		if err := s.repo.DB().WithContext(ctx).Model(&model.PlatformSubscription{}).
			Where("id = ? AND paid_until > ?", stale[i].ID, now).
			Updates(map[string]any{"status": model.PlatformSubscriptionActive, "locked_at": nil}).Error; err != nil {
			res.Errors++
			continue
		}
		res.Unlocked++
		s.lock.Invalidate(stale[i].OwnerType, stale[i].OwnerID)
	}
	return res
}

// processDueSubscription — một đăng ký tới hạn: tạo sẵn hoá đơn gia hạn, ghi khoá khi hết hạn, gửi mốc nhắc chưa gửi.
func (s *PlatformFeeService) processDueSubscription(ctx context.Context, sub *model.PlatformSubscription, now time.Time, res *PlatformFeePeriodResult) {
	locked := !now.Before(sub.PaidUntil)
	days := platformFeeDaysLeft(sub.PaidUntil, now)

	var invoiceAmount string
	inv, created, err := s.createInvoice(ctx, sub.ID, sub.Period, nil)
	if err != nil {
		res.Errors++
		log.Printf("[PLATFORM-FEE-JOB] tạo hoá đơn cho đăng ký %s lỗi: %v", sub.ID, err)
	} else {
		invoiceAmount = platformFeeVND(inv.Amount)
		if created {
			res.Invoices++
		}
	}

	if locked && sub.Status != model.PlatformSubscriptionLocked {
		upd := s.repo.DB().WithContext(ctx).Model(&model.PlatformSubscription{}).
			Where("id = ? AND status = ? AND paid_until <= ?", sub.ID, model.PlatformSubscriptionActive, now).
			Updates(map[string]any{"status": model.PlatformSubscriptionLocked, "locked_at": now})
		if upd.Error != nil {
			res.Errors++
			log.Printf("[PLATFORM-FEE-JOB] ghi khoá đăng ký %s lỗi: %v", sub.ID, upd.Error)
		} else if upd.RowsAffected > 0 {
			res.Locked++
			s.lock.Invalidate(sub.OwnerType, sub.OwnerID)
		}
	}

	level := platformFeeNoticeLevel(days, locked)
	if level < 0 || !s.claimNotice(ctx, sub, level) {
		return
	}
	res.Notices++
	if locked {
		s.notifyOwner(ctx, sub, "Phí sàn đã hết hạn: tài khoản tạm khoá",
			fmt.Sprintf("Phí sàn hết hạn ngày %s. Mọi chức năng giảng dạy tạm khoá và học viên tạm thời không học được. "+
				"Vào trang Phí sàn để thanh toán, tài khoản mở lại ngay khi nhận được tiền.", formatPlatformFeeDate(sub.PaidUntil)))
		return
	}
	content := fmt.Sprintf("Phí sàn của bạn hết hạn ngày %s (còn %d ngày).", formatPlatformFeeDate(sub.PaidUntil), days)
	if invoiceAmount != "" {
		content += fmt.Sprintf(" Hoá đơn gia hạn %s (%s) đã sẵn sàng ở trang Phí sàn.", platformFeePeriodLabel(sub.Period), invoiceAmount)
	}
	content += " Hết hạn mà chưa gia hạn thì tài khoản bị khoá và học viên không học được."
	s.notifyOwner(ctx, sub, fmt.Sprintf("Phí sàn sắp hết hạn (còn %d ngày)", days), content)
}

// claimNotice ghi nhận mốc nhắc level cho hạn hiện tại của sub bằng UPDATE có điều kiện; chỉ một instance thắng nên
// mỗi mốc gửi đúng một lần. Mốc đã gửi (hoặc mốc gần hơn đã gửi) thì không gửi lại; hạn đổi thì tính lại từ đầu.
func (s *PlatformFeeService) claimNotice(ctx context.Context, sub *model.PlatformSubscription, level int) bool {
	upd := s.repo.DB().WithContext(ctx).Model(&model.PlatformSubscription{}).
		Where("id = ? AND paid_until = ? AND (notice_paid_until IS NULL OR notice_paid_until <> paid_until OR notice_level IS NULL OR notice_level > ?)",
			sub.ID, sub.PaidUntil, level).
		Updates(map[string]any{"notice_paid_until": sub.PaidUntil, "notice_level": level})
	if upd.Error != nil {
		log.Printf("[PLATFORM-FEE-JOB] ghi mốc nhắc của đăng ký %s lỗi: %v", sub.ID, upd.Error)
		return false
	}
	return upd.RowsAffected > 0
}

// RunPeriodJobNow — dạng dùng cho lịch asynq.
func (s *PlatformFeeService) RunPeriodJobNow(ctx context.Context) error {
	res := s.RunPeriodJob(ctx, s.now())
	if res.Invoices+res.Notices+res.Locked+res.Unlocked+res.Errors > 0 {
		log.Printf("[PLATFORM-FEE-JOB] xong: hoá đơn mới=%d thông báo=%d khoá=%d mở khoá=%d lỗi=%d",
			res.Invoices, res.Notices, res.Locked, res.Unlocked, res.Errors)
	}
	return nil
}
