package service

import (
	"context"
	"strings"
	"sync"
	"testing"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/socket"
)

// Giáo viên/tổ chức thêm tay học viên vào lớp (POST /classes/:id/students) cũng báo học viên, cùng câu với xếp lớp tự động.
func TestManualEnroll_NotifiesStudent_Postgres(t *testing.T) {
	e := newR5ClassEnv(t)
	ctx := context.Background()
	sel := NewClassSelectionService(repository.NewClassSelectionRepository(e.db), repository.NewClassRepository(e.db))
	sel.SetNotifier(NewNotificationService(repository.NewNotificationRepository(e.db), socket.NewNotifier(socket.NewHub())))
	svc := e.buildClassService(e.checker).WithJoinNotifier(sel)

	class := e.classInOrgA(t)
	var course model.Course
	e.db.First(&course, "id = ?", *class.CourseID)
	e.enrollInClassCourse(t, class, e.newStudent)

	notices := func() []model.Notification {
		var out []model.Notification
		e.db.Where("user_id = ? AND notification_type = 'course_update'", e.newStudent.ID).Find(&out)
		return out
	}
	if _, err := svc.EnrollStudentToClass(ctx, class.ID, e.ownerA.ID, false, dto.EnrollStudentDTO{StudentID: e.newStudent.ID}); err != nil {
		t.Fatal(err)
	}
	ns := notices()
	if len(ns) != 1 || ns[0].ReferenceID == nil || *ns[0].ReferenceID != class.ID {
		t.Fatalf("học viên nhận %d thông báo %+v, muốn 1 trỏ tới lớp", len(ns), ns)
	}
	wantContent := "Bạn đã được xếp vào lớp " + class.Name + " của khoá " + course.Title
	if len(ns) == 1 && !strings.Contains(ns[0].Content, wantContent) {
		t.Errorf("nội dung %q thiếu %q", ns[0].Content, wantContent)
	}
	// Thêm lần hai bị từ chối (đã ở trong lớp): không thêm thông báo.
	if _, err := svc.EnrollStudentToClass(ctx, class.ID, e.ownerA.ID, false, dto.EnrollStudentDTO{StudentID: e.newStudent.ID}); err == nil {
		t.Fatal("thêm trùng phải bị từ chối")
	}
	if got := len(notices()); got != 1 {
		t.Errorf("sau lần thêm bị từ chối có %d thông báo, muốn vẫn 1", got)
	}
}

// Đua chỗ cuối: nhiều học viên cùng được xếp vào lớp max=3, đúng 3 người vào (khoá hàng EnrollStudentWithLock). Trước khi thay
// tuỳ chọn gorm v1 "gorm:query_option" bằng clause.Locking, không có khoá hàng nào nên số người vào có thể vượt max.
func TestAssignClass_ConcurrentLastSeats_NeverExceedMax_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher := f.user("teacher")
	course := f.course(teacher, "Khoá đua chỗ", 0)
	const seats, students = 3, 14
	class := f.class(course, "Lớp 3 chỗ", withMax(seats))

	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < students; i++ {
		u := f.user("racer")
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			f.sel.AssignAfterEnroll(context.Background(), u.ID, course.ID, &class.ID)
		}()
	}
	close(start)
	wg.Wait()

	var n int64
	f.db.Model(&model.StudentClass{}).Where("class_id = ?", class.ID).Count(&n)
	if n != seats {
		t.Fatalf("lớp có %d học viên, muốn đúng %d (không vượt max_students)", n, seats)
	}
}
