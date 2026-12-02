package service

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
)

func pfDec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func TestPlatformFeePeriodPricingAndSaving(t *testing.T) {
	tier := &model.PlatformFeeTier{MonthlyPrice: pfDec("500000"), QuarterlyPrice: pfDec("1350000"), YearlyPrice: pfDec("4800000")}
	cases := []struct {
		period        string
		months        int
		price, saving string
	}{
		{model.PlatformFeePeriodMonthly, 1, "500000", "0"},
		{model.PlatformFeePeriodQuarterly, 3, "1350000", "150000"},
		{model.PlatformFeePeriodYearly, 12, "4800000", "1200000"},
	}
	for _, c := range cases {
		m, err := platformFeePeriodMonths(c.period)
		if err != nil || m != c.months {
			t.Fatalf("%s: months=%d err=%v", c.period, m, err)
		}
		p, err := platformFeePeriodPrice(tier, c.period)
		if err != nil || !p.Equal(pfDec(c.price)) {
			t.Fatalf("%s: price=%s err=%v", c.period, p, err)
		}
		if s := platformFeeSaving(tier, c.period); !s.Equal(pfDec(c.saving)) {
			t.Fatalf("%s: saving=%s muốn %s", c.period, s, c.saving)
		}
	}
	if _, err := platformFeePeriodMonths("WEEKLY"); err == nil {
		t.Fatal("kỳ lạ phải lỗi")
	}
}

func TestValidatePlatformFeePricesLongerPeriodCheaper(t *testing.T) {
	ok := validatePlatformFeePrices(pfDec("500000"), pfDec("1350000"), pfDec("4800000"))
	if ok != nil {
		t.Fatalf("giá hợp lệ bị từ chối: %v", ok)
	}
	bad := [][3]string{
		{"0", "1", "2"},                      // không dương
		{"500000", "1500000", "4800000"},     // quý không rẻ hơn 3 tháng
		{"500000", "1350000", "5400000"},     // năm không rẻ hơn 4 quý
		{"500000.123", "1350000", "4800000"}, // quá 2 chữ số thập phân
	}
	for _, b := range bad {
		if err := validatePlatformFeePrices(pfDec(b[0]), pfDec(b[1]), pfDec(b[2])); err == nil {
			t.Fatalf("giá %v phải bị từ chối", b)
		}
	}
}

func TestExtendPaidUntil(t *testing.T) {
	loc := bankTimeZone()
	paidAt := time.Date(2026, 12, 3, 10, 0, 0, 0, loc)

	// Còn hạn: cộng dồn từ hạn cũ.
	current := time.Date(2026, 12, 20, 0, 0, 0, 0, loc)
	start, end := extendPaidUntil(current, paidAt, paidAt, 3)
	if !start.Equal(current) || !end.Equal(time.Date(2027, 3, 20, 0, 0, 0, 0, loc)) {
		t.Fatalf("còn hạn: start=%s end=%s", start, end)
	}

	// Đã hết hạn: tính từ lúc trả tiền.
	expired := time.Date(2026, 11, 1, 0, 0, 0, 0, loc)
	start, end = extendPaidUntil(expired, paidAt, paidAt.Add(24*time.Hour), 1)
	if !start.Equal(paidAt) || !end.Equal(time.Date(2027, 1, 3, 10, 0, 0, 0, loc)) {
		t.Fatalf("hết hạn: start=%s end=%s", start, end)
	}

	// Hết hạn, tiền vào 05/01 nhưng tới 10/02 mới ghi nhận (kỳ tháng đã trôi qua): tính từ lúc ghi nhận, không trả
	// về hạn trong quá khứ.
	late := time.Date(2027, 2, 10, 8, 0, 0, 0, loc)
	start, end = extendPaidUntil(time.Date(2027, 1, 1, 0, 0, 0, 0, loc), time.Date(2027, 1, 5, 0, 0, 0, 0, loc), late, 1)
	if !start.Equal(late) || !end.Equal(time.Date(2027, 3, 10, 8, 0, 0, 0, loc)) {
		t.Fatalf("ghi nhận muộn: start=%s end=%s", start, end)
	}

	// Cuối tháng: 31/01 + 1 tháng = 28/02 (không tràn sang tháng 3).
	if got := addMonthsClamped(time.Date(2027, 1, 31, 9, 0, 0, 0, loc), 1); !got.Equal(time.Date(2027, 2, 28, 9, 0, 0, 0, loc)) {
		t.Fatalf("clamp cuối tháng: %s", got)
	}
}

func TestPlatformFeeNoticeLevel(t *testing.T) {
	cases := []struct {
		days   int
		locked bool
		want   int
	}{
		{45, false, -1}, {30, false, 30}, {20, false, 30}, {7, false, 7}, {2, false, 7}, {1, false, 1}, {0, true, 0},
	}
	for _, c := range cases {
		if got := platformFeeNoticeLevel(c.days, c.locked); got != c.want {
			t.Fatalf("days=%d locked=%v: %d muốn %d", c.days, c.locked, got, c.want)
		}
	}
}
