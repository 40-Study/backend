package service

// Tính toàn vẹn của ví doanh thu tổ chức (Postgres thật, schema tạm):
//   - xoá cứng tổ chức đã có bút toán bị từ chối (409), và dù courses.organization_id bị ép về NULL doanh thu vẫn không quay
//     lại giảng viên (quyết định org/cá nhân dựa vào sổ, không chỉ cột organization_id);
//   - CHECK dấu: sale >= 0, refund <= 0;
//   - ghi bù sổ cho đơn đã thanh toán trước khi có ví: sale + refund, chạy lại không ghi thêm, cảnh báo giảng viên đã rút quá;
//   - báo cáo doanh thu admin tách phần tổ chức khỏi phần giảng viên.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestOrgWallet_HardDeleteRefusedAndTeacherNotPaidTwice(t *testing.T) {
	e := newOrgWalletEnv(t)
	ctx := context.Background()
	course := e.orgCourse("QA khoá tổ chức xoá cứng")
	teacher := e.instructorOf(course)
	e.payOrder(e.user(), "499000", course)

	orgSvc := NewOrganizationService(repository.NewOrganizationRepository(e.db))
	err := orgSvc.DeleteOrganization(ctx, e.org.ID, true)
	var known *apperr.KnownError
	if !errors.As(err, &known) || known.Status != 409 || known.Code != "ERR_ORG_HAS_WALLET" {
		t.Fatalf("xoá cứng tổ chức có ví: %v, muốn 409 ERR_ORG_HAS_WALLET", err)
	}
	var still int64
	e.db.Unscoped().Model(&model.Organization{}).Where("id = ?", e.org.ID).Count(&still)
	if still != 1 {
		t.Fatalf("tổ chức bị xoá dù bị từ chối")
	}

	// Ép organization_id về NULL như FK SET NULL sau khi xoá cứng: doanh thu vẫn không về giảng viên.
	e.exec("UPDATE courses SET organization_id = NULL WHERE id = ?", course)
	earn, txs := e.teacherEarnings(teacher)
	if !earn.IsZero() || txs != 0 {
		t.Fatalf("organization_id NULL nhưng item đã có dòng sale: earnings=%s lịch sử=%d, muốn 0 và 0", earn, txs)
	}
	if got := e.balance(e.org.ID); !got.Equal(decimal.RequireFromString("449100")) {
		t.Fatalf("số dư tổ chức đổi: %s", got)
	}

	// Tổ chức chưa có bút toán vẫn xoá cứng được.
	empty := model.Organization{Name: "QA tổ chức trống " + uuid.NewString()[:6]}
	e.must(t, e.db.Create(&empty).Error)
	if err := orgSvc.DeleteOrganization(ctx, empty.ID, true); err != nil {
		t.Fatalf("xoá cứng tổ chức chưa có ví: %v", err)
	}
}

func (e *orgWalletEnv) must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestOrgWallet_SignChecks(t *testing.T) {
	e := newOrgWalletEnv(t)
	w := model.OrgWallet{OrganizationID: e.org.ID, Currency: "VND"}
	e.must(t, e.db.Create(&w).Error)
	row := func(typ string, amount int64) error {
		return e.db.Create(&model.OrgWalletTransaction{WalletID: w.ID, OrganizationID: e.org.ID, OrderID: uuid.New(), OrderItemID: uuid.New(),
			CourseID: uuid.New(), Type: typ, GrossAmount: decimal.NewFromInt(amount), Amount: decimal.NewFromInt(amount),
			Currency: "VND", OccurredAt: time.Now()}).Error
	}
	if row("sale", -1) == nil {
		t.Error("sale âm phải bị CHECK chặn")
	}
	if row("refund", 1) == nil {
		t.Error("refund dương phải bị CHECK chặn")
	}
	if err := row("sale", 0); err != nil {
		t.Errorf("sale 0 hợp lệ: %v", err)
	}
	if err := row("refund", -5); err != nil {
		t.Errorf("refund âm hợp lệ: %v", err)
	}
}

// paidBeforeWallet dựng đơn đã thanh toán của khoá tổ chức KHÔNG qua đường hoàn tất (không có dòng sổ), như dữ liệu trước ví tổ chức.
func (e *orgWalletEnv) paidBeforeWallet(status string, fee int64, lines ...orderLine) uuid.UUID {
	e.t.Helper()
	student := e.user()
	var total int64
	for _, l := range lines {
		total += l.finalPrice
	}
	paid := time.Now().Add(-48 * time.Hour)
	o := model.Order{UserID: student, OrderNumber: "QA-ORGW-" + uuid.NewString(), Currency: "VND", Status: status,
		Subtotal: decimal.NewFromInt(total), TotalAmount: decimal.NewFromInt(total), PlatformFeeAmount: decimal.NewFromInt(fee), PaidAt: &paid}
	if status == "refunded" {
		refunded := paid.Add(time.Hour)
		o.RefundedAt = &refunded
	}
	e.must(e.t, e.db.Create(&o).Error)
	for _, l := range lines {
		e.must(e.t, e.db.Create(&model.OrderItem{OrderID: o.ID, CourseID: l.course, Price: decimal.NewFromInt(l.finalPrice), FinalPrice: decimal.NewFromInt(l.finalPrice)}).Error)
	}
	return o.ID
}

func TestOrgWallet_BackfillCoversPaidOrdersIdempotently(t *testing.T) {
	e := newOrgWalletEnv(t)
	ctx := context.Background()
	orgCourse, personal := e.orgCourse("QA khoá tổ chức cũ"), e.course("QA khoá cá nhân cũ")
	teacher := e.instructorOf(orgCourse)
	done := e.paidBeforeWallet("completed", 100000, orderLine{orgCourse, 499000}, orderLine{personal, 501000})
	refunded := e.paidBeforeWallet("refunded", 49900, orderLine{orgCourse, 499000})
	e.paidBeforeWallet("cancelled", 0, orderLine{orgCourse, 499000})
	// Giảng viên đã rút 300.000 khi doanh thu khoá tổ chức còn nằm trong ví của họ: sau khi chuyển đi, thu nhập còn lại 0.
	e.must(t, e.db.Create(&model.InstructorPayout{InstructorID: teacher, Amount: decimal.NewFromInt(300000), Currency: "VND", Status: model.PayoutStatusCompleted}).Error)

	rep, err := repository.BackfillOrgWalletLedger(ctx, e.db)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Orders != 2 || rep.SaleEntries != 2 || rep.RefundEntries != 1 || rep.AffectedTeachers != 1 || rep.OverdrawnTeacher != 1 {
		t.Fatalf("báo cáo ghi bù: %+v, muốn 2 đơn, 2 sale, 1 refund, 1 giảng viên, 1 người rút quá", rep)
	}
	rows := e.entries(e.org.ID)
	if len(rows) != 3 {
		t.Fatalf("bút toán = %d, muốn 3 (2 sale + 1 refund): %+v", len(rows), rows)
	}
	var sum decimal.Decimal
	for _, r := range rows {
		sum = sum.Add(r.Amount)
		if r.Type == model.OrgWalletEntrySale && r.OrderID == done {
			// Phí 100.000 chia theo giá: 499/1000 → 49.900 cho item của tổ chức.
			if !r.PlatformFee.Equal(decimal.NewFromInt(49900)) || !r.Amount.Equal(decimal.NewFromInt(449100)) {
				t.Fatalf("sale đơn lẫn: %+v", r)
			}
		}
		if r.Type == model.OrgWalletEntryRefund && r.OrderID != refunded {
			t.Fatalf("refund của đơn khác: %+v", r)
		}
	}
	// Đơn hoàn: sale rồi refund bù trừ; chỉ còn sale của đơn hoàn tất.
	if !sum.Equal(decimal.NewFromInt(449100)) {
		t.Fatalf("số dư sau ghi bù = %s, muốn 449100", sum)
	}

	again, err := repository.BackfillOrgWalletLedger(ctx, e.db)
	if err != nil || again.Orders != 0 || again.SaleEntries != 0 || again.RefundEntries != 0 {
		t.Fatalf("chạy lại: %+v err=%v, muốn không ghi thêm", again, err)
	}
	if n := len(e.entries(e.org.ID)); n != 3 {
		t.Fatalf("bút toán sau chạy lại = %d, muốn 3", n)
	}
	// Không đụng yêu cầu rút.
	var payouts int64
	e.db.Model(&model.InstructorPayout{}).Where("instructor_id = ? AND status = ?", teacher, model.PayoutStatusCompleted).Count(&payouts)
	if n := payouts; n != 1 {
		t.Fatalf("yêu cầu rút bị đổi: %d", n)
	}
}

func TestRevenueReport_SplitsOrgShareFromTeacherShare(t *testing.T) {
	e := newOrgWalletEnv(t)
	orgCourse, personal := e.orgCourse("QA khoá tổ chức báo cáo"), e.course("QA khoá cá nhân báo cáo")
	teacher := e.instructorOf(personal)
	e.payOrder(e.user(), "998000", orgCourse, personal) // phí 10% = 99.800: mỗi item 49.900
	e.payOrder(e.user(), "499000", personal)            // phí 49.900

	rep := e.revenueReportBetween(time.Now().Add(-48*time.Hour), time.Now().Add(time.Hour))
	wantAmount(t, "net_revenue", rep.NetRevenue, 1497000)
	wantAmount(t, "platform_fee_amount", rep.PlatformFeeAmount, 149700)
	wantAmount(t, "org_share_amount", rep.OrgShareAmount, 449100)
	wantAmount(t, "teacher_share_amount", rep.TeacherShareAmount, 898200)
	// Bất biến: phần giảng viên của báo cáo = tổng thu nhập giảng viên theo ví.
	earn, _ := e.teacherEarnings(teacher)
	if !rep.TeacherShareAmount.Equal(earn) {
		t.Fatalf("teacher_share_amount %s != thu nhập giảng viên %s", rep.TeacherShareAmount, earn)
	}
	// Tổ chức: phần của báo cáo = số dư ví tổ chức.
	if bal := e.balance(e.org.ID); !rep.OrgShareAmount.Equal(bal) {
		t.Fatalf("org_share_amount %s != số dư ví tổ chức %s", rep.OrgShareAmount, bal)
	}
}
