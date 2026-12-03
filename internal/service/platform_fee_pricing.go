package service

// Phần thuần (không DB) của phí sàn theo kỳ: số tháng của kỳ, giá theo kỳ, số tiền tiết kiệm, cộng tháng và luật
// "kỳ càng dài càng rẻ". Tách riêng để test không cần Postgres.

import (
	"time"

	"github.com/shopspring/decimal"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
)

// ErrPlatformFeeInvalidPeriod — kỳ không thuộc MONTHLY / QUARTERLY / YEARLY.
var ErrPlatformFeeInvalidPeriod = apperr.BadRequestCode("PLATFORM_FEE_INVALID_PERIOD", "Kỳ đóng phí phải là tháng, quý hoặc năm.")

// ErrPlatformFeeInvalidPrices — giá mức phí không hợp lệ (âm/0, hoặc kỳ dài không rẻ hơn theo tháng).
var ErrPlatformFeeInvalidPrices = apperr.BadRequestCode("PLATFORM_FEE_INVALID_PRICES", "Giá phải lớn hơn 0 và kỳ dài hơn phải rẻ hơn tính theo tháng (quý < 3 tháng, năm < 4 quý).")

// platformFeePeriodMonths: số tháng mỗi kỳ.
func platformFeePeriodMonths(period string) (int, error) {
	switch period {
	case model.PlatformFeePeriodMonthly:
		return 1, nil
	case model.PlatformFeePeriodQuarterly:
		return 3, nil
	case model.PlatformFeePeriodYearly:
		return 12, nil
	}
	return 0, ErrPlatformFeeInvalidPeriod
}

// platformFeePeriodPrice: giá của kỳ theo mức phí.
func platformFeePeriodPrice(tier *model.PlatformFeeTier, period string) (decimal.Decimal, error) {
	switch period {
	case model.PlatformFeePeriodMonthly:
		return tier.MonthlyPrice, nil
	case model.PlatformFeePeriodQuarterly:
		return tier.QuarterlyPrice, nil
	case model.PlatformFeePeriodYearly:
		return tier.YearlyPrice, nil
	}
	return decimal.Zero, ErrPlatformFeeInvalidPeriod
}

// platformFeeSaving: số tiền tiết kiệm so với trả theo tháng cho cùng số tháng (0 với kỳ tháng).
func platformFeeSaving(tier *model.PlatformFeeTier, period string) decimal.Decimal {
	months, err := platformFeePeriodMonths(period)
	if err != nil {
		return decimal.Zero
	}
	price, _ := platformFeePeriodPrice(tier, period)
	saving := tier.MonthlyPrice.Mul(decimal.NewFromInt(int64(months))).Sub(price)
	if saving.IsNegative() {
		return decimal.Zero
	}
	return saving
}

// validatePlatformFeePrices: cả ba giá > 0, có tối đa 2 chữ số thập phân, và kỳ dài hơn rẻ hơn khi quy về một tháng:
// quý < 3 x tháng, năm < 4 x quý (nên năm < 12 x tháng). Đây là luật "kỳ càng dài càng rẻ" đã chốt.
func validatePlatformFeePrices(monthly, quarterly, yearly decimal.Decimal) error {
	for _, p := range []decimal.Decimal{monthly, quarterly, yearly} {
		if !p.IsPositive() || !p.Equal(p.Round(2)) || p.GreaterThan(decimal.NewFromInt(9_999_999_999)) {
			return ErrPlatformFeeInvalidPrices
		}
	}
	if !quarterly.LessThan(monthly.Mul(decimal.NewFromInt(3))) || !yearly.LessThan(quarterly.Mul(decimal.NewFromInt(4))) {
		return ErrPlatformFeeInvalidPrices
	}
	return nil
}

// addMonthsAnchored cộng n tháng rồi đặt ngày = anchorDay, kẹp về ngày cuối tháng đích (31/01 + 1 tháng = 28 hoặc
// 29/02, không tràn sang tháng 3 như time.AddDate). Neo theo ngày gốc nên kỳ sau không trượt: 28/02 (neo 31) + 1 tháng
// = 31/03. Tính theo giờ Việt Nam để "cuối tháng" đúng lịch người dùng; giữ nguyên giờ trong ngày.
func addMonthsAnchored(t time.Time, n, anchorDay int) time.Time {
	loc := bankTimeZone()
	lt := t.In(loc)
	y, m, _ := lt.Date()
	first := time.Date(y, m, 1, lt.Hour(), lt.Minute(), lt.Second(), lt.Nanosecond(), loc).AddDate(0, n, 0)
	lastDay := time.Date(first.Year(), first.Month()+1, 0, 0, 0, 0, 0, loc).Day()
	d := anchorDay
	if d > lastDay {
		d = lastDay
	}
	return time.Date(first.Year(), first.Month(), d, lt.Hour(), lt.Minute(), lt.Second(), lt.Nanosecond(), loc)
}

// addMonthsClamped: cộng n tháng neo theo chính ngày của t.
func addMonthsClamped(t time.Time, n int) time.Time {
	return addMonthsAnchored(t, n, t.In(bankTimeZone()).Day())
}

// extendPaidUntil: hạn mới sau khi trả một kỳ months tháng lúc paidAt, ghi nhận lúc now. Còn hạn thì cộng dồn từ hạn
// cũ (không mất ngày đã trả) theo ngày neo anchorDay (0 = ngày của hạn cũ); đã hết hạn thì tính từ lúc tiền vào (không
// truy thu thời gian bị khoá) và neo lại theo ngày đó. Tiền vào khi đã hết hạn nhưng được ghi nhận muộn tới mức kỳ đó
// đã trôi qua hết thì tính từ lúc ghi nhận: đối tác đã trả tiền không bao giờ nhận một hạn nằm trong quá khứ.
// Trả về cả ngày neo để lưu cho kỳ sau.
func extendPaidUntil(current, paidAt, now time.Time, months, anchorDay int) (start, end time.Time, anchor int) {
	start, anchor = current, anchorDay
	if paidAt.After(current) {
		start, anchor = paidAt, 0
	}
	if anchor <= 0 {
		anchor = start.In(bankTimeZone()).Day()
	}
	end = addMonthsAnchored(start, months, anchor)
	if !end.After(now) {
		start = now
		anchor = now.In(bankTimeZone()).Day()
		end = addMonthsAnchored(now, months, anchor)
	}
	return start, end, anchor
}
