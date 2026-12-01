package app

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/database"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/service"
	"study.com/v1/internal/socket"
	"study.com/v1/internal/testutil/pgtest"
)

// Chọn lớp khi mua: wireClassSelection PHẢI nối (1) ClassSelectionService với NotificationService và (2) ClassService với bộ báo
// xếp lớp. Quên (1) thì xếp lớp tự động im lặng; quên (2) thì giáo viên thêm tay học viên mà học viên không nhận gì. Cả hai field
// đều private nên kiểm bằng HÀNH VI thật: thêm tay một học viên qua ClassService rồi đọc bảng notifications.
func TestWireClassSelection_ManualEnrollWritesStudentNotification(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	repos := InitRepositories(db)
	classSelection := service.NewClassSelectionService(repos.ClassSelection, repos.Class)
	s := &Services{
		Class:          service.NewClassService(repos.Class, repos.Course, repos.Teacher, repos.Student, repos.ParentStudent),
		ClassSelection: classSelection,
		CourseIntake:   service.NewCourseIntakeService(repos.CourseIntake, classSelection),
		Notification:   service.NewNotificationService(repos.Notification, socket.NewNotifier(socket.NewHub())),
	}
	wireClassSelection(s)

	mk := func(name string) model.User {
		u := model.User{Email: "wire-cs-" + name + "-" + uuid.NewString()[:8] + "@wire.test", UserName: "wire-cs-" + name + "-" + uuid.NewString()[:6], PasswordHash: "x"}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u
	}
	teacher, student := mk("teacher"), mk("student")
	role := model.SystemRole{Name: "STUDENT", Status: "active"}
	for _, v := range []any{&role} {
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&model.UserSystemRole{UserID: student.ID, SystemRoleID: role.ID, Status: model.UserSystemRoleStatusActive}).Error; err != nil {
		t.Fatal(err)
	}
	course := model.Course{InstructorID: teacher.ID, Title: "Khoá wire", Slug: "wire-cs-" + uuid.NewString()[:8], Price: decimal.Zero, Status: model.CourseStatusPublished}
	class := model.Class{Name: "Lớp wire", Status: "active"}
	if err := db.Create(&course).Error; err != nil {
		t.Fatal(err)
	}
	class.CourseID = &course.ID
	for _, v := range []any{&class, &model.Enrollment{UserID: student.ID, CourseID: course.ID}} {
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}

	if _, err := s.Class.EnrollStudentToClass(context.Background(), class.ID, teacher.ID, true, dto.EnrollStudentDTO{StudentID: student.ID}); err != nil {
		t.Fatalf("EnrollStudentToClass: %v", err)
	}
	var n int64
	db.Model(&model.Notification{}).Where("user_id = ? AND notification_type = 'course_update' AND reference_id = ?", student.ID, class.ID).Count(&n)
	if n != 1 {
		t.Fatalf("học viên được thêm tay nhận %d thông báo, muốn 1 (wireClassSelection chưa nối đủ?)", n)
	}
}
