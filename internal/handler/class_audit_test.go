package handler

import (
	"context"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
)

type classAuditSpy struct {
	mu      sync.Mutex
	entries []model.AuditEntry
}

func (s *classAuditSpy) Record(_ context.Context, e model.AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, e)
	return nil
}

// Nhật ký lớp chỉ ghi cho lớp thuộc tổ chức, gắn đúng tổ chức và lớp; lớp cá nhân không để lại dòng nào.
func TestAuditClassResult_OnlyOrgClassesAreRecorded(t *testing.T) {
	orgID, classID, actor := uuid.New(), uuid.New(), uuid.New()
	for _, tc := range []struct {
		name  string
		class *dto.ClassResponseDTO
		want  int
	}{
		{"lớp tổ chức", &dto.ClassResponseDTO{ID: classID, OrganizationID: &orgID}, 1},
		{"lớp cá nhân", &dto.ClassResponseDTO{ID: classID}, 0},
		{"không có lớp", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spy := &classAuditSpy{}
			app := fiber.New()
			app.Post("/x", func(c *fiber.Ctx) error { c.Locals("user_id", actor); return c.Next() },
				middleware.Audit(spy, model.AuditActionClassCreate, "class", ""),
				func(c *fiber.Ctx) error {
					auditClassResult(c, tc.class, map[string]any{"k": "v"})
					return c.SendStatus(fiber.StatusCreated)
				})
			if _, err := app.Test(httptest.NewRequest("POST", "/x", nil)); err != nil {
				t.Fatal(err)
			}
			if len(spy.entries) != tc.want {
				t.Fatalf("số dòng nhật ký = %d, muốn %d", len(spy.entries), tc.want)
			}
			if tc.want == 1 {
				e := spy.entries[0]
				if e.OrganizationID == nil || *e.OrganizationID != orgID || e.TargetID != classID.String() ||
					e.Action != model.AuditActionClassCreate || e.TargetType != "class" || e.ActorID != actor {
					t.Fatalf("dòng nhật ký sai: %+v", e)
				}
			}
		})
	}
}

// Route không gắn Audit: helper không làm gì và không gọi service (handler dựng bằng service rỗng không được panic).
func TestAuditClassByID_NoAuditMiddlewareDoesNothing(t *testing.T) {
	app := fiber.New()
	h := &ClassHandler{}
	app.Post("/x", func(c *fiber.Ctx) error {
		h.auditClassByID(c, uuid.New(), uuid.New(), nil)
		return c.SendStatus(fiber.StatusOK)
	})
	resp, err := app.Test(httptest.NewRequest("POST", "/x", nil))
	if err != nil || resp.StatusCode != fiber.StatusOK {
		t.Fatalf("resp=%v err=%v", resp, err)
	}
}
