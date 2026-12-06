package service

// Xếp thay thế khi lớp đã chọn đầy/đóng, kết quả xếp lớp trên đơn, và nhả chỗ khi mất ghi danh (Postgres thật).

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// session tạo một buổi học cụ thể của lớp vào ngày dayVN(n), 19:00-21:00.
func (f *csFixture) session(class model.Class, n int, status model.ClassSessionStatus) model.ClassSession {
	f.t.Helper()
	se := model.ClassSession{ClassID: class.ID, SessionNumber: 1, Date: *dayVN(n), StartTime: "19:00", EndTime: "21:00", Status: status}
	mustCreate(f.t, f.db, &se)
	return se
}

// buyAndPay mua + thanh toán khoá với lớp đã chọn, trả mã đơn.
func (f *csFixture) buyAndPay(student model.User, course model.Course, class model.Class) uuid.UUID {
	f.t.Helper()
	order, err := f.buyNowWith(student, course.ID, pick(course.ID, class.ID)) // lúc đặt lớp còn chỗ
	if err != nil {
		f.t.Fatal(err)
	}
	return order.ID
}

func (f *csFixture) orderItem(orderID, studentID uuid.UUID) (cls *uuid.UUID, name, placement *string, first *time.Time) {
	f.t.Helper()
	resp, err := f.orders.GetOrderByID(context.Background(), orderID, studentID, false)
	if err != nil || len(resp.Items) != 1 {
		f.t.Fatalf("GetOrderByID: %v items=%v", err, resp)
	}
	it := resp.Items[0]
	return it.ClassID, it.ClassName, it.ClassPlacement, it.FirstSessionAt
}

func strOrNil(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func TestFallback_PickedClassFull_PlacesInEarliestOpenClassAndNotifies_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá thay thế", 499000)
	picked := f.class(course, "Lớp chọn", withMax(1), startsOn(1))
	later := f.class(course, "Lớp muộn", withMax(10), startsOn(20))
	earliest := f.class(course, "Lớp sớm", withMax(10), startsOn(5))
	f.session(earliest, 6, model.SessionScheduled)
	f.session(earliest, 3, model.SessionCancelled) // buổi huỷ không tính là buổi đầu tiên

	orderID := f.buyAndPay(student, course, picked)
	f.seat(picked, 1) // người khác chiếm chỗ cuối trước khi thanh toán xong
	f.pay(orderID)

	if f.inClass(picked, student) || f.inClass(later, student) || !f.inClass(earliest, student) {
		t.Fatalf("inPicked=%v inLater=%v inEarliest=%v, muốn chỉ ở lớp có start_date sớm nhất", f.inClass(picked, student), f.inClass(later, student), f.inClass(earliest, student))
	}
	ns := f.notices(student.ID)
	if len(ns) != 1 {
		t.Fatalf("học viên nhận %d thông báo, muốn 1", len(ns))
	}
	wantContent(t, ns[0], "Lớp Lớp chọn đã đủ chỗ, bạn được xếp vào lớp Lớp sớm")
	if ns[0].ReferenceID == nil || *ns[0].ReferenceID != earliest.ID {
		t.Errorf("reference = %v, muốn lớp được xếp %s", ns[0].ReferenceID, earliest.ID)
	}
	if len(f.notices(teacher.ID)) != 0 {
		t.Error("đã xếp được lớp thay thế thì giảng viên không cần xếp tay")
	}
	if f.classAssignedAt(orderID) == nil {
		t.Error("bước xếp lớp đã xong, phải đánh dấu")
	}

	cls, name, placement, first := f.orderItem(orderID, student.ID)
	if cls == nil || *cls != earliest.ID || strOrNil(name) != "Lớp sớm" || strOrNil(placement) != ClassPlacementReassigned {
		t.Errorf("đơn: class=%v name=%s placement=%s, muốn lớp sớm + reassigned", cls, strOrNil(name), strOrNil(placement))
	}
	want := time.Date(dayVN(6).Year(), dayVN(6).Month(), dayVN(6).Day(), 19, 0, 0, 0, vnZone)
	if first == nil || !first.Equal(want) {
		t.Errorf("first_session_at = %v, muốn %v", first, want)
	}
}

func TestFallback_SameStartDate_PrefersMostFreeSeats_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá chọn chỗ", 499000)
	picked := f.class(course, "Lớp chọn", withMax(1), startsOn(1))
	few := f.class(course, "Lớp ít chỗ", withMax(5), startsOn(7))
	many := f.class(course, "Lớp nhiều chỗ", withMax(5), startsOn(7))
	f.seat(few, 3)
	f.seat(many, 1)

	orderID := f.buyAndPay(student, course, picked)
	f.seat(picked, 1)
	f.pay(orderID)

	if !f.inClass(many, student) || f.inClass(few, student) {
		t.Fatalf("inMany=%v inFew=%v, muốn lớp nhiều chỗ trống hơn", f.inClass(many, student), f.inClass(few, student))
	}
}

func TestFallback_SkipsFullEndedAndInactiveClasses_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá lọc lớp", 499000)
	picked := f.class(course, "Lớp chọn", withMax(1), startsOn(1))
	full := f.class(course, "Lớp đầy", withMax(1), startsOn(2))
	ended := f.class(course, "Lớp đã hết", startsOn(-30), endsOn(-1))
	closed := f.class(course, "Lớp đóng", withStatus("archived"), startsOn(3))
	open := f.class(course, "Lớp mở", startsOn(40))
	f.seat(full, 1)

	orderID := f.buyAndPay(student, course, picked)
	f.seat(picked, 1)
	f.pay(orderID)

	for _, c := range []model.Class{full, ended, closed} {
		if f.inClass(c, student) {
			t.Errorf("không được xếp vào %s", c.Name)
		}
	}
	if !f.inClass(open, student) {
		t.Error("phải xếp vào lớp mở duy nhất còn chỗ")
	}
}

func TestFallback_NoOtherOpenClass_StaysPendingAndNotifies_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, classTeacher, student := f.user("teacher"), f.user("class-teacher"), f.user("student")
	course := f.course(teacher, "Khoá không lớp thay", 499000)
	picked := f.class(course, "Lớp duy nhất", withMax(1))
	f.teach(picked, classTeacher)

	orderID := f.buyAndPay(student, course, picked)
	f.seat(picked, 1)
	f.pay(orderID)

	if !f.enrolled(course, student) || f.inClass(picked, student) {
		t.Fatalf("enrolled=%v inClass=%v, muốn vào khoá nhưng chưa có lớp", f.enrolled(course, student), f.inClass(picked, student))
	}
	if ns := f.notices(student.ID); len(ns) != 1 {
		t.Errorf("học viên nhận %d thông báo, muốn 1", len(ns))
	} else {
		wantContent(t, ns[0], "Lớp Lớp duy nhất đã đủ chỗ", "giáo viên sẽ xếp lớp")
	}
	if len(f.notices(classTeacher.ID)) != 1 {
		t.Errorf("giảng viên lớp nhận %d thông báo, muốn 1 (cần xếp lớp)", len(f.notices(classTeacher.ID)))
	}
	cls, name, placement, first := f.orderItem(orderID, student.ID)
	if cls == nil || *cls != picked.ID || strOrNil(name) != "Lớp duy nhất" || strOrNil(placement) != ClassPlacementPending || first != nil {
		t.Errorf("đơn: class=%v name=%s placement=%s first=%v, muốn lớp đã chọn + pending + không có buổi", cls, strOrNil(name), strOrNil(placement), first)
	}
}

func TestFallback_RetryIsIdempotent_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá chạy lại", 499000)
	picked := f.class(course, "Lớp chọn", withMax(1), startsOn(1))
	other := f.class(course, "Lớp khác", withMax(5), startsOn(2))

	orderID := f.buyAndPay(student, course, picked)
	f.seat(picked, 1)
	f.pay(orderID)

	// Đối soát/webhook chạy lại bước xếp lớp (mục chưa được đánh dấu xong): không xếp thêm, không báo thêm.
	if err := f.db.Model(&model.OrderItem{}).Where("order_id = ?", orderID).Update("class_assigned_at", nil).Error; err != nil {
		t.Fatal(err)
	}
	f.sel.recoverGrace = 0
	f.sel.RecoverOrderClasses(context.Background(), orderID)
	f.sel.RecoverOrderClasses(context.Background(), orderID)

	var rows int64
	f.db.Model(&model.StudentClass{}).Where("student_id = ?", student.ID).Count(&rows)
	if rows != 1 || !f.inClass(other, student) {
		t.Errorf("dòng student_classes = %d inOther=%v, muốn đúng 1 dòng ở lớp khác", rows, f.inClass(other, student))
	}
	if n := len(f.notices(student.ID)); n != 1 {
		t.Errorf("học viên nhận %d thông báo, muốn 1", n)
	}
	if f.classAssignedAt(orderID) == nil {
		t.Error("lượt chạy lại phải đánh dấu xong")
	}
	if _, _, placement, _ := f.orderItem(orderID, student.ID); strOrNil(placement) != ClassPlacementReassigned {
		t.Errorf("placement = %s, muốn reassigned", strOrNil(placement))
	}
}

func TestOrderDetail_PlacedInPickedClass_Assigned_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá đúng lớp", 499000)
	class := f.class(course, "Lớp đúng", withMax(5))
	mustCreate(t, f.db, &model.ClassSchedule{ClassID: class.ID, DayOfWeek: 1, StartTime: "19:00", EndTime: "21:00", EffectiveFrom: *dayVN(-7)})

	orderID := f.buyAndPay(student, course, class)
	// Đơn chưa hoàn tất: chỉ có lớp đã chọn, chưa có kết quả xếp lớp.
	if cls, name, placement, first := f.orderItem(orderID, student.ID); cls == nil || *cls != class.ID || strOrNil(name) != "Lớp đúng" || placement != nil || first != nil {
		t.Errorf("đơn chưa trả: class=%v name=%s placement=%v first=%v", cls, strOrNil(name), placement, first)
	}
	f.pay(orderID)
	cls, _, placement, first := f.orderItem(orderID, student.ID)
	if cls == nil || *cls != class.ID || strOrNil(placement) != ClassPlacementAssigned {
		t.Errorf("đơn đã trả: class=%v placement=%s, muốn lớp đã chọn + assigned", cls, strOrNil(placement))
	}
	if first == nil || !first.After(time.Now()) {
		t.Errorf("first_session_at = %v, muốn buổi sắp tới suy từ lịch lặp", first)
	}
}

func TestOrderDetail_SelfPacedCourse_NoPlacement_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá tự học", 499000)
	order, err := f.buyNowWith(student, course.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.pay(order.ID)
	if cls, name, placement, first := f.orderItem(order.ID, student.ID); cls != nil || name != nil || placement != nil || first != nil {
		t.Errorf("khoá tự học: class=%v name=%v placement=%v first=%v, muốn tất cả null", cls, name, placement, first)
	}
}

func TestUnenroll_DropsClassMembershipKeepsRowAndFreesSeat_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student, next := f.user("teacher"), f.user("student"), f.user("next")
	course := f.course(teacher, "Khoá huỷ", 499000)
	class := f.class(course, "Lớp một chỗ", withMax(1))
	orderID := f.buyAndPay(student, course, class)
	f.pay(orderID)
	if !f.inClass(class, student) {
		t.Fatal("học viên phải vào lớp trước khi huỷ")
	}

	if err := f.enroll.Unenroll(context.Background(), student.ID, course.ID); err != nil {
		t.Fatalf("Unenroll: %v", err)
	}
	var row model.StudentClass
	if err := f.db.Where("student_id = ? AND class_id = ?", student.ID, class.ID).First(&row).Error; err != nil || row.Status != "dropped" {
		t.Fatalf("dòng lớp = %+v (%v), muốn còn dòng với status dropped", row, err)
	}
	classRepo := repository.NewClassRepository(f.db)
	if students, total, err := classRepo.GetStudents(context.Background(), class.ID, 1, 20); err != nil || total != 0 || len(students) != 0 {
		t.Errorf("danh sách lớp = %d/%d (%v), muốn rỗng (người đã rời không hiện)", len(students), total, err)
	}
	if n, err := classRepo.GetStudentCount(context.Background(), class.ID); err != nil || n != 0 {
		t.Errorf("GetStudentCount = %d (%v), muốn 0", n, err)
	}
	if f.isMember(class, student) {
		t.Error("học viên đã rời không còn là thành viên lớp")
	}

	// Chỗ đã nhả: người khác mua và vào được lớp một chỗ.
	orderNext := f.buyAndPay(next, course, class)
	f.pay(orderNext)
	if !f.inClass(class, next) {
		t.Fatal("chỗ đã nhả phải nhận được học viên khác")
	}
}

func TestRefund_DropsClassMembership_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá hoàn tiền", 499000)
	class := f.class(course, "Lớp hoàn tiền", withMax(1))
	orderID := f.buyAndPay(student, course, class)
	f.pay(orderID)
	if !f.isMember(class, student) {
		t.Fatal("học viên phải vào lớp trước khi hoàn tiền")
	}

	admin := NewAdminOrderService(repository.NewOrderRepository(f.db), repository.NewOrderItemRepository(f.db),
		repository.NewEnrollmentRepository(f.db), repository.NewCourseRepository(f.db))
	if _, err := admin.RefundOrder(context.Background(), uuid.New(), orderID, "hoàn tiền thử", "manual_bank_transfer", "FT-CLASS-REFUND"); err != nil {
		t.Fatalf("RefundOrder: %v", err)
	}
	var row model.StudentClass
	if err := f.db.Where("student_id = ? AND class_id = ?", student.ID, class.ID).First(&row).Error; err != nil || row.Status != "dropped" {
		t.Fatalf("dòng lớp sau hoàn tiền = %+v (%v), muốn còn dòng với status dropped", row, err)
	}
	if f.isMember(class, student) || f.enrolled(course, student) {
		t.Error("sau hoàn tiền học viên không còn ghi danh khoá và không còn là thành viên lớp")
	}
}

func TestUnenroll_ThenBuyAgain_ReactivatesDroppedRow_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá mua lại", 499000)
	class := f.class(course, "Lớp mua lại", withMax(1))
	f.pay(f.buyAndPay(student, course, class))
	if err := f.enroll.Unenroll(context.Background(), student.ID, course.ID); err != nil {
		t.Fatalf("Unenroll: %v", err)
	}

	f.pay(f.buyAndPay(student, course, class))
	var rows []model.StudentClass
	f.db.Where("student_id = ? AND class_id = ?", student.ID, class.ID).Find(&rows)
	if len(rows) != 1 || rows[0].Status != "active" || !f.isMember(class, student) {
		t.Fatalf("dòng lớp = %+v, muốn đúng 1 dòng đã bật lại active", rows)
	}
}

func TestUnenroll_DroppedRowNotReactivatedWhenClassFilledMeanwhile_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá đầy lại", 499000)
	class := f.class(course, "Lớp đầy lại", withMax(1))
	f.pay(f.buyAndPay(student, course, class))
	if err := f.enroll.Unenroll(context.Background(), student.ID, course.ID); err != nil {
		t.Fatalf("Unenroll: %v", err)
	}
	orderAgain := f.buyAndPay(student, course, class) // lúc đặt còn chỗ
	f.seat(class, 1)                                  // người khác lấp chỗ trước khi thanh toán xong
	f.pay(orderAgain)

	if f.isMember(class, student) {
		t.Error("lớp đã đầy: dòng dropped không được bật lại vượt sĩ số")
	}
	if pending := f.notices(student.ID); len(pending) == 0 {
		t.Error("học viên phải được báo chưa xếp được lớp")
	}
}

func TestOpenClasses_NoEndDate_AllSessionsPast_NotOffered_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher := f.user("teacher")
	course := f.course(teacher, "Khoá lớp trôi", 499000)
	over := f.class(course, "Lớp đã học xong", startsOn(-30))
	f.session(over, -3, model.SessionCompleted)
	running := f.class(course, "Lớp còn buổi", startsOn(-30))
	f.session(running, -3, model.SessionCompleted)
	f.session(running, 2, model.SessionScheduled)
	unscheduled := f.class(course, "Lớp chưa xếp lịch", startsOn(-30))
	recurring := f.class(course, "Lớp lịch lặp", startsOn(-30))
	f.session(recurring, -3, model.SessionCompleted)
	mustCreate(t, f.db, &model.ClassSchedule{ClassID: recurring.ID, DayOfWeek: 2, StartTime: "19:00", EndTime: "21:00", EffectiveFrom: *dayVN(-30)})

	got, err := f.sel.OpenClasses(context.Background(), course.ID, uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, c := range got {
		names[c.Name] = true
	}
	if names[over.Name] || !names[running.Name] || !names[unscheduled.Name] || !names[recurring.Name] {
		t.Errorf("lớp được mở = %v, muốn bỏ đúng lớp đã học xong", names)
	}
	if _, err := f.sel.ResolveClassPick(context.Background(), course.ID, over.ID); err == nil {
		t.Error("ResolveClassPick phải từ chối lớp đã học xong theo lịch (CLASS_NOT_OPEN)")
	}
}

// isMember: học viên đang là thành viên (active) của lớp, khác inClass (đếm cả dòng dropped).
func (f *csFixture) isMember(class model.Class, u model.User) bool {
	f.t.Helper()
	got, err := repository.NewClassSelectionRepository(f.db).MemberClassIDs(context.Background(), u.ID, []uuid.UUID{class.ID})
	if err != nil {
		f.t.Fatal(err)
	}
	return got[class.ID]
}
