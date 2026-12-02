package seeds

import (
	"math/rand"
	"time"

	"study.com/v1/internal/model"
)

// demo_scale_vouchers.go — mã giảm giá của bộ seed quy mô lớn và luật áp dụng cho đơn đã tạo.

type scaleVoucher struct {
	Row            model.Voucher
	Percent        int64 // >0: giảm theo %
	Fixed          int64 // >0: giảm số tiền cố định
	Max, Min       int64
	FirstOrderOnly bool
	From, To       time.Time
	Chance         float64
	used           map[*scaleUser]bool
	Count          int
}

func (w *scaleWorld) buildScaleVouchers() []*scaleVoucher {
	end := w.now.AddDate(0, 0, 60)
	mk := func(code, name, desc string, from, to time.Time) *scaleVoucher {
		v := &scaleVoucher{used: map[*scaleUser]bool{}, From: from, To: to}
		v.Row = model.Voucher{Code: code, Name: name, Description: desc, DiscountUnit: model.DiscountUnitMoney,
			AcceptAllPaymentMethods: true, UsagePerUser: 1, StartDate: &from, EndDate: &to, IsActive: true}
		v.Row.ID, v.Row.CreatedAt, v.Row.UpdatedAt = scaleID("voucher", code), from, from
		return v
	}
	start := w.now.AddDate(0, 0, -scaleWindowDays-5)
	a := mk("CHAOBANMOI15", "Chào bạn mới - giảm 15%", "Giảm 15% cho đơn hàng đầu tiên, tối đa 150.000 ₫.", start, end)
	a.Percent, a.Max, a.Min, a.FirstOrderOnly, a.Chance = 15, 150000, 0, true, 0.4
	a.Row.UsageLimit, a.Row.FirstOrderOnly = 5000, true
	b := mk("HOCPHI100K", "Ưu đãi học phí - giảm 100.000 ₫", "Giảm thẳng 100.000 ₫ cho đơn từ 600.000 ₫.", start, end)
	b.Fixed, b.Min, b.Chance = 100000, 600000, 0.08
	b.Row.UsageLimit = 1000
	sf, st := w.now.AddDate(0, 0, -26), w.now.AddDate(0, 0, -19)
	c := mk("SALEGIUATHANG20", "Sale giữa tháng - giảm 20%", "Giảm 20% tối đa 250.000 ₫ cho đơn từ 300.000 ₫, chỉ trong một tuần.", sf, st)
	c.Percent, c.Max, c.Min, c.Chance = 20, 250000, 300000, 0.45
	c.Row.UsageLimit = 800
	return []*scaleVoucher{a, b, c}
}

// finish ghi cột giảm giá và số lần dùng vào bản ghi voucher sau khi đã gán cho đơn.
func (v *scaleVoucher) finish() model.Voucher {
	row := v.Row
	row.UsedCount = int32(v.Count)
	switch {
	case v.Percent > 0:
		row.DiscountMethod, row.DiscountPercent, row.MaxDiscountMoney = model.DiscountMethodPercent, ptr(rating(float64(v.Percent))), ptr(money(v.Max))
	default:
		row.DiscountMethod, row.DiscountAmountMoney = model.DiscountMethodFixed, ptr(money(v.Fixed))
	}
	row.MinPurchaseMoney = ptr(money(v.Min))
	return row
}

// apply trả số tiền giảm nếu voucher dùng được cho đơn (đúng luật: còn hạn, đủ giá trị tối thiểu, mỗi người một lần,
// "đơn đầu tiên" chỉ khi đây đúng là đơn đầu của họ); 0 nếu không áp dụng. Đã dùng thì ghi nhận.
func (v *scaleVoucher) apply(r *rand.Rand, u *scaleUser, at time.Time, subtotal int64, firstOrder bool) int64 {
	if v.used[u] || at.Before(v.From) || at.After(v.To) || subtotal < v.Min || (v.FirstOrderOnly && !firstOrder) || !scaleChance(r, v.Chance) {
		return 0
	}
	d := v.Fixed
	if v.Percent > 0 {
		d = subtotal * v.Percent / 100
		if d > v.Max {
			d = v.Max
		}
	}
	if d >= subtotal {
		return 0
	}
	v.used[u] = true
	v.Count++
	return d
}
