package handler_test

// Chọn lớp khi mua khoá, tầng HTTP: GET /courses/:course_id/open-classes công khai (khách gọi được, mount bằng router thật)
// và POST /courses/:courseId/enroll nhận body {class_id} tuỳ chọn cho khoá miễn phí. Postgres thật trên schema tạm.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/config"
	"study.com/v1/internal/database"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
	"study.com/v1/internal/socket"
	"study.com/v1/internal/testutil/pgtest"
)

func TestClassSelection_HTTP_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mk := func(name string) model.User {
		s := uuid.NewString()
		u := model.User{Email: "cs-http-" + name + "-" + s + "@40study.test", PasswordHash: "x", UserName: "cs-http-" + name + "-" + s[:8]}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u
	}
	teacher, student := mk("teacher"), mk("student")
	course := model.Course{InstructorID: teacher.ID, Title: "Khoá HTTP", Slug: "cs-http-" + uuid.NewString(), Price: decimal.Zero, Status: model.CourseStatusPublished,
		DeliveryMode: model.CourseDeliveryModeCohort}
	if err := db.Create(&course).Error; err != nil {
		t.Fatal(err)
	}
	open := model.Class{Name: "Lớp mở", CourseID: &course.ID, Status: "active"}
	one := 1
	tiny := model.Class{Name: "Lớp 1 chỗ", CourseID: &course.ID, Status: "active", MaxStudents: &one}
	for _, c := range []*model.Class{&open, &tiny} {
		if err := db.Create(c).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&model.StudentClass{StudentID: mk("seat").ID, ClassID: tiny.ID, Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}

	sel := service.NewClassSelectionService(repository.NewClassSelectionRepository(db), repository.NewClassRepository(db))
	sel.SetNotifier(service.NewNotificationService(repository.NewNotificationRepository(db), socket.NewNotifier(socket.NewHub())))
	enrollSvc := service.NewEnrollmentService(repository.NewEnrollmentRepository(db), repository.NewCourseRepository(db), nil, nil)
	enrollH := handler.NewEnrollmentHandler(enrollSvc, nil).WithClassSelection(sel)

	app := fiber.New()
	openH := handler.NewOpenClassesHandler(sel)
	router.SetupOpenClassesRoutes(app.Group("/api"), &config.Config{}, openH, nil) // khách: không chạm redis
	// my-class thật nằm sau AuthMiddleware (khách bị 401, kiểm ở dưới); route test bỏ qua token để kiểm handler.
	app.Get("/test/courses/:course_id/my-class", func(c *fiber.Ctx) error {
		c.Locals("user_id", student.ID)
		return openH.GetMyClass(c)
	})
	app.Post("/api/courses/:courseId/enroll", func(c *fiber.Ctx) error {
		c.Locals("user_id", student.ID)
		return enrollH.Enroll(c)
	})
	call := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}
	enrollPath := "/api/courses/" + course.ID.String() + "/enroll"
	classOf := func(c model.Class) int64 {
		var n int64
		db.Model(&model.StudentClass{}).Where("class_id = ? AND student_id = ?", c.ID, student.ID).Count(&n)
		return n
	}
	enrolled := func() int64 {
		var n int64
		db.Model(&model.Enrollment{}).Where("course_id = ? AND user_id = ?", course.ID, student.ID).Count(&n)
		return n
	}

	// Khách (không token) xem được danh sách lớp mở.
	status, body := call(http.MethodGet, "/api/courses/"+course.ID.String()+"/open-classes", "")
	data, _ := body["data"].([]any)
	if status != http.StatusOK || len(data) != 2 {
		t.Fatalf("open-classes cho khách: %d %v, muốn 200 với 2 lớp", status, body)
	}
	if status, _ = call(http.MethodGet, "/api/courses/"+uuid.NewString()+"/open-classes", ""); status != http.StatusNotFound {
		t.Errorf("khoá không tồn tại: %d, muốn 404", status)
	}
	if status, _ = call(http.MethodGet, "/api/courses/not-a-uuid/open-classes", ""); status != http.StatusBadRequest {
		t.Errorf("course_id sai định dạng: %d, muốn 400", status)
	}

	// Body hỏng: 400, chưa ghi danh.
	if status, _ = call(http.MethodPost, enrollPath, "{oops"); status != http.StatusBadRequest || enrolled() != 0 {
		t.Fatalf("body hỏng: %d enrolled=%d, muốn 400 và chưa ghi danh", status, enrolled())
	}
	// Lớp đầy: 409 CLASS_FULL kèm class_id, KHÔNG ghi danh.
	status, body = call(http.MethodPost, enrollPath, `{"class_id":"`+tiny.ID.String()+`"}`)
	if status != http.StatusConflict || body["code"] != "CLASS_FULL" || body["class_id"] != tiny.ID.String() || enrolled() != 0 {
		t.Fatalf("lớp đầy: %d %v enrolled=%d, muốn 409 CLASS_FULL và chưa ghi danh", status, body, enrolled())
	}
	// Lớp hợp lệ: ghi danh khoá + vào lớp.
	if status, body = call(http.MethodPost, enrollPath, `{"class_id":"`+open.ID.String()+`"}`); status != http.StatusCreated || enrolled() != 1 || classOf(open) != 1 {
		t.Fatalf("ghi danh kèm lớp: %d %v enrolled=%d inClass=%d", status, body, enrolled(), classOf(open))
	}
	// Khách đã đăng nhập thấy is_member (không qua token ở bài test này nên kiểm bằng service).
	classes, err := sel.OpenClasses(t.Context(), course.ID, student.ID)
	if err != nil || len(classes) != 2 || !(classes[0].IsMember != classes[1].IsMember) {
		t.Errorf("is_member sau khi vào lớp: %+v, %v", classes, err)
	}

	// my-class: chưa có lớp -> {"data": null}; sau khi vào lớp -> {class_id, class_name, status, is_ended}.
	myClass := func(courseID uuid.UUID) (int, map[string]any) {
		return call(http.MethodGet, "/test/courses/"+courseID.String()+"/my-class", "")
	}
	if status, body = myClass(uuid.New()); status != http.StatusOK || body["data"] != nil {
		t.Errorf("my-class khoá không có lớp: %d %v, muốn 200 data=null", status, body)
	}
	status, body = myClass(course.ID)
	mine, _ := body["data"].(map[string]any)
	if status != http.StatusOK || mine["class_id"] != open.ID.String() || mine["class_name"] != "Lớp mở" || mine["status"] != "active" || mine["is_ended"] != false {
		t.Errorf("my-class sau khi vào lớp: %d %v", status, body)
	}
	if status, _ = call(http.MethodGet, "/api/courses/"+course.ID.String()+"/my-class", ""); status != http.StatusUnauthorized {
		t.Errorf("my-class không đăng nhập: %d, muốn 401", status)
	}

	// L3: khoá chưa xuất bản không lộ lớp/chỗ qua enroll kèm class_id: trả 404 của khoá, không phải CLASS_FULL/CLASS_NOT_OPEN.
	draft := model.Course{InstructorID: teacher.ID, Title: "Khoá nháp", Slug: "cs-http-" + uuid.NewString(), Price: decimal.Zero, Status: model.CourseStatusDraft}
	if err := db.Create(&draft).Error; err != nil {
		t.Fatal(err)
	}
	hidden := model.Class{Name: "Lớp khoá nháp", CourseID: &draft.ID, Status: "active", MaxStudents: &one}
	if err := db.Create(&hidden).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.StudentClass{StudentID: mk("seat2").ID, ClassID: hidden.ID, Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	status, body = call(http.MethodPost, "/api/courses/"+draft.ID.String()+"/enroll", `{"class_id":"`+hidden.ID.String()+`"}`)
	if status != http.StatusNotFound || body["code"] != nil || body["class_id"] != nil {
		t.Errorf("enroll khoá nháp kèm class_id: %d %v, muốn 404 không lộ lớp", status, body)
	}
}
