package handler

// Bài hẹn giờ (đã công bố, start_time ở tương lai), tầng handler: trước giờ bắt đầu học viên chỉ nhận tên bài + mốc giờ.
// GET /assignments/:id không có đề/code mẫu/test, GET /assignments/:id/test-cases rỗng, màn làm bài (sandbox) trả 409
// ASSIGNMENT_NOT_STARTED. Người quản lý bài nhận đủ. Bỏ cổng ở handler thì ĐỎ.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

type scheduledAssignmentSvc struct {
	s3AssignmentSvc
	start time.Time
}

func (s *scheduledAssignmentSvc) GetByID(context.Context, uuid.UUID, bool) (*model.Assignment, error) {
	return &model.Assignment{Title: "Bài hẹn giờ", Description: "ĐỀ BÍ MẬT", StarterCode: "print(1)", StartTime: &s.start,
		IsPublished: true, TestCases: []model.TestCase{{Input: "1", ExpectedOutput: "1"}}}, nil
}

func (s *scheduledAssignmentSvc) GetTestCases(context.Context, uuid.UUID, bool) ([]model.TestCase, error) {
	return []model.TestCase{{Input: "1", ExpectedOutput: "1"}}, nil
}

func (s *scheduledAssignmentSvc) GetSandbox(context.Context, uuid.UUID, uuid.UUID) (*dto.SandboxResponseDTO, error) {
	start := s.start.UTC().Format(time.RFC3339)
	return &dto.SandboxResponseDTO{Assignment: dto.AssignmentResponseDTO{Description: "ĐỀ BÍ MẬT", StartTime: &start}}, nil
}

func scheduledAssignmentApp(svc *scheduledAssignmentSvc) *fiber.App {
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	h := NewAssignmentHandler(svc, nil, nil)
	app.Get("/assignments/:id", h.GetByID)
	app.Get("/assignments/:id/test-cases", h.GetTestCases)
	app.Get("/assignments/:id/sandbox", h.GetSandbox)
	return app
}

func TestAssignmentScheduled_HocVienChuaThayDeTruocGioBatDau(t *testing.T) {
	id := uuid.NewString()
	future, past := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)
	cases := []struct {
		name        string
		svc         *scheduledAssignmentSvc
		wantHidden  bool
		wantSandbox int
	}{
		{"học viên, chưa tới giờ", &scheduledAssignmentSvc{s3AssignmentSvc{canView: true}, future}, true, fiber.StatusConflict},
		{"học viên, đã tới giờ", &scheduledAssignmentSvc{s3AssignmentSvc{canView: true}, past}, false, fiber.StatusOK},
		{"chủ bài, chưa tới giờ", &scheduledAssignmentSvc{s3AssignmentSvc{canManage: true}, future}, false, fiber.StatusOK},
		{"chủ tổ chức của lớp, chưa tới giờ", &scheduledAssignmentSvc{s3AssignmentSvc{canView: true, orgManage: true}, future}, false, fiber.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := scheduledAssignmentApp(tc.svc)

			status, body := s3Do(t, app, "GET", "/assignments/"+id)
			if status != fiber.StatusOK {
				t.Fatalf("GET bài: status=%d, muốn 200", status)
			}
			var detail struct {
				Data struct {
					Title       string           `json:"title"`
					Description string           `json:"description"`
					StarterCode string           `json:"starter_code"`
					TestCases   []model.TestCase `json:"test_cases"`
				} `json:"data"`
			}
			_ = json.Unmarshal([]byte(body), &detail)
			hidden := detail.Data.Description == "" && detail.Data.StarterCode == "" && len(detail.Data.TestCases) == 0
			if hidden != tc.wantHidden || detail.Data.Title == "" {
				t.Fatalf("GET bài: ẩn đề=%v (muốn %v), tiêu đề=%q: %s", hidden, tc.wantHidden, detail.Data.Title, body)
			}

			status, body = s3Do(t, app, "GET", "/assignments/"+id+"/test-cases")
			var tests struct {
				Data []model.TestCase `json:"data"`
			}
			_ = json.Unmarshal([]byte(body), &tests)
			if status != fiber.StatusOK || (len(tests.Data) == 0) != tc.wantHidden {
				t.Fatalf("GET test: status=%d, %d test, muốn ẩn=%v", status, len(tests.Data), tc.wantHidden)
			}

			status, body = s3Do(t, app, "GET", "/assignments/"+id+"/sandbox")
			if status != tc.wantSandbox {
				t.Fatalf("sandbox: status=%d, muốn %d: %s", status, tc.wantSandbox, body)
			}
			if tc.wantSandbox == fiber.StatusConflict && (!strings.Contains(body, "ASSIGNMENT_NOT_STARTED") || strings.Contains(body, "ĐỀ BÍ MẬT")) {
				t.Fatalf("sandbox phải trả mã ASSIGNMENT_NOT_STARTED và không lộ đề: %s", body)
			}
		})
	}
}
