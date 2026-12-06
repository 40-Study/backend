package service

// Chỗ lớp được nhả do huỷ ghi danh hoặc hoàn tiền thì báo người đang chờ khai giảng, đúng một lần (Postgres thật).

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// fullClassWithWaiter: lớp một chỗ do student giữ (đã mua + thanh toán), waiter đăng ký chờ vì khoá hết chỗ.
func fullClassWithWaiter(t *testing.T, f *cohortFixture) (courseID, orderID, studentID uuid.UUID, waiter model.User) {
	t.Helper()
	teacher, student := f.user("teacher"), f.user("student")
	waiter = f.user("waiter")
	course := f.cohortCourse(teacher, "Cohort nhả chỗ", 499000)
	class := f.class(course, "Lớp một chỗ", withMax(1))
	orderID = f.buyAndPay(student, course, class)
	f.pay(orderID)
	if !f.isMember(class, student) {
		t.Fatal("học viên phải giữ chỗ cuối của lớp")
	}
	f.subscribe(course.ID, waiter)
	return course.ID, orderID, student.ID, waiter
}

func TestIntake_UnenrollReleasingSeatNotifiesWaiterOnce_Postgres(t *testing.T) {
	f := newCohortFixture(t)
	f.enroll.SetOpenNotifier(f.intake)
	courseID, _, studentID, waiter := fullClassWithWaiter(t, f)
	if n := len(f.intakeNotices(waiter)); n != 0 {
		t.Fatalf("trước khi nhả chỗ có %d thông báo, muốn 0", n)
	}

	if err := f.enroll.Unenroll(context.Background(), studentID, courseID); err != nil {
		t.Fatalf("Unenroll: %v", err)
	}
	if n := len(f.intakeNotices(waiter)); n != 1 {
		t.Fatalf("huỷ ghi danh nhả chỗ phải báo người chờ 1 lần, có %d", n)
	}
	f.intake.NotifyIfCourseOpen(context.Background(), courseID) // gọi lại: không báo lại
	if n := len(f.intakeNotices(waiter)); n != 1 {
		t.Errorf("gọi lại báo thêm: %d thông báo, muốn 1", n)
	}
}

func TestIntake_RefundReleasingSeatNotifiesWaiterOnce_Postgres(t *testing.T) {
	f := newCohortFixture(t)
	courseID, orderID, _, waiter := fullClassWithWaiter(t, f)
	admin := NewAdminOrderService(repository.NewOrderRepository(f.db), repository.NewOrderItemRepository(f.db),
		repository.NewEnrollmentRepository(f.db), repository.NewCourseRepository(f.db))
	admin.SetOpenNotifier(f.intake)

	if _, err := admin.RefundOrder(context.Background(), uuid.New(), orderID, "hoàn tiền thử", "manual_bank_transfer", "FT-INTAKE-REFUND"); err != nil {
		t.Fatalf("RefundOrder: %v", err)
	}
	if n := len(f.intakeNotices(waiter)); n != 1 {
		t.Fatalf("hoàn tiền nhả chỗ phải báo người chờ 1 lần, có %d", n)
	}
	f.intake.NotifyIfCourseOpen(context.Background(), courseID)
	if n := len(f.intakeNotices(waiter)); n != 1 {
		t.Errorf("gọi lại báo thêm: %d thông báo, muốn 1", n)
	}
}
