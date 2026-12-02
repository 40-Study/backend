package service

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// Lượt mua xu PENDING được dùng lại giữ created_at cũ: cửa sổ tra không lùi quá coinLookupMaxAge (MB từ chối >3 tháng).
func TestCoinLookupFrom_CapsOldPurchases(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, bankTimeZone())
	recent := now.Add(-2 * time.Hour)
	if got, want := coinLookupFrom(recent, now), startOfBankDay(recent.Add(-time.Minute)); !got.Equal(want) {
		t.Fatalf("lượt mới: from = %s, muốn %s", got, want)
	}
	old := now.Add(-200 * 24 * time.Hour)
	got := coinLookupFrom(old, now)
	if want := startOfBankDay(now.Add(-coinLookupMaxAge)); !got.Equal(want) {
		t.Fatalf("lượt cũ: from = %s, muốn %s (giới hạn 90 ngày)", got, want)
	}
	if now.Sub(got) > coinLookupMaxAge+24*time.Hour {
		t.Fatalf("cửa sổ %s dài quá 90 ngày", now.Sub(got))
	}
}

// Lượt đã hết thời gian để yên được dọn khi ghi lượt khác, không nằm mãi tới lúc khởi động lại.
func TestCoinSweepRejections_EvictsExpiredEntries(t *testing.T) {
	var r coinSweepRejections
	t0 := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	a, b := uuid.New(), uuid.New()
	if !r.reject(a, t0) {
		t.Fatal("lần đầu phải trả true")
	}
	if r.reject(a, t0.Add(time.Minute)) {
		t.Fatal("trong đợt để yên: không log lại")
	}
	r.reject(b, t0.Add(coinSweepRejectedPause+2*time.Minute))
	r.mu.Lock()
	_, stillA := r.until[a]
	n := len(r.until)
	r.mu.Unlock()
	if stillA || n != 1 {
		t.Fatalf("mục hết hạn chưa được dọn: còn a=%t, số mục=%d", stillA, n)
	}
	if !r.paused(b, t0.Add(coinSweepRejectedPause+3*time.Minute)) {
		t.Fatal("lượt vừa ghi phải đang để yên")
	}
}
