package seeds

import (
	"encoding/hex"
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
)

// demo_scale_orders.go — đơn hàng, mục đơn, lịch sử trạng thái, voucher đã dùng và thu nhập giáo viên suy ra từ kế hoạch.
// Quy ước tiền giống luồng thật: phí nền tảng chốt trên đơn lúc thanh toán (total * % / 100, làm tròn 2 chữ số), phần giáo
// viên của mỗi mục = final_price trừ phần phí chia theo tỉ lệ (wallet_repository.go); chỉ đơn completed tính thu nhập.

type scaleEarning struct {
	At  time.Time
	Net decimal.Decimal
}

type scaleOrders struct {
	vouchers  []*scaleVoucher
	orders    []model.Order
	items     []model.OrderItem
	histories []model.OrderStatusHistory
	logs      []model.VoucherLog
	earnings  map[uuid.UUID][]scaleEarning
}

func (w *scaleWorld) buildScaleOrders() {
	r := scaleRand("orders")
	o := &scaleOrders{vouchers: w.buildScaleVouchers(), earnings: map[uuid.UUID][]scaleEarning{}}
	w.orders = o
	pus := append([]*scalePurchase{}, w.plan.purchases...)
	sort.SliceStable(pus, func(i, j int) bool { return pus[i].Created.Before(pus[j].Created) })
	seen := map[*scaleUser]bool{}
	for _, pu := range pus {
		first := !seen[pu.Student]
		seen[pu.Student] = true
		sub := int64(0)
		for _, c := range pu.Courses {
			sub += c.Price
		}
		if pu.Status == "completed" {
			for _, v := range o.vouchers {
				if d := v.apply(r, pu.Student, pu.Created, sub, first); d > 0 {
					pu.Voucher, pu.Discount = v, d
					break
				}
			}
		}
		w.addScaleOrder(r, o, pu, sub)
	}
}

func (w *scaleWorld) addScaleOrder(r *rand.Rand, o *scaleOrders, pu *scalePurchase, sub int64) {
	id := scaleID("order", pu.Key)
	total := money(sub - pu.Discount)
	ord := model.Order{ID: id, UserID: pu.Student.User.ID, Subtotal: money(sub), DiscountAmount: money(pu.Discount), TaxAmount: money(0),
		TotalAmount: total, Currency: "VND", Status: pu.Status, CreatedAt: pu.Created, UpdatedAt: pu.Created,
		OrderNumber: fmt.Sprintf("ORD%s%s", pu.Created.In(seedZone).Format("20060102150405"), hex.EncodeToString(id[:4]))}
	if pu.Voucher != nil {
		ord.VoucherID = &pu.Voucher.Row.ID
	}
	// Mã thanh toán viết HOA như generatePaymentCode (payment_service.go).
	code := strings.ToUpper(fmt.Sprintf("PAY%s%s", pu.Created.In(seedZone).Format("060102150405"), hex.EncodeToString(id[4:8])))
	expires := pu.Created.Add(24 * time.Hour)
	hist := func(from, to, reason, actor string, at time.Time) {
		o.histories = append(o.histories, model.OrderStatusHistory{ID: scaleID("order_history", pu.Key, to), CreatedAt: at,
			OrderID: id, FromStatus: from, ToStatus: to, Reason: reason, Actor: &actor})
	}
	hist("", "pending", "Đơn hàng được tạo", "user", pu.Created)
	issued := pu.Created.Add(time.Duration(30+r.Intn(90)) * time.Second)
	switch pu.Status {
	case "completed", "refunded":
		ord.PaymentMethod, ord.PaymentGateway, ord.PaidAt = ptr("bank_transfer"), ptr("mbbank"), &pu.Paid
		ord.PaymentCode, ord.PaymentCodeExpiredAt = &code, &expires
		ord.PaymentTransactionID = ptr(fmt.Sprintf("FT%s", strings.ToUpper(hex.EncodeToString(id[8:14]))))
		ord.PlatformFeePercent = money(scalePlatformFeePercent)
		ord.PlatformFeeAmount = total.Mul(money(scalePlatformFeePercent)).Div(money(100)).Round(2)
		ord.UpdatedAt = pu.Paid
		hist("pending", "processing", "Đã tạo mã thanh toán", "user", issued)
		hist("processing", "completed", "Nhận được giao dịch chuyển khoản khớp mã thanh toán", "system", pu.Paid)
		if pu.Status == "refunded" {
			at := scaleLater(pu.Paid, time.Duration(24*(1+r.Intn(8)))*time.Hour, w.now)
			pu.RefundedAt = at
			ord.RefundReason, ord.RefundMethod, ord.RefundedAt = ptr("Học viên đề nghị hoàn tiền trong thời hạn 7 ngày"), ptr("manual_bank_transfer"), &at
			ord.RefundedBy, ord.RefundTransactionRef, ord.UpdatedAt = &w.base.adminID, ptr(fmt.Sprintf("FT%s", hex.EncodeToString(id[12:16]))), at
			hist("completed", "refunded", "Hoàn tiền theo yêu cầu của học viên", "admin", at)
		}
	case "expired":
		ord.UpdatedAt = expires
		if r.Intn(10) < 6 {
			ord.PaymentMethod, ord.PaymentCode, ord.PaymentCodeExpiredAt = ptr("bank_transfer"), &code, &expires
			hist("pending", "processing", "Đã tạo mã thanh toán", "user", issued)
			hist("processing", "expired", "Mã thanh toán hết hạn, đơn tự động đóng", "system", expires)
		} else {
			hist("pending", "expired", "Quá hạn giữ đơn chưa thanh toán", "system", expires)
		}
	case "cancelled":
		at := scaleLater(pu.Created, time.Duration(10+r.Intn(600))*time.Minute, w.now)
		ord.UpdatedAt = at
		hist("pending", "cancelled", "Học viên huỷ đơn", "user", at)
	case "processing":
		ord.PaymentMethod, ord.PaymentCode, ord.PaymentCodeExpiredAt = ptr("bank_transfer"), &code, &expires
		ord.UpdatedAt = issued
		hist("pending", "processing", "Đã tạo mã thanh toán", "user", issued)
	}
	o.orders = append(o.orders, ord)
	w.addScaleItems(o, pu, ord)
}

func (w *scaleWorld) addScaleItems(o *scaleOrders, pu *scalePurchase, ord model.Order) {
	left := pu.Discount
	for i, c := range pu.Courses {
		disc := int64(0)
		if pu.Discount > 0 {
			disc = pu.Discount * c.Price / (ord.Subtotal.IntPart())
			if i == len(pu.Courses)-1 {
				disc = left
			}
			left -= disc
		}
		it := model.OrderItem{ID: scaleID("order_item", pu.Key, c.Slug), CreatedAt: ord.CreatedAt, OrderID: ord.ID, CourseID: c.ID,
			Price: money(c.Price), DiscountAmount: money(disc), FinalPrice: money(c.Price - disc)}
		if len(pu.Enrolls) > i && pu.Enrolls[i].Class != nil {
			assigned := pu.Paid.Add(time.Minute)
			it.ClassID, it.ClassAssignedAt = &pu.Enrolls[i].Class.ID, &assigned
		}
		o.items = append(o.items, it)
		if pu.Status == "completed" {
			share := ord.PlatformFeeAmount.Mul(it.FinalPrice).Div(ord.TotalAmount).Round(2)
			o.earnings[c.InstructorID] = append(o.earnings[c.InstructorID], scaleEarning{At: pu.Paid, Net: it.FinalPrice.Sub(share)})
		}
	}
	if pu.Voucher != nil {
		o.logs = append(o.logs, model.VoucherLog{ID: scaleID("voucher_log", pu.Key), UserID: pu.Student.User.ID, VoucherID: pu.Voucher.Row.ID,
			VoucherCode: pu.Voucher.Row.Code, OrderID: ord.ID, OrderType: "course_order", Action: "used", Amount: pu.Discount, CreatedAt: pu.Created})
	}
}

func (w *scaleWorld) insertScaleCommerce(t *scaleTx) error {
	o := w.orders
	vouchers := make([]model.Voucher, 0, len(o.vouchers))
	for _, v := range o.vouchers {
		vouchers = append(vouchers, v.finish())
	}
	for _, step := range []func() error{
		func() error { return scaleInsert(t, "vouchers", vouchers) },
		func() error { return scaleInsert(t, "orders", o.orders) },
		func() error { return scaleInsert(t, "order_items", o.items) },
		func() error { return scaleInsert(t, "order_status_histories", o.histories) },
		func() error { return scaleInsert(t, "voucher_logs", o.logs) },
		func() error { return scaleInsert(t, "instructor_payouts", w.payouts) },
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}
