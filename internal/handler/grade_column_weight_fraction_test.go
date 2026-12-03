package handler

// Trọng số cột là phân số trong (0, 1]. Gửi 30 (ý là 30%) trước đây qua validate, tràn cột decimal(5,4) và thành 500;
// giờ là 400 với câu tiếng Việt và mã GRADE_COLUMN_WEIGHT_INVALID, cả khi tạo lẫn khi sửa cột.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

type weightStubGradeService struct {
	service.GradeServiceInterface
	called bool
}

func (s *weightStubGradeService) CreateGradeColumn(_ context.Context, _, _ uuid.UUID, _ dto.CreateGradeColumnDTO) (*dto.GradeColumnResponseDTO, error) {
	s.called = true
	return &dto.GradeColumnResponseDTO{}, nil
}

func (s *weightStubGradeService) UpdateGradeColumn(_ context.Context, _, _, _ uuid.UUID, _ dto.UpdateGradeColumnDTO) (*dto.GradeColumnResponseDTO, error) {
	s.called = true
	return &dto.GradeColumnResponseDTO{}, nil
}

func TestGradeColumnWeight_PercentInsteadOfFractionIs400Vietnamese(t *testing.T) {
	cases := []struct {
		name, method, body string
		wantStatus         int
	}{
		{"tạo cột weight 30", "POST", `{"name":"Giữa kỳ","grade_type":"midterm","weight":30}`, fiber.StatusBadRequest},
		{"tạo cột weight 0", "POST", `{"name":"Giữa kỳ","grade_type":"midterm","weight":0}`, fiber.StatusBadRequest},
		{"sửa cột weight 70", "PUT", `{"weight":70}`, fiber.StatusBadRequest},
		{"sửa cột weight 1.5", "PUT", `{"weight":1.5}`, fiber.StatusBadRequest},
		{"tạo cột weight 0.3", "POST", `{"name":"Giữa kỳ","grade_type":"midterm","weight":0.3}`, fiber.StatusCreated},
		{"sửa cột weight 1", "PUT", `{"weight":1}`, fiber.StatusOK},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stub := &weightStubGradeService{}
			h := NewGradeHandler(stub)
			app := fiber.New()
			withUser := func(next fiber.Handler) fiber.Handler {
				return func(ctx *fiber.Ctx) error { ctx.Locals("user_id", uuid.New()); return next(ctx) }
			}
			app.Post("/classes/:classId/grade-columns", withUser(h.CreateGradeColumn))
			app.Put("/classes/:classId/grade-columns/:id", withUser(h.UpdateGradeColumn))
			path := "/classes/" + uuid.NewString() + "/grade-columns"
			if c.method == "PUT" {
				path += "/" + uuid.NewString()
			}
			req := httptest.NewRequest(c.method, path, bytes.NewBufferString(c.body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			_ = json.NewDecoder(resp.Body).Decode(&got)
			if resp.StatusCode != c.wantStatus {
				t.Fatalf("HTTP %d (%v), muốn %d", resp.StatusCode, got, c.wantStatus)
			}
			if c.wantStatus == fiber.StatusBadRequest {
				msg, _ := got["message"].(string)
				if got["code"] != service.GradeColumnWeightInvalidCode || !strings.Contains(msg, "Trọng số") || stub.called {
					t.Fatalf("body %v (service gọi=%v), muốn code %s + câu tiếng Việt, không gọi service", got, stub.called, service.GradeColumnWeightInvalidCode)
				}
			}
		})
	}
}
