package handler

// GET /assignments/:id trả hạn nộp của NGƯỜI GỌI: học viên được duyệt gia hạn riêng muộn hơn end_time thì
// effective_end_time = extension_until và has_extension = true; còn lại effective_end_time = end_time.

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/service"
)

type personalDeadlineSvc struct {
	service.AssignmentServiceInterface
	end *time.Time
}

func (s *personalDeadlineSvc) CanManage(context.Context, uuid.UUID, uuid.UUID, bool) (bool, error) {
	return false, nil
}
func (s *personalDeadlineSvc) CanView(context.Context, uuid.UUID, uuid.UUID, bool) (bool, error) {
	return true, nil
}
func (s *personalDeadlineSvc) CanSeeAnswerKey(context.Context, uuid.UUID, uuid.UUID, bool) (bool, error) {
	return false, nil
}
func (s *personalDeadlineSvc) GetByID(context.Context, uuid.UUID, bool) (*model.Assignment, error) {
	return &model.Assignment{EndTime: s.end}, nil
}

type fixedExtension struct{ until *time.Time }

func (f fixedExtension) ApprovedExtensionUntil(context.Context, uuid.UUID, uuid.UUID) (*time.Time, error) {
	return f.until, nil
}

func getAssignmentDetail(t *testing.T, end *time.Time, ext assignmentExtensionReader) map[string]any {
	t.Helper()
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	h := NewAssignmentHandler(&personalDeadlineSvc{end: end}, nil, nil)
	if ext != nil {
		h.SetExtensionReader(ext)
	}
	app.Get("/assignments/:id", h.GetByID)
	resp, err := app.Test(httptest.NewRequest("GET", "/assignments/"+uuid.NewString(), nil))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var out struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out.Data
}

func TestAssignmentDetail_PersonalDeadline(t *testing.T) {
	end := time.Date(2026, 12, 6, 0, 34, 0, 0, time.UTC)
	later := time.Date(2026, 12, 8, 0, 34, 0, 0, time.UTC)
	earlier := end.Add(-time.Hour)

	t.Run("gia hạn riêng muộn hơn hạn chung", func(t *testing.T) {
		d := getAssignmentDetail(t, &end, fixedExtension{until: &later})
		if d["has_extension"] != true || d["effective_end_time"] != later.Format(time.RFC3339) || d["extension_until"] != later.Format(time.RFC3339) {
			t.Fatalf("hạn riêng sai: %v", d)
		}
		if d["end_time"] != end.Format(time.RFC3339) {
			t.Fatalf("end_time chung phải giữ nguyên: %v", d["end_time"])
		}
	})
	t.Run("không có gia hạn", func(t *testing.T) {
		d := getAssignmentDetail(t, &end, fixedExtension{})
		if d["has_extension"] != false || d["effective_end_time"] != end.Format(time.RFC3339) || d["extension_until"] != nil {
			t.Fatalf("không gia hạn mà có hạn riêng: %v", d)
		}
	})
	t.Run("gia hạn sớm hơn hạn chung không có hiệu lực", func(t *testing.T) {
		d := getAssignmentDetail(t, &end, fixedExtension{until: &earlier})
		if d["has_extension"] != false || d["effective_end_time"] != end.Format(time.RFC3339) {
			t.Fatalf("gia hạn sớm hơn hạn chung phải bị bỏ qua: %v", d)
		}
	})
	t.Run("bài không có hạn", func(t *testing.T) {
		d := getAssignmentDetail(t, nil, fixedExtension{until: &later})
		if d["has_extension"] != false || d["effective_end_time"] != nil {
			t.Fatalf("bài không hạn: %v", d)
		}
	})
}
