package handler

import (
	"context"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

// Discord #2: handler phải giữ status/code của lỗi nghiệp vụ (409 ALREADY_ENROLLED) thay vì rơi vào nhánh 400
// mặc định. Bỏ respondIfKnownError khỏi EnrollmentHandler.Enroll -> test ĐỎ (nhận 400).
type enrollAlreadyStub struct {
	service.EnrollmentServiceInterface
}

func (enrollAlreadyStub) Enroll(context.Context, uuid.UUID, uuid.UUID) (*dto.EnrollmentResponseDTO, error) {
	return nil, service.ErrEnrollmentAlreadyExists
}

func TestEnroll_DaGhiDanh_409CoCode(t *testing.T) {
	user := uuid.New()
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", user); return c.Next() })
	app.Post("/courses/:courseId/enroll", NewEnrollmentHandler(enrollAlreadyStub{}, nil).Enroll)

	code, out := doWishlist(t, app, "POST", "/courses/"+uuid.NewString()+"/enroll", "")
	if code != fiber.StatusConflict || out["code"] != "ALREADY_ENROLLED" {
		t.Fatalf("got %d %v, muon 409 ALREADY_ENROLLED", code, out)
	}
}
