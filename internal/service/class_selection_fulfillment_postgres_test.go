package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/grpc"
	"study.com/v1/internal/model"
)

// pay hoàn tất đơn như đường đối soát thanh toán thật (completePaidOrder): enrollment + xếp lớp sau commit.
func (f *csFixture) pay(orderID uuid.UUID) {
	f.t.Helper()
	var o model.Order
	if err := f.db.First(&o, "id = ?", orderID).Error; err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.payments.completePaidOrder(context.Background(), &o, &grpc.CheckTransactionResult{Found: true, TransactionID: uuid.NewString()}); err != nil {
		f.t.Fatalf("completePaidOrder: %v", err)
	}
}

func wantContent(t *testing.T, n model.Notification, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(n.Content, p) {
			t.Errorf("thông báo %q thiếu %q", n.Content, p)
		}
	}
}

func TestFulfillment_PaidOrder_PlacesStudentAndNotifies_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá trả phí", 499000)
	class := f.class(course, "Lớp tối", withMax(5))
	mustCreate(t, f.db, &model.ClassSchedule{ClassID: class.ID, DayOfWeek: 1, StartTime: "19:00", EndTime: "21:00", EffectiveFrom: *dayVN(-7)})

	order, err := f.buyNowWith(student, course.ID, pick(course.ID, class.ID))
	if err != nil {
		t.Fatal(err)
	}
	f.pay(order.ID)

	if !f.enrolled(course, student) || !f.inClass(class, student) {
		t.Fatalf("enrolled=%v inClass=%v, muốn cả hai", f.enrolled(course, student), f.inClass(class, student))
	}
	ns := f.notices(student.ID)
	if len(ns) != 1 {
		t.Fatalf("học viên nhận %d thông báo, muốn 1", len(ns))
	}
	wantContent(t, ns[0], "Bạn đã được xếp vào lớp Lớp tối của khoá Khoá trả phí", "Buổi học tiếp theo")
	if ns[0].ReferenceType == nil || *ns[0].ReferenceType != "class" || ns[0].ReferenceID == nil || *ns[0].ReferenceID != class.ID {
		t.Errorf("reference = %v/%v, muốn class/%s", ns[0].ReferenceType, ns[0].ReferenceID, class.ID)
	}
	var data map[string]any
	if err := json.Unmarshal(ns[0].Data, &data); err != nil || data["course_id"] != course.ID.String() || data["class_id"] != class.ID.String() {
		t.Errorf("data = %s (%v), muốn {course_id, class_id}", ns[0].Data, err)
	}
	if len(f.notices(teacher.ID)) != 0 {
		t.Error("giảng viên không cần thông báo khi xếp lớp thành công")
	}
}

func TestFulfillment_ClassFullAtPayment_EnrollsWithoutClassAndNotifies_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, classTeacher, student := f.user("teacher"), f.user("class-teacher"), f.user("student")
	course := f.course(teacher, "Khoá đua chỗ", 499000)
	class := f.class(course, "Lớp 1 chỗ", withMax(1))
	f.teach(class, classTeacher)

	order, err := f.buyNowWith(student, course.ID, pick(course.ID, class.ID)) // lúc đặt còn chỗ
	if err != nil {
		t.Fatal(err)
	}
	f.seat(class, 1) // người khác chiếm chỗ cuối trước khi thanh toán xong
	f.pay(order.ID)

	var paid model.Order
	f.db.First(&paid, "id = ?", order.ID)
	if paid.Status != "completed" || !f.enrolled(course, student) {
		t.Fatalf("đơn phải hoàn tất và học viên vẫn ở trong khoá: status=%s enrolled=%v", paid.Status, f.enrolled(course, student))
	}
	if f.inClass(class, student) {
		t.Fatal("lớp đã đầy nhưng học viên vẫn bị xếp vào")
	}
	if ns := f.notices(student.ID); len(ns) != 1 {
		t.Errorf("học viên nhận %d thông báo, muốn 1", len(ns))
	} else {
		wantContent(t, ns[0], "Lớp Lớp 1 chỗ đã đủ chỗ", "giáo viên sẽ xếp lớp")
	}
	for name, u := range map[string]model.User{"giảng viên chủ khoá": teacher, "giảng viên của lớp": classTeacher} {
		ns := f.notices(u.ID)
		if len(ns) != 1 {
			t.Errorf("%s nhận %d thông báo, muốn 1", name, len(ns))
			continue
		}
		wantContent(t, ns[0], "đã đăng ký khoá Khoá đua chỗ", "lớp Lớp 1 chỗ đã đầy", "cần xếp lớp")
	}
}

func TestFulfillment_NoPick_NotifiesInstructorOnlyWhenCourseHasClasses_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	withClasses, without := f.course(teacher, "Khoá có lớp", 499000), f.course(teacher, "Khoá không lớp", 499000)
	f.class(withClasses, "Lớp mở")
	// "without" là khoá tự học: không có lớp nào (khoá tự học không có lớp), nên người dạy không được báo xếp lớp.

	for _, c := range []model.Course{withClasses, without} {
		order, err := f.buyNowWith(student, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		f.pay(order.ID)
	}
	ns := f.notices(teacher.ID)
	if len(ns) != 1 {
		t.Fatalf("giảng viên nhận %d thông báo, muốn 1 (chỉ cho khoá có lớp đang hoạt động)", len(ns))
	}
	wantContent(t, ns[0], "vừa đăng ký khoá Khoá có lớp", "cần xếp lớp")
	if ns[0].ReferenceType == nil || *ns[0].ReferenceType != "course" || *ns[0].ReferenceID != withClasses.ID {
		t.Errorf("reference = %v/%v, muốn course/%s", ns[0].ReferenceType, ns[0].ReferenceID, withClasses.ID)
	}
	if len(f.notices(student.ID)) != 0 {
		t.Error("học viên không chọn lớp thì không nhận thông báo xếp lớp")
	}
}

func TestFulfillment_ClosedClassAfterPick_StillEnrolls_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá lớp đóng", 499000)
	class := f.class(course, "Sắp đóng")
	order, err := f.buyNowWith(student, course.ID, pick(course.ID, class.ID))
	if err != nil {
		t.Fatal(err)
	}
	f.db.Model(&class).Update("status", "archived")
	f.pay(order.ID)
	if !f.enrolled(course, student) || f.inClass(class, student) {
		t.Fatalf("enrolled=%v inClass=%v, muốn ở trong khoá nhưng không vào lớp đã lưu trữ", f.enrolled(course, student), f.inClass(class, student))
	}
	if len(f.notices(student.ID)) != 1 || len(f.notices(teacher.ID)) != 1 {
		t.Errorf("thông báo học viên=%d giảng viên=%d, muốn 1/1", len(f.notices(student.ID)), len(f.notices(teacher.ID)))
	}
}

func TestFulfillment_RerunIsIdempotent_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher, placed, bumped := f.user("teacher"), f.user("placed"), f.user("bumped")
	course := f.course(teacher, "Khoá chạy lại", 499000)
	open := f.class(course, "Còn chỗ")
	// Khoá của `bumped` chỉ có một lớp: không có lớp thay thế nên rơi vào nhánh "đầy, chờ giáo viên xếp".
	tinyCourse := f.course(teacher, "Khoá một lớp", 499000)
	tiny := f.class(tinyCourse, "Một chỗ", withMax(1))

	// `placed` vào được lớp; `bumped` chọn lớp 1 chỗ rồi bị người khác chiếm trước khi thanh toán xong (nhánh đầy).
	okOrder, err := f.buyNowWith(placed, course.ID, pick(course.ID, open.ID))
	if err != nil {
		t.Fatal(err)
	}
	fullOrder, err := f.buyNowWith(bumped, tinyCourse.ID, pick(tinyCourse.ID, tiny.ID))
	if err != nil {
		t.Fatal(err)
	}
	f.seat(tiny, 1)
	f.pay(okOrder.ID)
	f.pay(fullOrder.ID)

	total := func() int { return len(f.notices(placed.ID)) + len(f.notices(bumped.ID)) + len(f.notices(teacher.ID)) }
	before := total()
	if before != 3 { // placed: 1; bumped: 1 (đầy); giảng viên: 1 (cần xếp lớp)
		t.Fatalf("sau lần chạy đầu có %d thông báo, muốn 3", before)
	}
	for _, o := range []struct {
		u  model.User
		id uuid.UUID
	}{{placed, okOrder.ID}, {bumped, fullOrder.ID}} {
		var items []model.OrderItem
		f.db.Where("order_id = ?", o.id).Find(&items)
		f.sel.AssignOrderClasses(ctx, o.u.ID, o.id, items) // reconcile gọi lại hai lần
		f.sel.AssignOrderClasses(ctx, o.u.ID, o.id, items)
	}
	if after := total(); after != before {
		t.Errorf("chạy lại làm số thông báo %d -> %d, muốn giữ nguyên", before, after)
	}
	var rows int64
	f.db.Model(&model.StudentClass{}).Where("student_id = ? AND class_id = ?", placed.ID, open.ID).Count(&rows)
	if rows != 1 || f.inClass(tiny, bumped) {
		t.Errorf("placed có %d dòng trong lớp (muốn 1); bumped trong lớp đầy=%v (muốn false)", rows, f.inClass(tiny, bumped))
	}
}

func TestFulfillment_FreeOrderPlacesStudent_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá miễn phí", 0)
	class := f.class(course, "Lớp miễn phí")
	if _, err := f.buyNowWith(student, course.ID, pick(course.ID, class.ID)); err != nil {
		t.Fatal(err)
	}
	if !f.enrolled(course, student) || !f.inClass(class, student) {
		t.Fatalf("đơn 0đ: enrolled=%v inClass=%v, muốn cả hai", f.enrolled(course, student), f.inClass(class, student))
	}
	if len(f.notices(student.ID)) != 1 {
		t.Errorf("học viên nhận %d thông báo, muốn 1", len(f.notices(student.ID)))
	}
}
