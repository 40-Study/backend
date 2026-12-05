package service

// Phí sàn theo kỳ trên Postgres thật (schema tạm, isolatedAPISchema): gán mức, tạo hoá đơn, trả tiền cộng dồn hạn,
// không trả hai lần bằng một giao dịch, hết hạn thì khoá và trả tiền thì mở, nhắc trước 30 ngày đúng một lần, học
// viên của đối tác bị khoá bị chặn (bài học, lớp, bài tập, cửa hàng), mặc định an toàn khi chưa gán mức.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/grpc"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type pfNotifications struct {
	mu   sync.Mutex
	sent []dto.CreateNotificationDTO
}

func (n *pfNotifications) SendNotification(d dto.CreateNotificationDTO) error {
	n.mu.Lock()
	n.sent = append(n.sent, d)
	n.mu.Unlock()
	return nil
}

func (n *pfNotifications) titles() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]string, len(n.sent))
	for i, d := range n.sent {
		out[i] = d.Title
	}
	return out
}

// pfBank: ngân hàng giả, trả các giao dịch đã "chuyển" cho đúng mã thanh toán.
type pfBank struct {
	mu   sync.Mutex
	txns map[string][]grpc.BankTransaction
}

func (b *pfBank) pay(code, txnID, amount string, at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.txns == nil {
		b.txns = map[string][]grpc.BankTransaction{}
	}
	b.txns[code] = append(b.txns[code], grpc.BankTransaction{TransactionID: txnID, Amount: amount, Currency: "VND",
		Description: "40STUDY " + code, TransactionDate: at.In(bankTimeZone()).Format("02/01/2006 15:04:05")})
}

func (b *pfBank) CheckTransaction(_ context.Context, code string, _, _ time.Time) (*grpc.CheckTransactionResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	txns := b.txns[code]
	if len(txns) == 0 {
		return &grpc.CheckTransactionResult{Found: false}, nil
	}
	return &grpc.CheckTransactionResult{Found: true, Transactions: append([]grpc.BankTransaction(nil), txns...)}, nil
}

func (b *pfBank) IsHealthy(context.Context) (bool, error) { return true, nil }

type pfFixture struct {
	*s2Fixture
	repo  *repository.PlatformFeeRepository
	lock  *PlatformFeeLock
	svc   *PlatformFeeService
	bank  *pfBank
	notes *pfNotifications
	now   time.Time
	admin model.User
}

func newPFFixture(t *testing.T) *pfFixture {
	t.Helper()
	base := newS2Fixture(t)
	// Đồng hồ giả theo độ chính xác của timestamptz (micro giây): time.Now() trên Linux có nano giây, giá trị đọc lại từ
	// DB không còn Equal giá trị đã ghi (macOS chỉ có micro giây nên chạy local không lộ).
	f := &pfFixture{s2Fixture: base, bank: &pfBank{}, notes: &pfNotifications{}, now: time.Now().Truncate(time.Microsecond)}
	f.repo = repository.NewPlatformFeeRepository(base.db)
	f.lock = NewPlatformFeeLock(f.repo)
	f.lock.now = func() time.Time { return f.now }
	f.svc = NewPlatformFeeService(f.repo, f.lock, f.bank, f.notes)
	f.svc.now = func() time.Time { return f.now }
	f.admin = base.user("pf-admin")
	return f
}

// advance dời đồng hồ giả và xoá cache khoá (mô phỏng hết TTL).
func (f *pfFixture) advance(d time.Duration) {
	f.now = f.now.Add(d)
	f.lock.mu.Lock()
	f.lock.cache = map[string]lockCacheEntry{}
	f.lock.mu.Unlock()
}

func (f *pfFixture) tier(target string) *dto.PlatformFeeTierResponse {
	f.t.Helper()
	tier, err := f.svc.CreateTier(context.Background(), dto.PlatformFeeTierRequest{
		Target: target, Name: "QA " + target + " " + uuid.NewString()[:6], Scale: "<= 50 học viên",
		MonthlyPrice: pfDec("500000"), QuarterlyPrice: pfDec("1350000"), YearlyPrice: pfDec("4800000"),
	})
	if err != nil {
		f.t.Fatalf("tạo mức phí: %v", err)
	}
	return tier
}

func (f *pfFixture) assign(ownerType string, ownerID, tierID uuid.UUID, paidUntil *time.Time) *dto.PlatformSubscriptionResponse {
	f.t.Helper()
	sub, err := f.svc.Assign(context.Background(), f.admin.ID, dto.PlatformFeeAssignRequest{
		OwnerType: ownerType, OwnerID: ownerID, TierID: tierID, Period: model.PlatformFeePeriodMonthly, PaidUntil: paidUntil,
		// Dữ liệu test cần hạn ngắn; luật báo trước 30 ngày có test riêng.
		ForceShortNotice: true,
	})
	if err != nil {
		f.t.Fatalf("gán mức phí: %v", err)
	}
	return sub
}

// expire đặt hạn đã qua (Assign không nhận hạn quá khứ; đây là dữ liệu như sau khi hết kỳ).
func (f *pfFixture) expire(subID uuid.UUID, ago time.Duration) {
	f.t.Helper()
	if err := f.db.Model(&model.PlatformSubscription{}).Where("id = ?", subID).
		Update("paid_until", f.now.Add(-ago)).Error; err != nil {
		f.t.Fatalf("đặt hết hạn: %v", err)
	}
	f.advance(0)
}

func (f *pfFixture) invoice(id uuid.UUID) model.PlatformFeeInvoice {
	f.t.Helper()
	var inv model.PlatformFeeInvoice
	if err := f.db.First(&inv, "id = ?", id).Error; err != nil {
		f.t.Fatalf("đọc hoá đơn: %v", err)
	}
	return inv
}

func (f *pfFixture) review(bankTxnID string) model.PlatformFeePaymentReview {
	f.t.Helper()
	var rv model.PlatformFeePaymentReview
	if err := f.db.First(&rv, "bank_transaction_id = ?", bankTxnID).Error; err != nil {
		f.t.Fatalf("đọc khoản đối soát %s: %v", bankTxnID, err)
	}
	return rv
}

func (f *pfFixture) sub(id uuid.UUID) model.PlatformSubscription {
	f.t.Helper()
	var s model.PlatformSubscription
	if err := f.db.First(&s, "id = ?", id).Error; err != nil {
		f.t.Fatalf("đọc đăng ký: %v", err)
	}
	return s
}

func TestPlatformFee_NoSubscriptionIsNotEnforced(t *testing.T) {
	f := newPFFixture(t)
	teacher := f.user("pf-legacy-teacher")
	course := f.course(teacher)
	ctx := context.Background()

	if locked, _ := f.lock.OwnerLocked(ctx, model.PlatformFeeTargetTeacher, teacher.ID); locked {
		t.Fatal("giảng viên chưa được gán mức phí không được bị khoá")
	}
	if f.lock.CourseLocked(ctx, course.ID) {
		t.Fatal("khoá học của giảng viên chưa gán mức phí không được bị chặn")
	}
	my, err := f.svc.My(ctx, PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID})
	if err != nil || my.Enforced || my.Subscription != nil {
		t.Fatalf("My khi chưa gán: %+v err=%v", my, err)
	}
	if _, err := f.svc.CreateInvoice(ctx, PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID}, teacher.ID, model.PlatformFeePeriodMonthly); !errors.Is(err, ErrPlatformFeeNotEnforced) {
		t.Fatalf("tạo hoá đơn khi chưa gán: err=%v muốn ErrPlatformFeeNotEnforced", err)
	}

	// Gán lần đầu không có hạn: mặc định 30 ngày tới (không khoá ngay).
	tier := f.tier(model.PlatformFeeTargetTeacher)
	sub := f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, nil)
	if d := sub.PaidUntil.Sub(f.now); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatalf("hạn mặc định lệch: %s", d)
	}
	if locked, _ := f.lock.OwnerLocked(ctx, model.PlatformFeeTargetTeacher, teacher.ID); locked {
		t.Fatal("vừa gán mức phí không được khoá")
	}
}

func TestPlatformFee_InvoicePaymentExtendsPaidUntilOnce(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacher := f.user("pf-teacher")
	owner := PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID}
	tier := f.tier(model.PlatformFeeTargetTeacher)
	paidUntil := f.now.Add(10 * 24 * time.Hour).Truncate(time.Second)
	sub := f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, &paidUntil)

	inv, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodQuarterly)
	if err != nil {
		t.Fatalf("tạo hoá đơn: %v", err)
	}
	if !inv.Amount.Equal(pfDec("1350000")) || inv.Months != 3 || inv.Status != model.PlatformInvoicePending {
		t.Fatalf("hoá đơn quý sai: %+v", inv)
	}
	// Tạo lại cùng kỳ: dùng lại hoá đơn chờ, không sinh mã mới.
	again, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodQuarterly)
	if err != nil || again.ID != inv.ID {
		t.Fatalf("tạo lại cùng kỳ phải trả hoá đơn cũ: %v / %v", again, err)
	}

	// Chưa chuyển tiền: vẫn PENDING.
	got, err := f.svc.VerifyMyInvoice(ctx, owner, inv.ID)
	if err != nil || got.Status != model.PlatformInvoicePending {
		t.Fatalf("chưa chuyển tiền: %+v err=%v", got, err)
	}
	// Chuyển sai số tiền: báo lệch, không cộng hạn.
	f.bank.pay(inv.PaymentCode, "PF-TX-WRONG-"+uuid.NewString()[:8], "500000", f.now)
	if _, err := f.svc.VerifyMyInvoice(ctx, owner, inv.ID); !errors.Is(err, ErrPlatformFeeAmountMismatch) {
		t.Fatalf("sai số tiền: err=%v", err)
	}

	txn := "PF-TX-" + uuid.NewString()[:8]
	f.bank.pay(inv.PaymentCode, txn, "1350000", f.now)
	got, err = f.svc.VerifyMyInvoice(ctx, owner, inv.ID)
	if err != nil || got.Status != model.PlatformInvoicePaid {
		t.Fatalf("đã chuyển đúng tiền: %+v err=%v", got, err)
	}
	want := addMonthsClamped(paidUntil, 3)
	s := f.sub(sub.ID)
	if !s.PaidUntil.Equal(want) {
		t.Fatalf("còn hạn phải cộng dồn từ hạn cũ: paid_until=%s muốn %s", s.PaidUntil, want)
	}
	// Kiểm tra lại (hai lần bấm / job quét) không cộng thêm.
	if _, err := f.svc.VerifyMyInvoice(ctx, owner, inv.ID); err != nil {
		t.Fatalf("kiểm tra lại: %v", err)
	}
	if s2 := f.sub(sub.ID); !s2.PaidUntil.Equal(want) {
		t.Fatalf("kiểm tra lại không được cộng hạn lần nữa: %s", s2.PaidUntil)
	}
	var usage int64
	f.db.Model(&model.BankTransactionUsage{}).Where("bank_transaction_id = ? AND reference_type = ?", txn, model.BankTransactionReferencePlatformInvoice).Count(&usage)
	if usage != 1 {
		t.Fatalf("giao dịch ngân hàng phải được ghi dùng đúng 1 lần, có %d", usage)
	}

	// Cùng giao dịch đó không trả được hoá đơn thứ hai (cùng số tiền, mã khác nhưng ngân hàng trả lại giao dịch cũ).
	inv2, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodQuarterly)
	if err != nil {
		t.Fatalf("hoá đơn 2: %v", err)
	}
	f.bank.pay(inv2.PaymentCode, txn, "1350000", f.now)
	got, err = f.svc.VerifyMyInvoice(ctx, owner, inv2.ID)
	if err != nil || got.Status != model.PlatformInvoicePending {
		t.Fatalf("giao dịch đã dùng không được trả hoá đơn khác: %+v err=%v", got, err)
	}

	// Chủ khác không xem / kiểm tra được hoá đơn này.
	other := f.user("pf-other")
	if _, err := f.svc.VerifyMyInvoice(ctx, PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: other.ID}, inv2.ID); !errors.Is(err, ErrPlatformFeeInvoiceNF) {
		t.Fatalf("chủ khác: err=%v muốn 404", err)
	}
}

func TestPlatformFee_ExpiryLocksAndPaymentUnlocks(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacher := f.user("pf-exp-teacher")
	student := f.user("pf-exp-student")
	course := f.course(teacher)
	lesson := f.lessonOf(course)
	if err := f.db.Create(&model.Enrollment{UserID: student.ID, CourseID: course.ID}).Error; err != nil {
		t.Fatalf("ghi danh: %v", err)
	}
	tier := f.tier(model.PlatformFeeTargetTeacher)
	paidUntil := f.now.Add(5 * 24 * time.Hour)
	sub := f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, &paidUntil)
	f.expire(sub.ID, 2*24*time.Hour)

	if locked, _ := f.lock.OwnerLocked(ctx, model.PlatformFeeTargetTeacher, teacher.ID); !locked {
		t.Fatal("quá hạn phải khoá ngay (không chờ job)")
	}
	if !f.lock.CourseLocked(ctx, course.ID) {
		t.Fatal("khoá học của giảng viên quá hạn phải bị chặn")
	}

	// Học viên: không xem được nội dung bài học; giảng viên chủ khoá thì vẫn được (bị chặn ở tầng API riêng).
	lcs := NewLessonContentService(repository.NewLessonRepository(f.db), repository.NewSectionRepository(f.db),
		repository.NewCourseRepository(f.db), repository.NewEnrollmentRepository(f.db), nil)
	lcs.SetPartnerGate(f.lock)
	if _, err := lcs.GetContentsByLessonID(ctx, lesson.ID, student.ID, false); !errors.Is(err, ErrPartnerLocked) {
		t.Fatalf("học viên xem bài của đối tác hết hạn: err=%v muốn ErrPartnerLocked", err)
	}
	if _, err := lcs.GetContentsByLessonID(ctx, lesson.ID, teacher.ID, false); errors.Is(err, ErrPartnerLocked) {
		t.Fatal("chủ khoá không bị PartnerGate chặn")
	}

	// Cửa hàng: khoá bị ẩn khỏi danh sách công khai.
	courses := repository.NewCourseRepository(f.db)
	list, _, err := courses.GetAll(ctx, repository.CourseFilterDBParams{InstructorID: &teacher.ID, Status: "published", HideLockedPartners: true, Page: 1, PageSize: 20})
	if err != nil || len(list) != 0 {
		t.Fatalf("cửa hàng phải ẩn khoá của đối tác hết hạn: %d khoá, err=%v", len(list), err)
	}

	// Job: ghi LOCKED, báo khoá đúng một lần.
	res := f.svc.RunPeriodJob(ctx, f.now)
	if res.Locked != 1 || f.sub(sub.ID).Status != model.PlatformSubscriptionLocked {
		t.Fatalf("job phải ghi khoá: %+v status=%s", res, f.sub(sub.ID).Status)
	}
	if res2 := f.svc.RunPeriodJob(ctx, f.now); res2.Notices != 0 || res2.Locked != 0 {
		t.Fatalf("chạy lại job không được báo/khoá lần nữa: %+v", res2)
	}

	// Trả tiền hoá đơn job đã tạo: hạn tính từ lúc trả, mở khoá ngay.
	invs, err := f.svc.MyInvoices(ctx, PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID}, model.PlatformInvoicePending, 1, 20)
	if err != nil || len(invs.Items) != 1 {
		t.Fatalf("job phải tạo đúng 1 hoá đơn chờ: %+v err=%v", invs, err)
	}
	inv := invs.Items[0]
	f.bank.pay(inv.PaymentCode, "PF-TX-"+uuid.NewString()[:8], "500000", f.now)
	if _, err := f.svc.VerifyInvoiceAdmin(ctx, inv.ID); err != nil {
		t.Fatalf("admin kiểm tra hoá đơn: %v", err)
	}
	s := f.sub(sub.ID)
	if s.Status != model.PlatformSubscriptionActive || s.LockedAt != nil || !s.PaidUntil.After(f.now.Add(27*24*time.Hour)) {
		t.Fatalf("trả tiền phải mở khoá và hạn ~1 tháng từ lúc trả: %+v", s)
	}
	if locked, _ := f.lock.OwnerLocked(ctx, model.PlatformFeeTargetTeacher, teacher.ID); locked {
		t.Fatal("trả tiền xong phải mở khoá ngay (cache được xoá)")
	}
	if _, err := lcs.GetContentsByLessonID(ctx, lesson.ID, student.ID, false); errors.Is(err, ErrPartnerLocked) {
		t.Fatal("trả tiền xong học viên phải học lại được")
	}
	list, _, _ = courses.GetAll(ctx, repository.CourseFilterDBParams{InstructorID: &teacher.ID, Status: "published", HideLockedPartners: true, Page: 1, PageSize: 20})
	if len(list) != 1 {
		t.Fatalf("trả tiền xong khoá phải hiện lại ở cửa hàng: %d", len(list))
	}
}

func TestPlatformFee_ThirtyDayNoticeOncePerLevel(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacher := f.user("pf-notice")
	tier := f.tier(model.PlatformFeeTargetTeacher)
	paidUntil := f.now.Add(40 * 24 * time.Hour)
	sub := f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, &paidUntil)
	base := len(f.notes.titles()) // thông báo "đã được gán mức phí"

	if res := f.svc.RunPeriodJob(ctx, f.now); res.Notices != 0 || res.Invoices != 0 {
		t.Fatalf("còn 40 ngày: chưa nhắc, chưa tạo hoá đơn: %+v", res)
	}
	f.advance(11 * 24 * time.Hour) // còn 29 ngày
	res := f.svc.RunPeriodJob(ctx, f.now)
	if res.Notices != 1 || res.Invoices != 1 {
		t.Fatalf("còn 29 ngày: phải nhắc mốc 30 ngày + tạo hoá đơn: %+v", res)
	}
	if res := f.svc.RunPeriodJob(ctx, f.now.Add(time.Hour)); res.Notices != 0 || res.Invoices != 0 {
		t.Fatalf("lượt sau cùng mốc không nhắc lại: %+v", res)
	}
	f.advance(23 * 24 * time.Hour) // còn 6 ngày
	if res := f.svc.RunPeriodJob(ctx, f.now); res.Notices != 1 {
		t.Fatalf("còn 6 ngày: phải nhắc mốc 7 ngày: %+v", res)
	}
	titles := f.notes.titles()[base:]
	if len(titles) != 2 {
		t.Fatalf("phải có đúng 2 thông báo nhắc, có %v", titles)
	}
	if s := f.sub(sub.ID); s.NoticeLevel == nil || *s.NoticeLevel != 7 {
		t.Fatalf("mốc đã gửi phải là 7: %+v", s.NoticeLevel)
	}
}

func TestPlatformFee_OrgExpiryBlocksClassStudents(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	org := model.Organization{Name: "QA PF org " + uuid.NewString()[:8]}
	if err := f.db.Create(&org).Error; err != nil {
		t.Fatalf("tạo tổ chức: %v", err)
	}
	creator := f.user("pf-org-teacher")
	class := model.Class{Name: "QA PF class", Status: "active", OrganizationID: &org.ID, CreatedBy: &creator.ID}
	if err := f.db.Create(&class).Error; err != nil {
		t.Fatalf("tạo lớp: %v", err)
	}
	asg := model.Assignment{Title: "QA PF asg", Description: "d", Language: pq.StringArray{"python"}, ClassID: &class.ID}
	if err := f.db.Create(&asg).Error; err != nil {
		t.Fatalf("tạo bài tập: %v", err)
	}
	personal := model.Class{Name: "QA PF personal", Status: "active", CreatedBy: &creator.ID}
	if err := f.db.Create(&personal).Error; err != nil {
		t.Fatalf("tạo lớp cá nhân: %v", err)
	}

	owner := f.user("pf-org-owner")
	role := model.Role{Name: "ORG_OWNER", OrganizationID: &org.ID}
	if err := f.db.Create(&role).Error; err != nil {
		t.Fatalf("tạo vai: %v", err)
	}
	if err := f.db.Create(&model.UserOrganizationRole{UserID: owner.ID, RoleID: role.ID, OrganizationID: org.ID}).Error; err != nil {
		t.Fatalf("gán vai chủ trung tâm: %v", err)
	}

	tier := f.tier(model.PlatformFeeTargetOrg)
	paidUntil := f.now.Add(3 * 24 * time.Hour)
	sub := f.assign(model.PlatformFeeTargetOrg, org.ID, tier.ID, &paidUntil)
	// Thông báo phí sàn của tổ chức gửi tới chủ trung tâm.
	f.notes.mu.Lock()
	last := f.notes.sent[len(f.notes.sent)-1]
	f.notes.mu.Unlock()
	if len(last.UserIDs) != 1 || last.UserIDs[0] != owner.ID {
		t.Fatalf("thông báo gán mức của tổ chức phải tới chủ trung tâm: %+v", last.UserIDs)
	}
	if f.lock.ClassLocked(ctx, class.ID) || f.lock.AssignmentLocked(ctx, asg.ID) {
		t.Fatal("còn hạn không được chặn")
	}
	f.expire(sub.ID, time.Hour)
	if !f.lock.ClassLocked(ctx, class.ID) || !f.lock.AssignmentLocked(ctx, asg.ID) {
		t.Fatal("tổ chức hết hạn: lớp và bài tập của tổ chức phải bị chặn")
	}
	if f.lock.ClassLocked(ctx, personal.ID) {
		t.Fatal("lớp cá nhân của giảng viên (không thuộc tổ chức) không bị khoá theo tổ chức")
	}

	subSvc := &SubmissionService{}
	subSvc.SetPartnerGate(f.lock)
	if err := subSvc.requirePartnerActive(ctx, asg.ID, false); !errors.Is(err, ErrPartnerLocked) {
		t.Fatalf("học viên nộp bài lớp của tổ chức hết hạn: err=%v", err)
	}
	if err := subSvc.requirePartnerActive(ctx, asg.ID, true); err != nil {
		t.Fatalf("admin không bị chặn: %v", err)
	}
}

// Bỏ áp phí huỷ hoá đơn chờ. Tiền tới theo mã cũ (kể cả sau khi gán lại) không bao giờ tự cộng hạn: vào hàng đối soát;
// admin chọn cộng hạn thì cộng vào đăng ký hiện tại của cùng chủ.
func TestPlatformFee_OldInvoiceAfterReassignGoesToReview(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacher := f.user("pf-reassign")
	owner := PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID}
	tier := f.tier(model.PlatformFeeTargetTeacher)
	first := f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, nil)
	inv, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodMonthly)
	if err != nil {
		t.Fatalf("hoá đơn: %v", err)
	}
	if err := f.svc.Unassign(ctx, first.ID); err != nil {
		t.Fatalf("bỏ áp: %v", err)
	}
	if got := f.invoice(inv.ID); got.Status != model.PlatformInvoiceCancelled || got.CancelReason == nil || *got.CancelReason != model.PlatformInvoiceCancelUnassigned {
		t.Fatalf("bỏ áp phải huỷ hoá đơn chờ (UNASSIGNED): %+v", got)
	}
	txn := "PF-TX-" + uuid.NewString()[:8]
	f.bank.pay(inv.PaymentCode, txn, "500000", f.now)
	paidUntil := f.now.Add(10 * 24 * time.Hour).Truncate(time.Second)
	second := f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, &paidUntil)
	got, err := f.svc.VerifyInvoiceAdmin(ctx, inv.ID)
	if err != nil || got.Status != model.PlatformInvoiceCancelled || !got.ReviewPending {
		t.Fatalf("hoá đơn đã huỷ không được tự ghi nhận, phải vào đối soát: %+v err=%v", got, err)
	}
	if s := f.sub(second.ID); !s.PaidUntil.Equal(paidUntil) {
		t.Fatalf("không được cộng hạn: %s", s.PaidUntil)
	}
	rv := f.review(txn)
	out, err := f.svc.ResolvePaymentReview(ctx, f.admin.ID, rv.ID, dto.PlatformFeeResolveReviewRequest{Action: model.PlatformPaymentReviewExtend})
	if err != nil || out.Status != model.PlatformPaymentReviewResolved {
		t.Fatalf("admin cộng hạn: %+v err=%v", out, err)
	}
	if s := f.sub(second.ID); !s.PaidUntil.Equal(addMonthsClamped(paidUntil, 1)) {
		t.Fatalf("cộng hạn vào đăng ký hiện tại: %s", s.PaidUntil)
	}
	if _, err := f.svc.ResolvePaymentReview(ctx, f.admin.ID, rv.ID, dto.PlatformFeeResolveReviewRequest{Action: model.PlatformPaymentReviewExtend}); !errors.Is(err, ErrPlatformFeeReviewResolved) {
		t.Fatalf("xử lý lại phải bị từ chối: %v", err)
	}
}

func TestPlatformFee_SalesBlockedForLockedPartner(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacher := f.user("pf-sales")
	course := f.course(teacher)
	tier := f.tier(model.PlatformFeeTargetTeacher)
	sub := f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, nil)
	ctx = WithPartnerGate(ctx, f.lock)
	if err := ensureCoursePartnerActive(ctx, course.ID); err != nil {
		t.Fatalf("còn hạn phải bán được: %v", err)
	}
	f.expire(sub.ID, time.Hour)
	if err := ensureCoursePartnerActive(ctx, course.ID); !errors.Is(err, ErrPartnerLocked) {
		t.Fatalf("hết hạn không được bán / ghi danh mới: err=%v", err)
	}
}

func TestPlatformFee_JobStillServesExpiringWhenManyLocked(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	tier := f.tier(model.PlatformFeeTargetTeacher)
	locked := f.user("pf-long-locked")
	ls := f.assign(model.PlatformFeeTargetTeacher, locked.ID, tier.ID, nil)
	f.expire(ls.ID, 90*24*time.Hour)
	f.svc.RunPeriodJob(ctx, f.now) // ghi LOCKED + báo khoá: xong việc với đăng ký này

	soon := f.user("pf-soon")
	pu := f.now.Add(5 * 24 * time.Hour)
	f.assign(model.PlatformFeeTargetTeacher, soon.ID, tier.ID, &pu)
	expired, err := f.repo.ListExpiredUnprocessed(ctx, f.now, nil, 500)
	if err != nil {
		t.Fatalf("liệt kê: %v", err)
	}
	expiring, err := f.repo.ListExpiringSubscriptions(ctx, f.now, f.now.AddDate(0, 0, 30), nil, 500)
	if err != nil {
		t.Fatalf("liệt kê: %v", err)
	}
	due := append(expired, expiring...)
	for _, d := range due {
		if d.ID == ls.ID {
			t.Fatal("đăng ký đã khoá và đã báo khoá không được chiếm lượt job nữa")
		}
	}
	found := false
	for _, d := range due {
		found = found || d.OwnerID == soon.ID
	}
	if !found {
		t.Fatal("đăng ký sắp hết hạn phải được job xét")
	}
}

func TestPlatformFee_LearningListingsAndPublicListsHideLockedTeacher(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacher := f.user("pf-listing-teacher")
	student := f.user("pf-listing-student")
	course := f.course(teacher)
	f.lessonOf(course)
	if err := f.db.Create(&model.Enrollment{UserID: student.ID, CourseID: course.ID}).Error; err != nil {
		t.Fatalf("ghi danh: %v", err)
	}
	tier := f.tier(model.PlatformFeeTargetTeacher)
	sub := f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, nil)
	ctx = WithPartnerGate(ctx, f.lock)

	sections := NewSectionService(repository.NewSectionRepository(f.db), repository.NewCourseRepository(f.db), repository.NewEnrollmentRepository(f.db))
	profiles := repository.NewPublicTeacherProfileRepository(f.db)
	if _, err := sections.GetAllSections(ctx, course.ID, student.ID, false); err != nil {
		t.Fatalf("còn hạn: học viên xem chương được: %v", err)
	}
	if list, _ := profiles.ListPublishedCourses(ctx, teacher.ID); len(list) != 1 {
		t.Fatalf("còn hạn: trang giảng viên có 1 khoá, có %d", len(list))
	}

	f.expire(sub.ID, time.Hour)
	if _, err := sections.GetAllSections(ctx, course.ID, student.ID, false); !errors.Is(err, ErrPartnerLocked) {
		t.Fatalf("hết hạn: danh sách chương của học viên phải bị chặn: err=%v", err)
	}
	if _, err := sections.GetAllSections(ctx, course.ID, teacher.ID, false); errors.Is(err, ErrPartnerLocked) {
		t.Fatal("chủ khoá không bị chặn ở tầng service (bị chặn ở middleware)")
	}
	if list, _ := profiles.ListPublishedCourses(ctx, teacher.ID); len(list) != 0 {
		t.Fatalf("hết hạn: trang giảng viên công khai phải ẩn khoá, còn %d", len(list))
	}
}

// Đối tác chỉ thấy mức phí ĐANG MỞ của đúng loại mình, kèm giá từng kỳ, và không thấy số đối tác đang dùng mức đó.
func TestPlatformFee_AvailableTiersShowOnlyActiveOwnTarget(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacherTier := f.tier(model.PlatformFeeTargetTeacher)
	hidden := f.tier(model.PlatformFeeTargetTeacher)
	f.tier(model.PlatformFeeTargetOrg)
	if err := f.db.Model(&model.PlatformFeeTier{}).Where("id = ?", hidden.ID).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	teacher := f.user("pf-tiers-teacher")
	f.assign(model.PlatformFeeTargetTeacher, f.user("pf-tiers-other").ID, teacherTier.ID, nil)

	got, err := f.svc.AvailableTiers(ctx, PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != teacherTier.ID || got[0].Target != model.PlatformFeeTargetTeacher {
		t.Fatalf("chỉ mức đang mở của giảng viên: %+v", got)
	}
	raw, _ := json.Marshal(got[0])
	if strings.Contains(string(raw), "subscription_count") {
		t.Fatalf("phản hồi cho đối tác không được có subscription_count: %s", raw)
	}
	if len(got[0].Options) != 3 || got[0].SubscriptionCount != nil {
		t.Fatalf("phải có 3 kỳ và không lộ số đối tác đang dùng: options=%d count=%v", len(got[0].Options), got[0].SubscriptionCount)
	}
}
