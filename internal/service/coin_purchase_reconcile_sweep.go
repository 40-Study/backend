package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

const (
	// coinSweepWindow — lượt mua xu còn chờ trong khoảng này được job nền đối chiếu. Mã nạp xu không hết hạn, nhưng người
	// chuyển khoản thật thường xong trong vài phút; lượt cũ hơn vẫn tự hoàn tất được khi người dùng bấm kiểm tra.
	coinSweepWindow = 72 * time.Hour
	// coinSweepMaxLookups — trần số lượt mỗi chu kỳ.
	coinSweepMaxLookups = 50
	// coinSweepMaxConsecutiveBankErrors — ngân hàng lỗi liên tiếp chừng này lần thì dừng lượt (chu kỳ sau thử lại).
	coinSweepMaxConsecutiveBankErrors = 3
	// coinSweepRejectedPause — lượt mua bị từ chối vì lý do không tự hết (chuyển sai số tiền, giao dịch không hợp lệ)
	// được để yên chừng này trước khi job thử lại, thay vì thử và ghi log mỗi phút suốt 72 giờ. Người dùng bấm kiểm
	// tra vẫn được đối chiếu ngay.
	coinSweepRejectedPause = 30 * time.Minute
)

// coinSweepRejections — lượt mua job nền đã gặp lỗi không do ngân hàng, và lúc được thử lại.
type coinSweepRejections struct {
	mu    sync.Mutex
	until map[uuid.UUID]time.Time
}

// paused: đang trong thời gian để yên. Dọn mục đã hết hạn.
func (r *coinSweepRejections) paused(id uuid.UUID, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	until, ok := r.until[id]
	if ok && now.After(until) {
		delete(r.until, id)
		return false
	}
	return ok
}

// reject ghi nhận lỗi; trả true nếu đây là lần đầu trong đợt (để chỉ log một lần mỗi đợt).
func (r *coinSweepRejections) reject(id uuid.UUID, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.until == nil {
		r.until = make(map[uuid.UUID]time.Time)
	}
	for other, until := range r.until { // dọn lượt đã hết thời gian để yên (đã hoàn tất, rời cửa sổ...)
		if now.After(until) {
			delete(r.until, other)
		}
	}
	_, seen := r.until[id]
	r.until[id] = now.Add(coinSweepRejectedPause)
	return !seen
}

// CoinSweepResult — số liệu một lượt đối chiếu mua xu (để log và test).
type CoinSweepResult struct {
	Checked    int
	Completed  int
	Errors     int
	BankErrors int
	BankDown   bool
	// Paused — lượt bị bỏ qua vì vừa bị từ chối (coinSweepRejectedPause).
	Paused int
}

// ReconcilePendingPurchases đối chiếu các lượt mua xu đang chờ với ngân hàng, đúng luồng người dùng bấm kiểm tra, để
// lượt đã chuyển khoản vẫn hoàn tất (và người dùng được báo) khi họ đã đóng hộp thoại QR. Chạy trong job đối chiếu
// đơn hàng (PaymentService.SetCoinSweep) nên dùng chung khoá chống chạy chồng của job đó.
func (s *CoinService) ReconcilePendingPurchases(ctx context.Context, now time.Time) CoinSweepResult {
	var res CoinSweepResult
	if s.transactionService == nil || s.purchaseRepo == nil {
		return res
	}
	pending, err := s.purchaseRepo.ListPendingSince(ctx, now.Add(-coinSweepWindow), coinSweepMaxLookups)
	if err != nil {
		res.Errors++
		log.Printf("[COIN-SWEEP] liệt kê lượt mua xu đang chờ lỗi: %v", err)
		return res
	}
	consecutive := 0
	for i := range pending {
		if ctx.Err() != nil {
			return res
		}
		p := &pending[i]
		if s.sweepRejections.paused(p.ID, now) {
			res.Paused++
			continue
		}
		out, err := s.verifyPendingPurchase(ctx, p)
		res.Checked++
		switch {
		case errors.Is(err, ErrCoinBankUnavailable):
			res.Errors++
			res.BankErrors++
			consecutive++
			if consecutive >= coinSweepMaxConsecutiveBankErrors {
				res.BankDown = true
				return res
			}
			continue
		case err != nil:
			res.Errors++
			if s.sweepRejections.reject(p.ID, now) {
				log.Printf("[COIN-SWEEP] purchase=%s đối chiếu lỗi (để yên %s rồi thử lại): %v", p.ID, coinSweepRejectedPause, err)
			}
		case out != nil && out.Status == string(model.CoinPurchaseCompleted):
			res.Completed++
		}
		consecutive = 0
	}
	return res
}

// notifyPurchaseCompleted báo lượt mua xu vừa hoàn tất cho người mua. Chỉ verifyPendingPurchase gọi, sau commit.
func (s *CoinService) notifyPurchaseCompleted(p *model.CoinPurchase, totalCoins int64) {
	if s.completionNotifier == nil {
		return
	}
	paidAt := time.Now()
	if p.CompletedAt != nil {
		paidAt = *p.CompletedAt
	}
	s.completionNotifier.Notify(PaymentCompleted{
		Kind:        PaymentKindCoinPurchase,
		ReferenceID: p.ID,
		Amount:      p.Price,
		PaidAt:      paidAt,
		Recipients:  []uuid.UUID{p.UserID},
		Title:       "Nạp xu thành công",
		Content:     fmt.Sprintf("Đã nhận %s, cộng %d xu vào ví của bạn.", formatVND(p.Price), totalCoins),
	})
}
