package handler_test

// Khoá học theo lớp chưa có lớp mở còn chỗ, tầng HTTP (Postgres thật, schema tạm): thêm vào giỏ, tạo đơn (buy_now và source=cart)
// và ghi danh miễn phí đều trả CÙNG 409 code COURSE_NO_OPEN_CLASS kèm course_id. Ghi danh miễn phí thành công thì khoá rời giỏ.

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
	"study.com/v1/internal/database"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/testutil/pgtest"
)

func TestCourseNoOpenClass_SameConflictOnEveryPurchasePath_HTTP_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mk := func(name string) model.User {
		s := uuid.NewString()
		u := model.User{Email: "no-open-" + name + "-" + s + "@40study.test", PasswordHash: "x", UserName: "no-open-" + name + "-" + s[:8]}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u
	}
	teacher, student := mk("teacher"), mk("student")
	cohort := func(title string, price int64) model.Course {
		c := model.Course{InstructorID: teacher.ID, Title: title, Slug: "no-open-" + uuid.NewString(), Price: decimal.NewFromInt(price),
			Status: model.CourseStatusPublished, DeliveryMode: model.CourseDeliveryModeCohort}
		if err := db.Create(&c).Error; err != nil {
			t.Fatal(err)
		}
		return c
	}
	paid, free := cohort("Cohort trả phí", 499000), cohort("Cohort miễn phí", 0)
	// source=cart: khoá đã nằm trong giỏ từ trước khi lớp đóng (thêm mới thì giỏ đã chặn).
	if err := db.Create(&model.CartItem{UserID: student.ID, CourseID: paid.ID}).Error; err != nil {
		t.Fatal(err)
	}

	selRepo := repository.NewClassSelectionRepository(db)
	sel := service.NewClassSelectionService(selRepo, repository.NewClassRepository(db))
	cartRepo := repository.NewCartItemRepository(db)
	cartSvc := service.NewCartService(cartRepo, repository.NewCourseRepository(db), repository.NewEnrollmentRepository(db)).
		WithClassSelection(sel, selRepo).WithCohortGate(sel)
	orderSvc := service.NewOrderService(repository.NewOrderRepository(db), repository.NewOrderItemRepository(db),
		repository.NewCourseRepository(db), cartRepo, nil, nil)
	orderSvc.SetClassSelection(sel)
	enrollSvc := service.NewEnrollmentService(repository.NewEnrollmentRepository(db), repository.NewCourseRepository(db), nil, nil)
	enrollSvc.SetCohortGate(sel)
	enrollSvc.SetCartRepo(cartRepo)

	as := func(h fiber.Handler) fiber.Handler {
		return func(c *fiber.Ctx) error { c.Locals("user_id", student.ID); return h(c) }
	}
	app := fiber.New()
	app.Post("/cart", as(handler.NewCartHandler(cartSvc).AddToCart))
	app.Post("/orders", as(handler.NewOrderHandler(orderSvc, nil, nil).CreateOrder))
	app.Post("/courses/:courseId/enroll", as(handler.NewEnrollmentHandler(enrollSvc, nil).WithClassSelection(sel).Enroll))

	call := func(path string, body any) (int, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := io.ReadAll(resp.Body)
		var m map[string]any
		_ = json.Unmarshal(out, &m)
		return resp.StatusCode, m
	}

	cases := []struct {
		name   string
		path   string
		body   any
		course model.Course
	}{
		{"thêm vào giỏ", "/cart", map[string]any{"course_id": paid.ID}, paid},
		{"tạo đơn buy_now", "/orders", map[string]any{"source": "buy_now", "course_ids": []string{paid.ID.String()}}, paid},
		{"tạo đơn từ giỏ", "/orders", map[string]any{"source": "cart", "course_ids": []string{paid.ID.String()}}, paid},
		{"ghi danh miễn phí", "/courses/" + free.ID.String() + "/enroll", map[string]any{}, free},
	}
	for _, tc := range cases {
		status, body := call(tc.path, tc.body)
		if status != http.StatusConflict || body["code"] != service.CourseNoOpenClassCode ||
			body["message"] != "Khoá học chưa mở lớp, hãy đăng ký nhận thông báo khai giảng" || body["course_id"] != tc.course.ID.String() {
			t.Errorf("%s: %d %v, muốn 409 COURSE_NO_OPEN_CLASS kèm course_id", tc.name, status, body)
		}
	}
	var orders int64
	db.Model(&model.Order{}).Where("user_id = ?", student.ID).Count(&orders)
	if orders != 0 {
		t.Errorf("bị chặn thì không được tạo đơn nào, có %d", orders)
	}

	// Mở lớp còn chỗ: khoá miễn phí đang trong giỏ ghi danh được, và khoá rời giỏ của học viên.
	if err := db.Create(&model.Class{Name: "Lớp mở", CourseID: &free.ID, Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.CartItem{UserID: student.ID, CourseID: free.ID}).Error; err != nil {
		t.Fatal(err)
	}
	if status, body := call("/courses/"+free.ID.String()+"/enroll", map[string]any{}); status != http.StatusCreated {
		t.Fatalf("ghi danh khi có lớp mở: %d %v, muốn 201", status, body)
	}
	var inCart int64
	db.Model(&model.CartItem{}).Where("user_id = ? AND course_id = ?", student.ID, free.ID).Count(&inCart)
	if inCart != 0 {
		t.Error("ghi danh miễn phí xong khoá phải rời giỏ")
	}
	db.Model(&model.CartItem{}).Where("user_id = ? AND course_id = ?", student.ID, paid.ID).Count(&inCart)
	if inCart != 1 {
		t.Error("khoá khác trong giỏ phải còn nguyên")
	}
}
