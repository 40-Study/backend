package service

// Đăng ký báo khai giảng của khoá học theo lớp (Postgres thật): GET/POST/DELETE, các mã lỗi 404/400/409, idempotent, và trigger
// thông báo khi lớp mở (tạo active, nháp -> active, lưu trữ -> active, gia hạn end_date), đếm người chờ.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestIntake_SubscribeErrorsAndIdempotency_Postgres(t *testing.T) {
	f := newCohortFixture(t)
	ctx := context.Background()
	teacher, student := f.user("teacher"), f.user("student")
	cohort := f.cohortCourse(teacher, "Cohort", 499000)
	selfPaced := f.course(teacher, "Tự học", 499000)
	draft := f.cohortCourse(teacher, "Nháp", 499000)
	if err := f.db.Model(&draft).Update("status", model.CourseStatusDraft).Error; err != nil {
		t.Fatal(err)
	}

	assertClassErr(t, f.intake.Subscribe(ctx, uuid.New(), student.ID), http.StatusNotFound, apperr.NotFoundCode, "khoá không tồn tại")
	assertClassErr(t, f.intake.Subscribe(ctx, draft.ID, student.ID), http.StatusNotFound, apperr.NotFoundCode, "khoá chưa xuất bản")
	assertClassErr(t, f.intake.Subscribe(ctx, selfPaced.ID, student.ID), http.StatusBadRequest, CourseNotCohortCode, "khoá self_paced")

	// Đã có lớp mở còn chỗ: bảo mua luôn.
	open := f.class(cohort, "mở")
	assertClassErr(t, f.intake.Subscribe(ctx, cohort.ID, student.ID), http.StatusConflict, CourseHasOpenClassCode, "đã có lớp mở")
	if err := f.db.Model(&open).Update("status", "archived").Error; err != nil {
		t.Fatal(err)
	}

	// Đã ghi danh: 409 ALREADY_ENROLLED.
	enrolled := f.user("enrolled")
	mustCreate(t, f.db, &model.Enrollment{UserID: enrolled.ID, CourseID: cohort.ID})
	assertClassErr(t, f.intake.Subscribe(ctx, cohort.ID, enrolled.ID), http.StatusConflict, "ALREADY_ENROLLED", "đã ghi danh")

	// Chưa đăng ký → false; đăng ký (hai lần) → true, đúng một dòng.
	if on, err := f.intake.Status(ctx, cohort.ID, student.ID); err != nil || on {
		t.Fatalf("trước khi đăng ký: %v %v", on, err)
	}
	f.subscribe(cohort.ID, student)
	f.subscribe(cohort.ID, student)
	var rows int64
	f.db.Model(&model.CourseIntakeSubscription{}).Where("course_id = ? AND user_id = ?", cohort.ID, student.ID).Count(&rows)
	if on, _ := f.intake.Status(ctx, cohort.ID, student.ID); !on || rows != 1 {
		t.Fatalf("sau 2 lần đăng ký: subscribed=%v rows=%d, muốn true/1", on, rows)
	}

	// Huỷ → false, xoá dòng; huỷ lần nữa không lỗi.
	for i := 0; i < 2; i++ {
		if err := f.intake.Unsubscribe(ctx, cohort.ID, student.ID); err != nil {
			t.Fatalf("Unsubscribe lần %d: %v", i+1, err)
		}
	}
	if on, _ := f.intake.Status(ctx, cohort.ID, student.ID); on || f.subscription(cohort.ID, student.ID) != nil {
		t.Error("sau khi huỷ phải không còn dòng đăng ký")
	}
}

func TestIntake_ResubscribeAfterNotifiedResetsNotifiedAt_Postgres(t *testing.T) {
	f := newCohortFixture(t)
	ctx := context.Background()
	teacher, student := f.user("teacher"), f.user("student")
	course := f.cohortCourse(teacher, "Cohort", 499000)
	f.subscribe(course.ID, student)
	class := f.class(course, "lớp 1")
	f.intake.NotifyIfCourseOpen(ctx, course.ID)

	if row := f.subscription(course.ID, student.ID); row == nil || row.NotifiedAt == nil {
		t.Fatalf("sau khi báo phải có notified_at: %+v", row)
	}
	if on, _ := f.intake.Status(ctx, course.ID, student.ID); on {
		t.Error("đã được báo thì subscribed=false")
	}
	// Lớp đóng lại, học viên đăng ký lại: notified_at về rỗng, subscribed=true.
	if err := f.db.Model(&class).Update("status", "archived").Error; err != nil {
		t.Fatal(err)
	}
	f.subscribe(course.ID, student)
	if row := f.subscription(course.ID, student.ID); row == nil || row.NotifiedAt != nil {
		t.Fatalf("đăng ký lại phải đặt notified_at = nil: %+v", row)
	}
	if on, _ := f.intake.Status(ctx, course.ID, student.ID); !on {
		t.Error("đăng ký lại phải subscribed=true")
	}
}

func TestIntake_NotifyOnClassActivation_Postgres(t *testing.T) {
	f := newCohortFixture(t)
	ctx := context.Background()
	teacher := f.user("teacher")
	course := f.cohortCourse(teacher, "Lập trình Go", 499000)
	other := f.cohortCourse(teacher, "Khoá khác", 499000)
	a, b, bystander, otherWaiter := f.user("a"), f.user("b"), f.user("bystander"), f.user("other-waiter")
	f.subscribe(course.ID, a)
	f.subscribe(course.ID, b)
	f.subscribe(other.ID, otherWaiter)

	// Lớp nháp (CreateClass luôn tạo nháp): chưa mở nên chưa báo.
	created, err := f.classes.CreateClass(ctx, f.admin.ID, true, dto.CreateClassDTO{Name: "Lớp K1", CourseID: &course.ID, StartDate: strPtr("2026-12-15")})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(f.intakeNotices(a)); got != 0 {
		t.Fatalf("lớp nháp không được báo, đã có %d thông báo", got)
	}

	// Nháp -> active: báo đúng hai người đang chờ, đúng nội dung, đánh dấu notified_at.
	f.update(created.ID, dto.UpdateClassDTO{Status: strPtr("active")})
	for _, u := range []model.User{a, b} {
		ns := f.intakeNotices(u)
		if len(ns) != 1 {
			t.Fatalf("%s nhận %d thông báo, muốn 1", u.UserName, len(ns))
		}
		n := ns[0]
		if n.Title != "Khoá Lập trình Go đã mở lớp" ||
			n.Content != "Lớp Lớp K1 khai giảng 15/12/2026. Vào trang khoá học để chọn lớp và đăng ký." ||
			n.NotificationType != "course_update" || n.ReferenceType == nil || *n.ReferenceType != "course" ||
			n.ReferenceID == nil || *n.ReferenceID != course.ID {
			t.Errorf("thông báo sai: %+v", n)
		}
		var data map[string]string
		if err := json.Unmarshal(n.Data, &data); err != nil || data["course_id"] != course.ID.String() || data["class_id"] != created.ID.String() || len(data) != 2 {
			t.Errorf("data = %s (%v), muốn đúng {course_id, class_id}", n.Data, err)
		}
		if row := f.subscription(course.ID, u.ID); row == nil || row.NotifiedAt == nil {
			t.Errorf("%s: notified_at chưa được đặt", u.UserName)
		}
	}
	if len(f.intakeNotices(bystander)) != 0 || len(f.intakeNotices(otherWaiter)) != 0 {
		t.Error("người không đăng ký / đăng ký khoá khác không được báo")
	}

	// Kích hoạt lần hai (lưu trữ -> active) không báo lại ai đã được báo; người đăng ký MỚI thì được báo.
	f.update(created.ID, dto.UpdateClassDTO{Status: strPtr("archived")})
	late := f.user("late")
	f.subscribe(course.ID, late)
	f.update(created.ID, dto.UpdateClassDTO{Status: strPtr("active")})
	if len(f.intakeNotices(a)) != 1 || len(f.intakeNotices(b)) != 1 {
		t.Error("kích hoạt lần hai báo lại người đã được báo")
	}
	if len(f.intakeNotices(late)) != 1 {
		t.Errorf("người đăng ký sau phải được báo khi lớp mở lại, có %d", len(f.intakeNotices(late)))
	}
	// Sửa lớp đang mở (đổi tên) không phải "vừa mở": không báo thêm.
	f.update(created.ID, dto.UpdateClassDTO{Name: strPtr("Lớp K1 (đổi tên)")})
	if len(f.intakeNotices(late)) != 1 {
		t.Error("sửa lớp đang mở không được báo")
	}
}

func TestIntake_NotifyOnEndDateExtendedAndNoStartDate_Postgres(t *testing.T) {
	f := newCohortFixture(t)
	teacher, waiter := f.user("teacher"), f.user("waiter")
	course := f.cohortCourse(teacher, "Cohort", 499000)
	ended := f.class(course, "Lớp cũ", endsOn(-1), startsOn(-30))
	f.subscribe(course.ID, waiter)

	// Lớp active nhưng đã kết thúc: chưa mở. Gia hạn end_date → mở → báo; start_date rỗng thì bỏ phần khai giảng.
	if err := f.db.Model(&ended).Update("start_date", nil).Error; err != nil {
		t.Fatal(err)
	}
	f.update(ended.ID, dto.UpdateClassDTO{EndDate: strPtr(dayVN(30).Format(dateLayout))})
	ns := f.intakeNotices(waiter)
	if len(ns) != 1 {
		t.Fatalf("gia hạn end_date phải báo 1 lần, có %d", len(ns))
	}
	if want := "Lớp Lớp cũ. Vào trang khoá học để chọn lớp và đăng ký."; ns[0].Content != want {
		t.Errorf("content = %q, muốn %q (bỏ phần ngày khai giảng)", ns[0].Content, want)
	}
}

func TestIntake_ClassOperationNeverFailsOnNotifyError_Postgres(t *testing.T) {
	f := newCohortFixture(t)
	teacher, waiter := f.user("teacher"), f.user("waiter")
	course := f.cohortCourse(teacher, "Cohort", 499000)
	draft := f.class(course, "nháp", withStatus("draft"))
	f.subscribe(course.ID, waiter)
	f.intake.SetNotifier(intakeFailingNotifier{})

	if _, err := f.classes.UpdateClass(context.Background(), draft.ID, f.admin.ID, true, dto.UpdateClassDTO{Status: strPtr("active")}); err != nil {
		t.Fatalf("lỗi thông báo không được làm hỏng việc sửa lớp: %v", err)
	}
	var status string
	f.db.Model(&model.Class{}).Select("status").Where("id = ?", draft.ID).Scan(&status)
	if status != "active" {
		t.Errorf("lớp phải đã active, có %q", status)
	}
	// Gửi lỗi thì trả dòng về trạng thái chờ để lần mở lớp sau còn báo được (không mất người chờ).
	if row := f.subscription(course.ID, waiter.ID); row == nil || row.NotifiedAt != nil {
		t.Errorf("gửi lỗi phải trả notified_at về nil: %+v", row)
	}
}

func TestIntake_PendingCount_Postgres(t *testing.T) {
	f := newCohortFixture(t)
	ctx := context.Background()
	teacher := f.user("teacher")
	course := f.cohortCourse(teacher, "Cohort", 499000)
	a, b, c := f.user("a"), f.user("b"), f.user("c")
	for _, u := range []model.User{a, b, c} {
		f.subscribe(course.ID, u)
	}
	if n, err := f.intake.PendingCount(ctx, course.ID); err != nil || n != 3 {
		t.Fatalf("PendingCount = %d, %v; muốn 3", n, err)
	}
	// Một người đã được báo (notified_at có giá trị), một người huỷ → còn 1.
	now := time.Now()
	f.db.Model(&model.CourseIntakeSubscription{}).Where("course_id = ? AND user_id = ?", course.ID, a.ID).Update("notified_at", now)
	if err := f.intake.Unsubscribe(ctx, course.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := f.intake.PendingCount(ctx, course.ID); n != 1 {
		t.Fatalf("PendingCount = %d, muốn 1", n)
	}
}

func TestIntake_CourseDetailCountOnlyForOwnerOrAdmin_Postgres(t *testing.T) {
	f := newCohortFixture(t)
	ctx := context.Background()
	teacher, stranger, waiter := f.user("teacher"), f.user("stranger"), f.user("waiter")
	course := f.cohortCourse(teacher, "Cohort", 499000)
	f.subscribe(course.ID, waiter)
	svc := NewCourseService(repository.NewCourseRepository(f.db), nil, nil, repository.NewEnrollmentRepository(f.db)).WithIntakeCounter(f.intake)

	owner, err := svc.GetCourseByID(ctx, course.ID, teacher.ID, false)
	if err != nil || owner.IntakeSubscriberCount == nil || *owner.IntakeSubscriberCount != 1 || owner.DeliveryMode != "cohort" {
		t.Fatalf("chủ khoá: %+v, %v; muốn intake_subscriber_count=1 delivery_mode=cohort", owner, err)
	}
	admin, err := svc.GetCourseByID(ctx, course.ID, f.admin.ID, true)
	if err != nil || admin.IntakeSubscriberCount == nil || *admin.IntakeSubscriberCount != 1 {
		t.Fatalf("admin: %+v, %v", admin, err)
	}
	other, err := svc.GetCourseByID(ctx, course.ID, stranger.ID, false)
	if err != nil || other.IntakeSubscriberCount != nil {
		t.Fatalf("người lạ không được thấy số người chờ: %+v, %v", other, err)
	}
	pub, err := svc.GetCourseBySlug(ctx, course.Slug, uuid.Nil, false)
	if err != nil || pub.IntakeSubscriberCount != nil || pub.DeliveryMode != "cohort" {
		t.Fatalf("phản hồi công khai: %+v, %v; muốn có delivery_mode, không có intake_subscriber_count", pub, err)
	}
	list, err := svc.GetAllCourses(ctx, dto.CourseFilterParams{Status: model.CourseStatusPublished, InstructorID: &teacher.ID})
	if err != nil || len(list.Courses) != 1 || list.Courses[0].DeliveryMode != "cohort" {
		t.Fatalf("danh sách khoá phải mang delivery_mode: %+v, %v", list, err)
	}
	raw, _ := json.Marshal(pub)
	if strings.Contains(string(raw), "intake_subscriber_count") {
		t.Errorf("JSON công khai lộ intake_subscriber_count: %s", raw)
	}
}

type intakeFailingNotifier struct{}

func (intakeFailingNotifier) SendNotification(dto.CreateNotificationDTO) error {
	return context.DeadlineExceeded
}
