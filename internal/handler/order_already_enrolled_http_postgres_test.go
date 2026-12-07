package handler_test

// Bug 04/12/2026, tầng HTTP (Postgres thật, schema tạm): học viên tạo đơn cho khoá đã học (buy_now và source=cart) phải
// nhận 409 ERR_ALREADY_ENROLLED kèm course_id, cùng mã với giỏ hàng và nhánh phụ huynh mua cho con. Trước đây POST
// /orders tạo đơn bình thường, trả tiền xong không ghi danh thêm gì.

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

func TestCreateOrder_DaHocKhoaTra409ErrAlreadyEnrolled_HTTP_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mk := func(name string) model.User {
		s := uuid.NewString()
		u := model.User{Email: "enrolled-" + name + "-" + s + "@40study.test", PasswordHash: "x", UserName: "enrolled-" + name + "-" + s[:8]}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u
	}
	teacher, student := mk("teacher"), mk("student")
	course := model.Course{InstructorID: teacher.ID, Title: "Khoá đã học", Slug: "enrolled-" + uuid.NewString(),
		Price: decimal.NewFromInt(499000), Status: model.CourseStatusPublished}
	if err := db.Create(&course).Error; err != nil {
		t.Fatal(err)
	}
	// Khoá vào giỏ trước khi ghi danh (thêm mới thì giỏ đã chặn), rồi học viên được ghi danh.
	if err := db.Create(&model.CartItem{UserID: student.ID, CourseID: course.ID}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Enrollment{UserID: student.ID, CourseID: course.ID}).Error; err != nil {
		t.Fatal(err)
	}

	orderSvc := service.NewOrderService(repository.NewOrderRepository(db), repository.NewOrderItemRepository(db),
		repository.NewCourseRepository(db), repository.NewCartItemRepository(db), nil, nil)
	app := fiber.New()
	app.Post("/orders", func(c *fiber.Ctx) error {
		c.Locals("user_id", student.ID)
		return handler.NewOrderHandler(orderSvc, nil, nil).CreateOrder(c)
	})
	call := func(body any) (int, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/orders", bytes.NewReader(raw))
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

	for _, body := range []map[string]any{
		{"source": "buy_now", "course_ids": []string{course.ID.String()}},
		{"source": "cart"},
	} {
		status, out := call(body)
		if status != http.StatusConflict || out["code"] != "ERR_ALREADY_ENROLLED" || out["course_id"] != course.ID.String() ||
			out["course_title"] != "Khoá đã học" || out["message"] != "Bạn đã học khoá học \"Khoá đã học\" rồi." {
			t.Errorf("%v: %d %v, muốn 409 ERR_ALREADY_ENROLLED kèm course_id và tên khoá", body["source"], status, out)
		}
	}
	var orders int64
	db.Model(&model.Order{}).Where("user_id = ?", student.ID).Count(&orders)
	if orders != 0 {
		t.Errorf("bị chặn thì không được tạo đơn nào, có %d", orders)
	}
}
