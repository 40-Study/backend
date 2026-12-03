package handler

// Lỗi lộ đáp án trắc nghiệm, tầng handler: GET /assignments/:id và GET /assignments/:id/sandbox trả starter_code đã gỡ
// correctIndex cho người xem không phải chủ bài/admin; chủ bài vẫn nhận bản đầy đủ. Bỏ RedactAnswerKey ở GetByID/
// GetSandbox thì ĐỎ.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

const mcStarterHandler = `{"type":"multiple_choice","questions":[{"question":"1+1","answers":["1","2"],"correctIndex":1}]}`

type mcAssignmentSvc struct{ s3AssignmentSvc }

func (s *mcAssignmentSvc) GetByID(context.Context, uuid.UUID, bool) (*model.Assignment, error) {
	return &model.Assignment{StarterCode: mcStarterHandler}, nil
}

func (s *mcAssignmentSvc) GetSandbox(context.Context, uuid.UUID, uuid.UUID) (*dto.SandboxResponseDTO, error) {
	return &dto.SandboxResponseDTO{Assignment: dto.AssignmentResponseDTO{StarterCode: mcStarterHandler}}, nil
}

func mcAssignmentApp(svc *mcAssignmentSvc) *fiber.App {
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	h := NewAssignmentHandler(svc, nil, nil)
	app.Get("/assignments/:id", h.GetByID)
	app.Get("/assignments/:id/sandbox", h.GetSandbox)
	return app
}

func TestAssignmentAnswerKey_GetByIDAndSandbox(t *testing.T) {
	id := uuid.NewString()
	paths := map[string]func(body []byte) string{
		"/assignments/" + id: func(body []byte) string {
			var out struct {
				Data struct {
					StarterCode string `json:"starter_code"`
				} `json:"data"`
			}
			_ = json.Unmarshal(body, &out)
			return out.Data.StarterCode
		},
		"/assignments/" + id + "/sandbox": func(body []byte) string {
			var out struct {
				Assignment struct {
					StarterCode string `json:"starter_code"`
				} `json:"assignment"`
			}
			_ = json.Unmarshal(body, &out)
			return out.Assignment.StarterCode
		},
	}
	for path, starter := range paths {
		t.Run(path[len("/assignments/"+id):]+"/học viên", func(t *testing.T) {
			svc := &mcAssignmentSvc{s3AssignmentSvc{canView: true}}
			status, body := s3Do(t, mcAssignmentApp(svc), "GET", path)
			if status != fiber.StatusOK {
				t.Fatalf("status=%d, muốn 200", status)
			}
			got := starter([]byte(body))
			if strings.Contains(got, "correctIndex") || !strings.Contains(got, "1+1") {
				t.Fatalf("học viên nhận starter_code %q, muốn có đề nhưng không có correctIndex", got)
			}
		})
		t.Run(path[len("/assignments/"+id):]+"/chủ tổ chức của lớp", func(t *testing.T) {
			svc := &mcAssignmentSvc{s3AssignmentSvc{canView: true, orgManage: true}}
			status, body := s3Do(t, mcAssignmentApp(svc), "GET", path)
			if status != fiber.StatusOK {
				t.Fatalf("status=%d, muốn 200", status)
			}
			if got := starter([]byte(body)); got != mcStarterHandler {
				t.Fatalf("chủ tổ chức phải nhận bản đầy đủ, nhận %q", got)
			}
		})
		t.Run(path[len("/assignments/"+id):]+"/chủ bài", func(t *testing.T) {
			svc := &mcAssignmentSvc{s3AssignmentSvc{canManage: true}}
			status, body := s3Do(t, mcAssignmentApp(svc), "GET", path)
			if status != fiber.StatusOK {
				t.Fatalf("status=%d, muốn 200", status)
			}
			if got := starter([]byte(body)); got != mcStarterHandler {
				t.Fatalf("chủ bài phải nhận bản đầy đủ, nhận %q", got)
			}
		})
	}
}
