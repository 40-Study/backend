package service

// Ví doanh thu tổ chức (Postgres thật, schema tạm): đi qua đường hoàn tất đơn và hoàn tiền thật.
//   - đơn khoá của tổ chức ghi có ví tổ chức (sau phí đã chốt), không vào thu nhập giảng viên;
//   - đơn khoá cá nhân giữ nguyên (không có bút toán, giảng viên nhận phần sau phí);
//   - đơn lẫn hai loại khoá chia phí theo tỉ lệ, mỗi bên nhận đúng phần của mình;
//   - hoàn tiền ghi bút toán âm đối ứng, hoàn lặp lại không ghi thêm;
//   - webhook / đối soát lặp lại không ghi có hai lần.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type orgWalletEnv struct {
	*orderFixture
	org      model.Organization
	wallet   *repository.OrgWalletRepository
	walletSV *OrgWalletService
	teachers *repository.WalletRepository
}

func newOrgWalletEnv(t *testing.T) *orgWalletEnv {
	t.Helper()
	f := newOrderFixture(t)
	org := model.Organization{Name: "QA ví tổ chức " + uuid.NewString()[:6]}
	if err := f.db.Create(&org).Error; err != nil {
		t.Fatalf("tạo tổ chức: %v", err)
	}
	wallet := repository.NewOrgWalletRepository(f.db)
	return &orgWalletEnv{orderFixture: f, org: org, wallet: wallet, walletSV: NewOrgWalletService(wallet), teachers: repository.NewWalletRepository(f.db)}
}

// orgCourse: khoá 499.000đ đã xuất bản, thuộc tổ chức của env (người tạo vẫn là giảng viên).
func (e *orgWalletEnv) orgCourse(title string) uuid.UUID {
	e.t.Helper()
	id := e.course(title)
	e.exec("UPDATE courses SET organization_id = ? WHERE id = ?", e.org.ID, id)
	return id
}

// payOrder tạo đơn cho học viên, mở phiên thanh toán và hoàn tất bằng giao dịch ngân hàng khớp tiền qua
// PaymentService.CheckAndProcessPayment thật, với phí nền tảng 10% được chốt như lúc chạy thật.
func (e *orgWalletEnv) payOrder(student uuid.UUID, total string, courses ...uuid.UUID) uuid.UUID {
	e.t.Helper()
	order := e.createOrder(student, courses...)
	exp := time.Now().Add(time.Hour).Truncate(time.Second)
	e.exec("UPDATE orders SET status = 'processing', payment_transaction_id = 'PAYQA-ORGW', payment_code = 'PAYQA-ORGW', payment_code_expired_at = ?, created_at = ? WHERE id = ?",
		exp, exp.Add(-23*time.Hour), order.ID)
	settings := repository.NewPlatformSettingRepository(e.db)
	if err := settings.SetPlatformFeePercent(context.Background(), decimal.NewFromInt(10), student); err != nil {
		e.t.Fatalf("đặt phí nền tảng: %v", err)
	}
	pay := NewPaymentService(repository.NewOrderRepository(e.db), repository.NewOrderStatusHistoryRepository(e.db),
		repository.NewEnrollmentRepository(e.db), nil, &fakeBankLookup{result: bankPaidAmount(time.Now(), total)}, settings)
	if _, err := pay.CheckAndProcessPayment(context.Background(), order.ID, student, false); err != nil {
		e.t.Fatalf("hoàn tất đơn: %v", err)
	}
	if st := e.orderStatus(order.ID); st != "completed" {
		e.t.Fatalf("đơn %q, muốn completed", st)
	}
	return order.ID
}

func (e *orgWalletEnv) entries(orgID uuid.UUID) []model.OrgWalletTransaction {
	e.t.Helper()
	var rows []model.OrgWalletTransaction
	if err := e.db.Where("organization_id = ?", orgID).Order("type DESC, created_at").Find(&rows).Error; err != nil {
		e.t.Fatalf("đọc sổ ví tổ chức: %v", err)
	}
	return rows
}

func (e *orgWalletEnv) balance(orgID uuid.UUID) decimal.Decimal {
	e.t.Helper()
	w, err := e.walletSV.GetWallet(context.Background(), orgID)
	if err != nil {
		e.t.Fatal(err)
	}
	return w.Balance
}

func (e *orgWalletEnv) teacherEarnings(teacher uuid.UUID) (decimal.Decimal, int) {
	e.t.Helper()
	got, err := e.teachers.GetTeacherEarnings(teacher)
	if err != nil {
		e.t.Fatal(err)
	}
	rows, _, err := e.teachers.GetTeacherTransactions(teacher, repository.TeacherTransactionFilter{}, 1, 50)
	if err != nil {
		e.t.Fatal(err)
	}
	return got.TotalEarnings, len(rows)
}

func (e *orgWalletEnv) refundOrder(orderID uuid.UUID) error {
	_, err := e.adminOrderService().RefundOrder(context.Background(), uuid.New(), orderID, "QA hoàn tiền", "manual_bank_transfer", "FT-QA-ORGW")
	return err
}

func TestOrgWallet_OrgCourseSaleCreditsOrgNotTeacher(t *testing.T) {
	e := newOrgWalletEnv(t)
	course := e.orgCourse("QA khoá tổ chức")
	teacher := e.instructorOf(course)
	orderID := e.payOrder(e.user(), "499000", course)

	rows := e.entries(e.org.ID)
	if len(rows) != 1 {
		t.Fatalf("bút toán = %d, muốn 1: %+v", len(rows), rows)
	}
	r := rows[0]
	if r.Type != model.OrgWalletEntrySale || r.OrderID != orderID || r.CourseID != course ||
		!r.GrossAmount.Equal(decimal.NewFromInt(499000)) || !r.PlatformFee.Equal(decimal.RequireFromString("49900")) ||
		!r.Amount.Equal(decimal.RequireFromString("449100")) {
		t.Fatalf("bút toán sale sai: %+v", r)
	}
	if got := e.balance(e.org.ID); !got.Equal(decimal.RequireFromString("449100")) {
		t.Fatalf("số dư tổ chức = %s, muốn 449100", got)
	}
	earn, txs := e.teacherEarnings(teacher)
	if !earn.IsZero() || txs != 0 {
		t.Fatalf("giảng viên của khoá tổ chức: earnings=%s lịch sử=%d, muốn 0 và 0", earn, txs)
	}
}

func TestOrgWallet_PersonalCourseSaleUnchanged(t *testing.T) {
	e := newOrgWalletEnv(t)
	course := e.course("QA khoá cá nhân")
	teacher := e.instructorOf(course)
	e.payOrder(e.user(), "499000", course)

	var n int64
	e.db.Model(&model.OrgWalletTransaction{}).Count(&n)
	var wallets int64
	e.db.Model(&model.OrgWallet{}).Count(&wallets)
	if n != 0 || wallets != 0 {
		t.Fatalf("khoá cá nhân ghi sổ tổ chức: %d bút toán, %d ví", n, wallets)
	}
	earn, txs := e.teacherEarnings(teacher)
	if !earn.Equal(decimal.RequireFromString("449100")) || txs != 1 {
		t.Fatalf("giảng viên khoá cá nhân: earnings=%s lịch sử=%d, muốn 449100 và 1", earn, txs)
	}
}

func TestOrgWallet_MixedOrderSplitsFeeBetweenOrgAndTeacher(t *testing.T) {
	e := newOrgWalletEnv(t)
	orgCourse, personal := e.orgCourse("QA khoá tổ chức"), e.course("QA khoá cá nhân")
	teacher := e.instructorOf(personal)
	e.payOrder(e.user(), "998000", orgCourse, personal)

	rows := e.entries(e.org.ID)
	if len(rows) != 1 || !rows[0].PlatformFee.Equal(decimal.NewFromInt(49900)) || !rows[0].Amount.Equal(decimal.RequireFromString("449100")) {
		t.Fatalf("phần tổ chức trong đơn lẫn: %+v", rows)
	}
	if earn, txs := e.teacherEarnings(teacher); !earn.Equal(decimal.RequireFromString("449100")) || txs != 1 {
		t.Fatalf("phần giảng viên trong đơn lẫn: earnings=%s lịch sử=%d", earn, txs)
	}
}

func TestOrgWallet_RefundWritesNegativeEntryOnce(t *testing.T) {
	e := newOrgWalletEnv(t)
	course := e.orgCourse("QA khoá tổ chức hoàn")
	orderID := e.payOrder(e.user(), "499000", course)

	if err := e.refundOrder(orderID); err != nil {
		t.Fatalf("hoàn tiền: %v", err)
	}
	rows := e.entries(e.org.ID)
	if len(rows) != 2 {
		t.Fatalf("bút toán sau hoàn = %d, muốn 2 (sale + refund): %+v", len(rows), rows)
	}
	var refund *model.OrgWalletTransaction
	for i := range rows {
		if rows[i].Type == model.OrgWalletEntryRefund {
			refund = &rows[i]
		}
	}
	if refund == nil || !refund.Amount.Equal(decimal.RequireFromString("-449100")) || !refund.GrossAmount.Equal(decimal.NewFromInt(-499000)) ||
		!refund.PlatformFee.Equal(decimal.NewFromInt(-49900)) || refund.OrderID != orderID {
		t.Fatalf("bút toán refund sai: %+v", refund)
	}
	if got := e.balance(e.org.ID); !got.IsZero() {
		t.Fatalf("số dư sau hoàn = %s, muốn 0", got)
	}

	// Hoàn lần hai bị từ chối và không ghi thêm; gọi thẳng đường ghi cũng idempotent.
	if err := e.refundOrder(orderID); !errors.Is(err, ErrOrderAlreadyRefunded) {
		t.Fatalf("hoàn lần hai: %v, muốn ErrOrderAlreadyRefunded", err)
	}
	if n, err := e.wallet.DebitOrderRefund(context.Background(), orderID, time.Now()); err != nil || n != 0 {
		t.Fatalf("DebitOrderRefund lặp: n=%d err=%v, muốn 0", n, err)
	}
	if got := len(e.entries(e.org.ID)); got != 2 {
		t.Fatalf("bút toán sau hoàn lặp = %d, muốn 2", got)
	}
}

func TestOrgWallet_RepeatedCompletionDoesNotDoubleCredit(t *testing.T) {
	e := newOrgWalletEnv(t)
	course := e.orgCourse("QA khoá tổ chức lặp")
	student := e.user()
	orderID := e.payOrder(student, "499000", course)

	// Webhook / vòng đối soát chạy lại trên đơn đã completed.
	pay := e.paymentServiceWith(&fakeBankLookup{result: bankPaidAmount(time.Now(), "499000")}, nil)
	for i := 0; i < 2; i++ {
		if _, err := pay.CheckAndProcessPayment(context.Background(), orderID, student, false); err != nil {
			t.Fatalf("kiểm tra lại đơn đã hoàn tất: %v", err)
		}
	}
	// Và gọi thẳng đường ghi có: ràng buộc duy nhất (order_item_id, type) chặn ghi trùng.
	if n, err := e.wallet.CreditOrderSales(context.Background(), orderID); err != nil || n != 0 {
		t.Fatalf("CreditOrderSales lặp: n=%d err=%v, muốn 0", n, err)
	}
	if got := len(e.entries(e.org.ID)); got != 1 {
		t.Fatalf("bút toán = %d, muốn 1", got)
	}
	if got := e.balance(e.org.ID); !got.Equal(decimal.RequireFromString("449100")) {
		t.Fatalf("số dư = %s, muốn 449100", got)
	}
}

func TestOrgWallet_TransactionsListIsPagedAndScopedToOrg(t *testing.T) {
	e := newOrgWalletEnv(t)
	other := model.Organization{Name: "QA ví tổ chức khác " + uuid.NewString()[:6]}
	if err := e.db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	otherCourse := e.course("QA khoá tổ chức khác")
	e.exec("UPDATE courses SET organization_id = ? WHERE id = ?", other.ID, otherCourse)
	e.payOrder(e.user(), "499000", otherCourse)

	for i := 0; i < 3; i++ {
		e.payOrder(e.user(), "499000", e.orgCourse("QA khoá tổ chức trang"))
	}
	ctx := context.Background()
	first, err := e.walletSV.ListTransactions(ctx, e.org.ID, 1, 2)
	if err != nil || first.TotalCount != 3 || first.TotalPages != 2 || len(first.Transactions) != 2 {
		t.Fatalf("trang 1: %+v err=%v", first, err)
	}
	second, err := e.walletSV.ListTransactions(ctx, e.org.ID, 2, 2)
	if err != nil || len(second.Transactions) != 1 || second.Transactions[0].ID == first.Transactions[0].ID || second.Transactions[0].ID == first.Transactions[1].ID {
		t.Fatalf("trang 2: %+v err=%v", second, err)
	}
	if first.Transactions[0].OrderNumber == "" || first.Transactions[0].CourseName == "" {
		t.Fatalf("thiếu mã đơn / tên khoá: %+v", first.Transactions[0])
	}
	if w, _ := e.walletSV.GetWallet(ctx, e.org.ID); !w.Balance.Equal(decimal.RequireFromString("1347300")) || w.EntryCount != 3 {
		t.Fatalf("ví tổ chức chính: %+v, muốn số dư 1347300 và 3 bút toán", w)
	}
	if empty, _ := e.walletSV.GetWallet(ctx, uuid.New()); !empty.Balance.IsZero() || empty.EntryCount != 0 {
		t.Fatalf("tổ chức chưa có ví: %+v, muốn toàn số 0", empty)
	}
}
