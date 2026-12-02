package handler_test

// Ghi danh miễn phí khoá tự học kèm class_id còn sót (lớp đã lưu trữ): bỏ qua lựa chọn lớp, ghi danh thành công, không vào lớp nào.

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/database"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/socket"
	"study.com/v1/internal/testutil/pgtest"
)

func TestFreeEnroll_SelfPacedCourse_IgnoresStaleClassID_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mk := func(name string) model.User {
		s := uuid.NewString()
		u := model.User{Email: "sp-" + name + "-" + s + "@40study.test", PasswordHash: "x", UserName: "sp-" + name + "-" + s[:8]}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u
	}
	teacher, student := mk("teacher"), mk("student")
	course := model.Course{InstructorID: teacher.ID, Title: "Khoá tự học miễn phí", Slug: "sp-" + uuid.NewString(), Price: decimal.Zero, Status: model.CourseStatusPublished}
	if err := db.Create(&course).Error; err != nil {
		t.Fatal(err)
	}
	stale := model.Class{Name: "Lớp cũ", CourseID: &course.ID, Status: "archived"}
	if err := db.Create(&stale).Error; err != nil {
		t.Fatal(err)
	}

	sel := service.NewClassSelectionService(repository.NewClassSelectionRepository(db), repository.NewClassRepository(db))
	sel.SetNotifier(service.NewNotificationService(repository.NewNotificationRepository(db), socket.NewNotifier(socket.NewHub())))
	enrollSvc := service.NewEnrollmentService(repository.NewEnrollmentRepository(db), repository.NewCourseRepository(db), nil, nil)
	enrollH := handler.NewEnrollmentHandler(enrollSvc, nil).WithClassSelection(sel)
	app := fiber.New()
	app.Post("/api/courses/:courseId/enroll", func(c *fiber.Ctx) error {
		c.Locals("user_id", student.ID)
		return enrollH.Enroll(c)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/courses/"+course.ID.String()+"/enroll", bytes.NewBufferString(`{"class_id":"`+stale.ID.String()+`"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("ghi danh khoá tự học kèm lớp cũ: %d, muốn 201", resp.StatusCode)
	}
	var enrolled, members int64
	db.Model(&model.Enrollment{}).Where("course_id = ? AND user_id = ?", course.ID, student.ID).Count(&enrolled)
	db.Model(&model.StudentClass{}).Where("student_id = ?", student.ID).Count(&members)
	if enrolled != 1 || members != 0 {
		t.Errorf("enrolled=%d memberships=%d, muốn 1 và 0", enrolled, members)
	}
}
