package handler_test

// Hình thức học + đăng ký báo khai giảng, tầng HTTP (Postgres thật, schema tạm): GET/POST/DELETE
// /courses/:course_id/intake-subscription (kể cả 401 khi không đăng nhập qua router thật), và ghi danh miễn phí khoá cohort chưa có
// lớp mở trả 409 COURSE_NO_OPEN_CLASS.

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

func TestCourseIntake_HTTP_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mk := func(name string) model.User {
		s := uuid.NewString()
		u := model.User{Email: "intake-http-" + name + "-" + s + "@40study.test", PasswordHash: "x", UserName: "intake-http-" + name + "-" + s[:8]}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u
	}
	teacher, student, enrolledUser := mk("teacher"), mk("student"), mk("enrolled")
	course := func(title string, mode string, status string) model.Course {
		c := model.Course{InstructorID: teacher.ID, Title: title, Slug: "intake-http-" + uuid.NewString(), Price: decimal.Zero, Status: status, DeliveryMode: mode}
		if err := db.Create(&c).Error; err != nil {
			t.Fatal(err)
		}
		return c
	}
	cohort := course("Cohort", model.CourseDeliveryModeCohort, model.CourseStatusPublished)
	selfPaced := course("Tự học", model.CourseDeliveryModeSelfPaced, model.CourseStatusPublished)
	draft := course("Nháp", model.CourseDeliveryModeCohort, model.CourseStatusDraft)
	if err := db.Create(&model.Enrollment{UserID: enrolledUser.ID, CourseID: cohort.ID}).Error; err != nil {
		t.Fatal(err)
	}

	sel := service.NewClassSelectionService(repository.NewClassSelectionRepository(db), repository.NewClassRepository(db))
	sel.SetNotifier(service.NewNotificationService(repository.NewNotificationRepository(db), socket.NewNotifier(socket.NewHub())))
	intake := service.NewCourseIntakeService(repository.NewCourseIntakeRepository(db), sel)
	intakeH := handler.NewCourseIntakeHandler(intake)
	enrollSvc := service.NewEnrollmentService(repository.NewEnrollmentRepository(db), repository.NewCourseRepository(db), nil, nil)
	enrollSvc.SetCohortGate(sel)
	enrollH := handler.NewEnrollmentHandler(enrollSvc, nil).WithClassSelection(sel)

	app := fiber.New()
	router.SetupCourseIntakeRoutes(app.Group("/api"), &config.Config{}, intakeH, nil) // route thật: kiểm 401 không token
	as := func(u model.User, h fiber.Handler) fiber.Handler {
		return func(c *fiber.Ctx) error { c.Locals("user_id", u.ID); return h(c) }
	}
	for _, u := range []struct {
		name string
		user model.User
	}{{"student", student}, {"enrolled", enrolledUser}} {
		p := "/as-" + u.name + "/courses/:course_id/intake-subscription"
		app.Get(p, as(u.user, intakeH.GetStatus))
		app.Post(p, as(u.user, intakeH.Subscribe))
		app.Delete(p, as(u.user, intakeH.Unsubscribe))
	}
	app.Post("/as-student/courses/:courseId/enroll", as(student, enrollH.Enroll))

	call := func(method, path string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(""))
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}
	subscribed := func(body map[string]any) any {
		data, _ := body["data"].(map[string]any)
		return data["subscribed"]
	}
	path := func(who string, id uuid.UUID) string {
		return "/as-" + who + "/courses/" + id.String() + "/intake-subscription"
	}

	// Không đăng nhập: 401 cả ba method (router thật có AuthMiddleware).
	for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		if status, _ := call(m, "/api/courses/"+cohort.ID.String()+"/intake-subscription"); status != http.StatusUnauthorized {
			t.Errorf("%s không đăng nhập: %d, muốn 401", m, status)
		}
	}
	if status, _ := call(http.MethodGet, "/as-student/courses/not-a-uuid/intake-subscription"); status != http.StatusBadRequest {
		t.Errorf("course_id sai định dạng: %d, muốn 400", status)
	}

	// Chưa đăng ký -> false; POST -> 200 true (hai lần, idempotent); GET -> true; DELETE -> 200 false.
	if status, body := call(http.MethodGet, path("student", cohort.ID)); status != http.StatusOK || subscribed(body) != false {
		t.Fatalf("GET ban đầu: %d %v, muốn 200 subscribed=false", status, body)
	}
	for i := 0; i < 2; i++ {
		if status, body := call(http.MethodPost, path("student", cohort.ID)); status != http.StatusOK || subscribed(body) != true {
			t.Fatalf("POST lần %d: %d %v, muốn 200 subscribed=true", i+1, status, body)
		}
	}
	if status, body := call(http.MethodGet, path("student", cohort.ID)); status != http.StatusOK || subscribed(body) != true {
		t.Fatalf("GET sau POST: %d %v", status, body)
	}
	if status, body := call(http.MethodDelete, path("student", cohort.ID)); status != http.StatusOK || subscribed(body) != false {
		t.Fatalf("DELETE: %d %v, muốn 200 subscribed=false", status, body)
	}

	// Lỗi: 404 khoá nháp/không tồn tại, 400 COURSE_NOT_COHORT, 409 ALREADY_ENROLLED, 409 COURSE_HAS_OPEN_CLASS.
	for name, id := range map[string]uuid.UUID{"khoá nháp": draft.ID, "khoá không tồn tại": uuid.New()} {
		if status, _ := call(http.MethodPost, path("student", id)); status != http.StatusNotFound {
			t.Errorf("%s: %d, muốn 404", name, status)
		}
	}
	if status, body := call(http.MethodPost, path("student", selfPaced.ID)); status != http.StatusBadRequest || body["code"] != "COURSE_NOT_COHORT" {
		t.Errorf("self_paced: %d %v, muốn 400 COURSE_NOT_COHORT", status, body)
	}
	if status, body := call(http.MethodPost, path("enrolled", cohort.ID)); status != http.StatusConflict || body["code"] != "ALREADY_ENROLLED" {
		t.Errorf("đã ghi danh: %d %v, muốn 409 ALREADY_ENROLLED", status, body)
	}

	// Ghi danh miễn phí khoá cohort chưa có lớp mở: 409 COURSE_NO_OPEN_CLASS; self_paced vẫn ghi danh được.
	enrollPath := func(id uuid.UUID) string { return "/as-student/courses/" + id.String() + "/enroll" }
	status, body := call(http.MethodPost, enrollPath(cohort.ID))
	if status != http.StatusConflict || body["code"] != "COURSE_NO_OPEN_CLASS" || body["course_id"] != cohort.ID.String() {
		t.Errorf("enroll cohort chưa mở lớp: %d %v, muốn 409 COURSE_NO_OPEN_CLASS", status, body)
	}
	if status, body = call(http.MethodPost, enrollPath(selfPaced.ID)); status != http.StatusCreated {
		t.Errorf("enroll self_paced: %d %v, muốn 201", status, body)
	}

	// Có lớp mở còn chỗ: POST đăng ký -> 409 COURSE_HAS_OPEN_CLASS, còn enroll thì được.
	if err := db.Create(&model.Class{Name: "Lớp mở", CourseID: &cohort.ID, Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	if status, body = call(http.MethodPost, path("student", cohort.ID)); status != http.StatusConflict || body["code"] != "COURSE_HAS_OPEN_CLASS" {
		t.Errorf("đã có lớp mở: %d %v, muốn 409 COURSE_HAS_OPEN_CLASS", status, body)
	}
	if status, body = call(http.MethodPost, enrollPath(cohort.ID)); status != http.StatusCreated {
		t.Errorf("enroll cohort có lớp mở: %d %v, muốn 201", status, body)
	}
}
