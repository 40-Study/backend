package seeds

import (
	"fmt"
	"math/rand"
	"sort"
	"time"

	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
)

// demo_scale_payouts.go — yêu cầu rút tiền của giáo viên, đủ mọi trạng thái, luôn nằm trong thu nhập thật đã có.
// Luật giữ nguyên như WithdrawalService: tối đa một yêu cầu đang mở (pending/approved) cho mỗi giáo viên, tổng đã giữ chỗ
// (pending + approved + completed) không vượt thu nhập ròng, mỗi yêu cầu tối thiểu 100.000 ₫.

const scaleMinPayout = 100000

// earnedBy: thu nhập ròng tích luỹ đến thời điểm t.
func scaleEarnedBy(events []scaleEarning, t time.Time) decimal.Decimal {
	total := decimal.Zero
	for _, e := range events {
		if !e.At.After(t) {
			total = total.Add(e.Net)
		}
	}
	return total
}

// scaleAvailableAt: thời điểm sớm nhất mà thu nhập tích luỹ trừ phần đã giữ chỗ đủ cho amount.
func scaleAvailableAt(events []scaleEarning, reserved decimal.Decimal, amount int64) time.Time {
	need := reserved.Add(money(amount))
	run := decimal.Zero
	for _, e := range events {
		run = run.Add(e.Net)
		if run.GreaterThanOrEqual(need) {
			return e.At
		}
	}
	return time.Time{}
}

func (w *scaleWorld) buildScalePayouts() []model.InstructorPayout {
	r := scaleRand("payouts")
	var out []model.InstructorPayout
	for ti, t := range w.teachers {
		ev := w.orders.earnings[t.User.ID]
		sort.Slice(ev, func(i, j int) bool { return ev[i].At.Before(ev[j].At) })
		total := scaleEarnedBy(ev, w.now)
		if total.LessThan(money(300000)) {
			continue
		}
		bank, number, holder := scaleBankAccount(scaleRand("bank/"+t.User.Email), t.Person)
		reserved := decimal.Zero
		seq := 0
		make1 := func(status string, amount int64, created time.Time, processedAfterDays int, note, reason string) {
			seq++
			p := model.InstructorPayout{BaseModel: model.BaseModel{ID: scaleID("payout", t.User.Email, fmt.Sprint(seq)), CreatedAt: created, UpdatedAt: created}, InstructorID: t.User.ID, Amount: money(amount),
				Currency: "VND", Status: status, PaymentMethod: ptr("bank_transfer"), BankName: ptr(bank), BankAccountNumber: ptr(number),
				BankAccountName: ptr(holder), Notes: ptr(note)}
			from := time.Date(created.Year(), created.Month()-1, 1, 0, 0, 0, 0, seedZone)
			to := from.AddDate(0, 1, -1)
			p.PeriodStart, p.PeriodEnd = &from, &to
			if processedAfterDays > 0 {
				at := scaleLater(created, time.Duration(processedAfterDays*24+r.Intn(20))*time.Hour, w.now)
				p.ProcessedAt, p.UpdatedAt = &at, at
			}
			if status == model.PayoutStatusCompleted {
				p.TransactionID = ptr(fmt.Sprintf("FT%d%06d", 26000000000+r.Int63n(999999999), r.Intn(1000000)))
			}
			if reason != "" {
				p.RejectionReason = ptr(reason)
			}
			if status != model.PayoutStatusRejected && status != model.PayoutStatusCancelled {
				reserved = reserved.Add(money(amount))
			}
			out = append(out, p)
		}
		nDone := 0
		for _, threshold := range []int64{900000, 3000000, 8000000} {
			if total.GreaterThan(money(threshold)) {
				nDone++
			}
		}
		var last time.Time
		for k := 0; k < nDone; k++ {
			amount := scaleRoundTo(int64(total.IntPart())*int64(18+r.Intn(14))/100, 10000)
			at := scaleAvailableAt(ev, reserved, amount)
			if at.IsZero() || amount < scaleMinPayout {
				break
			}
			created := scaleLater(maxTime(at, last), time.Duration(24*scaleBetween(r, 2, 14))*time.Hour, w.now.AddDate(0, 0, -6))
			make1(model.PayoutStatusCompleted, amount, created, scaleBetween(r, 1, 3), fmt.Sprintf("Rút doanh thu tháng %d/%d", created.Month(), created.Year()), "")
			last = created
		}
		w.addScaleOtherPayouts(r, ti, total, ev, &reserved, make1)
	}
	return out
}

// addScaleOtherPayouts thêm yêu cầu bị từ chối, đã huỷ và (nếu còn số dư) một yêu cầu đang mở.
func (w *scaleWorld) addScaleOtherPayouts(r *rand.Rand, ti int, total decimal.Decimal, ev []scaleEarning, reserved *decimal.Decimal,
	make1 func(status string, amount int64, created time.Time, processedAfterDays int, note, reason string)) {
	recent := func(maxDays int) time.Time {
		return scaleUniformTime(r, w.now.AddDate(0, 0, -maxDays), w.now.AddDate(0, 0, -1))
	}
	// Yêu cầu bị từ chối/huỷ không giữ chỗ nhưng vẫn phải nằm trong số dư lúc gửi.
	if at := recent(45); ti%4 == 0 && scaleEarnedBy(ev, at).Sub(*reserved).GreaterThanOrEqual(money(150000)) {
		make1(model.PayoutStatusRejected, 150000, at, 1, "Rút doanh thu đợt trước",
			"Tên chủ tài khoản không khớp hồ sơ giảng viên, vui lòng cập nhật lại rồi gửi yêu cầu mới.")
	}
	if at := recent(30); ti%5 == 1 && scaleEarnedBy(ev, at).Sub(*reserved).GreaterThanOrEqual(money(200000)) {
		make1(model.PayoutStatusCancelled, 200000, at, 0, "Nhập nhầm số tiền, huỷ để gửi lại", "")
	}
	avail := total.Sub(*reserved)
	if ti%3 == 2 || avail.LessThan(money(2*scaleMinPayout)) {
		return
	}
	amount := scaleRoundTo(avail.IntPart()*int64(35+r.Intn(30))/100, 10000)
	if amount < scaleMinPayout {
		return
	}
	created := recent(12)
	if at := scaleAvailableAt(ev, *reserved, amount); at.IsZero() || created.Before(at) {
		return
	}
	if ti%2 == 0 {
		make1(model.PayoutStatusPending, amount, created, 0, "Rút doanh thu tháng này", "")
	} else {
		make1(model.PayoutStatusApproved, amount, created, 1, "Rút doanh thu tháng này", "")
	}
}

func scaleRoundTo(v, unit int64) int64 { return v / unit * unit }
