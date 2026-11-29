package service

// Lane BE-LIVE-GAME (C3) trên Postgres THẬT (schema tạm pgtest như các test *_postgres khác): freeze trừ xu đúng một
// transaction, dùng freeze khi lỡ 1 ngày, đổi xu lấy voucher không âm kho khi 2 người cùng đổi món cuối, và partial
// unique index của livestream_recordings.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func liveGameTopUp(t *testing.T, db *gorm.DB, userID uuid.UUID, balance int64) {
	t.Helper()
	w := model.UserCoinWallet{UserID: userID, Balance: balance, TotalEarned: balance}
	if err := db.Omit("User").Create(&w).Error; err != nil {
		t.Fatalf("tạo ví: %v", err)
	}
}

func liveGameBalance(t *testing.T, db *gorm.DB, userID uuid.UUID) int64 {
	t.Helper()
	var w model.UserCoinWallet
	if err := db.Where("user_id = ?", userID).Take(&w).Error; err != nil {
		t.Fatalf("đọc ví: %v", err)
	}
	return w.Balance
}

func TestStreakFreeze_Postgres_PurchaseAndAutoUse(t *testing.T) {
	f := newContestFixture(t)
	ctx := context.Background()
	user := f.user("streak-freeze")
	svc := NewStreakService(f.db, 50)

	// Thiếu xu: 409, không trừ gì, không có freeze.
	liveGameTopUp(t, f.db, user, 30)
	if _, err := svc.PurchaseFreeze(ctx, user); !errors.Is(err, ErrInsufficientCoins) {
		t.Fatalf("thiếu xu: %v, muốn ErrInsufficientCoins", err)
	}
	if got := liveGameBalance(t, f.db, user); got != 30 {
		t.Fatalf("số dư sau lần thiếu xu = %d, muốn 30", got)
	}
	f.db.Model(&model.UserCoinWallet{}).Where("user_id = ?", user).Update("balance", 120)

	res, err := svc.PurchaseFreeze(ctx, user)
	if err != nil || res.FreezeCount != 1 || res.CoinBalance != 70 {
		t.Fatalf("mua freeze: %+v %v", res, err)
	}
	var tx model.CoinTransaction
	if err := f.db.Where("user_id = ? AND type = ?", user, model.CoinTxSpendStreakFreeze).Take(&tx).Error; err != nil || tx.Amount != -50 || tx.BalanceAfter != 70 {
		t.Fatalf("ledger SPEND_STREAK_FREEZE: %+v %v", tx, err)
	}

	// Học 27/11 và 28/11 (giờ VN), lỡ 29/11, học lại 30/11 lúc 00:10 giờ VN (= 29/11 17:10 UTC): freeze được tiêu.
	at := func(s string) time.Time { v, _ := time.Parse(time.RFC3339, s); return v }
	for _, ts := range []string{"2026-11-27T03:00:00Z", "2026-11-28T03:00:00Z", "2026-11-28T10:00:00Z", "2026-11-29T17:10:00Z"} {
		if err := svc.RecordActivity(ctx, user, at(ts)); err != nil {
			t.Fatalf("RecordActivity %s: %v", ts, err)
		}
	}
	var st model.UserStreak
	f.db.Where("user_id = ?", user).Take(&st)
	if st.CurrentStreak != 3 || st.LongestStreak != 3 || st.FreezeCount != 0 || lastDay(&st) != "2026-11-30" || st.TotalCheckins != 3 {
		t.Fatalf("streak sau khi dùng freeze: cur=%d longest=%d freeze=%d last=%s total=%d",
			st.CurrentStreak, st.LongestStreak, st.FreezeCount, lastDay(&st), st.TotalCheckins)
	}
	// Lỡ thêm 1 ngày mà hết freeze: đứt, bắt đầu lại 1; longest giữ 3.
	if err := svc.RecordActivity(ctx, user, at("2026-12-02T03:00:00Z")); err != nil {
		t.Fatal(err)
	}
	f.db.Where("user_id = ?", user).Take(&st)
	if st.CurrentStreak != 1 || st.LongestStreak != 3 {
		t.Fatalf("đứt chuỗi: cur=%d longest=%d", st.CurrentStreak, st.LongestStreak)
	}
}

func liveGameVoucher(t *testing.T, db *gorm.DB) model.Voucher {
	t.Helper()
	v := model.Voucher{Code: "XU" + uuid.NewString()[:8], Name: "Voucher đổi xu", DiscountUnit: model.DiscountUnitMoney, DiscountMethod: model.DiscountMethodFixed, IsActive: true, HoldersOnly: true}
	if err := db.Create(&v).Error; err != nil {
		t.Fatalf("tạo voucher: %v", err)
	}
	return v
}

func TestCoinRewardRedeem_Postgres_LastStockRace(t *testing.T) {
	f := newContestFixture(t)
	ctx := context.Background()
	v := liveGameVoucher(t, f.db)
	one := 1
	reward := model.CoinReward{VoucherID: v.ID, Title: "Giảm 20k", CoinCost: 100, Stock: &one, IsActive: true}
	if err := f.db.Omit("Voucher").Create(&reward).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewCoinRewardService(f.db, NewVoucherService(repository.NewVoucherRepository(f.db), repository.NewUserRepository(f.db)))
	a, b := f.user("redeem-a"), f.user("redeem-b")
	liveGameTopUp(t, f.db, a, 150)
	liveGameTopUp(t, f.db, b, 150)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, u := range []uuid.UUID{a, b} {
		wg.Add(1)
		go func(i int, u uuid.UUID) {
			defer wg.Done()
			_, errs[i] = svc.Redeem(ctx, u, reward.ID)
		}(i, u)
	}
	wg.Wait()

	okCount, outCount := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, ErrRewardOutOfStock):
			outCount++
		default:
			t.Fatalf("lỗi lạ: %v", err)
		}
	}
	if okCount != 1 || outCount != 1 {
		t.Fatalf("2 người đổi món cuối: thành công=%d hết hàng=%d, muốn 1/1", okCount, outCount)
	}
	var after model.CoinReward
	f.db.Where("id = ?", reward.ID).Take(&after)
	if after.Stock == nil || *after.Stock != 0 {
		t.Fatalf("stock sau đổi = %v, muốn 0", after.Stock)
	}
	if total := liveGameBalance(t, f.db, a) + liveGameBalance(t, f.db, b); total != 200 {
		t.Fatalf("tổng số dư = %d, muốn 200 (chỉ một người bị trừ 100)", total)
	}
	var vouchers int64
	f.db.Model(&model.UserVoucher{}).Where("voucher_id = ?", v.ID).Count(&vouchers)
	if vouchers != 1 {
		t.Fatalf("số user_vouchers = %d, muốn 1", vouchers)
	}
}

func TestCoinRewardRedeem_Postgres_InsufficientCoinsAndOwned(t *testing.T) {
	f := newContestFixture(t)
	ctx := context.Background()
	v := liveGameVoucher(t, f.db)
	two := 2
	reward := model.CoinReward{VoucherID: v.ID, Title: "Giảm 50k", CoinCost: 300, Stock: &two, IsActive: true}
	if err := f.db.Omit("Voucher").Create(&reward).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewCoinRewardService(f.db, NewVoucherService(repository.NewVoucherRepository(f.db), repository.NewUserRepository(f.db)))
	u := f.user("redeem-poor")
	liveGameTopUp(t, f.db, u, 299)

	if _, err := svc.Redeem(ctx, u, reward.ID); !errors.Is(err, ErrInsufficientCoins) {
		t.Fatalf("thiếu xu: %v", err)
	}
	var after model.CoinReward
	f.db.Where("id = ?", reward.ID).Take(&after)
	var uvCount int64
	f.db.Model(&model.UserVoucher{}).Where("user_id = ?", u).Count(&uvCount)
	if *after.Stock != 2 || uvCount != 0 || liveGameBalance(t, f.db, u) != 299 {
		t.Fatalf("thiếu xu phải rollback: stock=%d voucher=%d balance=%d", *after.Stock, uvCount, liveGameBalance(t, f.db, u))
	}

	f.db.Model(&model.UserCoinWallet{}).Where("user_id = ?", u).Update("balance", 1000)
	res, err := svc.Redeem(ctx, u, reward.ID)
	if err != nil || res.VoucherCode != v.Code || res.CoinBalance != 700 || res.UserVoucherID == uuid.Nil {
		t.Fatalf("đổi thành công: %+v %v", res, err)
	}
	if _, err := svc.Redeem(ctx, u, reward.ID); !errors.Is(err, ErrRewardAlreadyOwned) {
		t.Fatalf("đổi lần 2 cùng voucher: %v, muốn ErrRewardAlreadyOwned", err)
	}
	if liveGameBalance(t, f.db, u) != 700 {
		t.Fatal("đổi lần 2 không được trừ xu")
	}
	if _, err := svc.Redeem(ctx, u, uuid.New()); !errors.Is(err, ErrCoinRewardNotFound) {
		t.Fatalf("phần thưởng không tồn tại: %v", err)
	}
}

// Review #165 (3): hai phần thưởng KHÁC nhau cùng trỏ một voucher, cùng một user đổi song song: chỉ được trừ xu một
// lần (lần kia VOUCHER_ALREADY_OWNED), ví chỉ có một user_voucher.
func TestCoinRewardRedeem_Postgres_SameVoucherTwoRewardsConcurrent(t *testing.T) {
	f := newContestFixture(t)
	ctx := context.Background()
	v := liveGameVoucher(t, f.db)
	r1 := model.CoinReward{VoucherID: v.ID, Title: "Gói A", CoinCost: 100, IsActive: true}
	r2 := model.CoinReward{VoucherID: v.ID, Title: "Gói B", CoinCost: 120, IsActive: true}
	for _, r := range []*model.CoinReward{&r1, &r2} {
		if err := f.db.Omit("Voucher").Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	svc := NewCoinRewardService(f.db, NewVoucherService(repository.NewVoucherRepository(f.db), repository.NewUserRepository(f.db)))
	u := f.user("redeem-same-voucher")
	liveGameTopUp(t, f.db, u, 1000)

	for round := 0; round < 3; round++ {
		f.db.Unscoped().Where("user_id = ?", u).Delete(&model.UserVoucher{})
		f.db.Model(&model.UserCoinWallet{}).Where("user_id = ?", u).Update("balance", 1000)
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, id := range []uuid.UUID{r1.ID, r2.ID} {
			wg.Add(1)
			go func(i int, id uuid.UUID) {
				defer wg.Done()
				_, errs[i] = svc.Redeem(ctx, u, id)
			}(i, id)
		}
		wg.Wait()
		okCount, owned := 0, 0
		for _, err := range errs {
			switch {
			case err == nil:
				okCount++
			case errors.Is(err, ErrRewardAlreadyOwned):
				owned++
			default:
				t.Fatalf("vòng %d lỗi lạ: %v", round, err)
			}
		}
		bal := liveGameBalance(t, f.db, u)
		var uv int64
		f.db.Model(&model.UserVoucher{}).Where("user_id = ? AND voucher_id = ?", u, v.ID).Count(&uv)
		if okCount != 1 || owned != 1 || uv != 1 || (bal != 900 && bal != 880) {
			t.Fatalf("vòng %d: ok=%d owned=%d user_vouchers=%d balance=%d (muốn trừ đúng một lần)", round, okCount, owned, uv, bal)
		}
	}
}

func TestLivestreamRecording_Postgres_OneOpenPerSession(t *testing.T) {
	f := newContestFixture(t)
	ctx := context.Background()
	host := f.user("rec-host")
	class := model.Class{Name: "Lớp ghi hình " + uuid.NewString()[:6]}
	if err := f.db.Create(&class).Error; err != nil {
		t.Fatalf("tạo lớp: %v", err)
	}
	session := model.LivestreamSession{Title: "Ghi hình", HostID: host, ClassID: class.ID, RoomName: "rec-" + uuid.NewString(), MaxViewers: 100}
	if err := f.db.Create(&session).Error; err != nil {
		t.Fatalf("tạo phiên: %v", err)
	}
	repo := repository.NewLivestreamRecordingRepository(f.db)
	mk := func() *model.LivestreamRecording {
		return &model.LivestreamRecording{LivestreamSessionID: session.ID, Status: model.RecordingStatusStarting, StartedBy: host, StartedAt: time.Now()}
	}
	first := mk()
	if err := repo.Create(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(ctx, mk()); !isUniqueViolation(err) {
		t.Fatalf("bản ghi mở thứ 2 cùng phiên: %v, muốn unique violation", err)
	}
	if err := repo.UpdateIfOpen(ctx, first.ID, map[string]interface{}{"status": model.RecordingStatusCompleted}); err != nil {
		t.Fatal(err)
	}
	// Đã xong thì UpdateIfOpen không được ghi đè trạng thái cuối.
	if err := repo.UpdateIfOpen(ctx, first.ID, map[string]interface{}{"status": model.RecordingStatusActive}); err != nil {
		t.Fatal(err)
	}
	var got model.LivestreamRecording
	f.db.Where("id = ?", first.ID).Take(&got)
	if got.Status != model.RecordingStatusCompleted {
		t.Fatalf("trạng thái cuối bị ghi đè: %s", got.Status)
	}
	if err := repo.Create(ctx, mk()); err != nil {
		t.Fatalf("ghi mới sau khi bản cũ xong: %v", err)
	}
}
