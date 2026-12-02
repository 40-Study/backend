package handler

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/service"
)

// Học sinh không được tạo câu hỏi từ bản chép lời: Generate ghi ngữ cảnh dùng chung của cả lớp.
func TestStudyHandler_GenerateRejectsNonTeacher(t *testing.T) {
	access := func(context.Context, service.StudyScope, uuid.UUID, bool, bool) (bool, error) {
		return false, nil
	}
	// svc rỗng: nếu request lọt tới service thì Generate sẽ được gọi, và test phải thất bại.
	h := NewStudyAssistHandler(&service.StudyAssistService{}, access, nil)
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	app.Post("/generate", h.Generate)
	req := httptest.NewRequest("POST", "/generate", strings.NewReader(`{"lesson_id":"`+uuid.NewString()+`","segments":[{"start":0,"end":5,"text":"abc"}],"count":1}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	if err != nil || res.StatusCode != 403 {
		t.Fatalf("want 403 for non-teacher, got %v %v", res, err)
	}
	var body struct {
		Code string `json:"code"`
	}
	_ = json.NewDecoder(res.Body).Decode(&body)
	if body.Code != "STUDY_TEACHER_ONLY" {
		t.Fatalf("want code STUDY_TEACHER_ONLY, got %q", body.Code)
	}
}

// Giáo viên phụ trách qua được cổng quyền và tới service (rdb rỗng -> ai_unavailable 503, không phải 403).
func TestStudyHandler_GenerateAllowsTeacher(t *testing.T) {
	access := func(context.Context, service.StudyScope, uuid.UUID, bool, bool) (bool, error) {
		return true, nil
	}
	h := NewStudyAssistHandler(&service.StudyAssistService{}, access, nil)
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	app.Post("/generate", h.Generate)
	req := httptest.NewRequest("POST", "/generate", strings.NewReader(`{"lesson_id":"`+uuid.NewString()+`","segments":[{"start":0,"end":5,"text":"abc"}],"count":1}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	if err != nil || res.StatusCode != 503 {
		t.Fatalf("want 503 (reached service) for teacher, got %v %v", res, err)
	}
}
