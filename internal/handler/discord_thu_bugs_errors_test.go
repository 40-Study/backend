package handler_test

// Discord bug-report (03/12/2026): /notifications/* và /invitations/* trả {"error": err.Error()} thô (luôn 400/500, không có
// code). Nay lỗi không xác định -> 500 ERR_INTERNAL không lộ chuỗi lỗi nội bộ; lỗi nghiệp vụ giữ status + code của nó.
// Handler THẬT, service thay bằng stub.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/service"
)

type thuNotifSvc struct {
	service.NotificationServiceInterface
	err error
}

func (s *thuNotifSvc) GetSettings(uuid.UUID) (*dto.NotificationSettingsResponseDTO, error) {
	return nil, s.err
}
func (s *thuNotifSvc) UpdateSettings(uuid.UUID, dto.UpdateNotificationSettingsDTO) (*dto.NotificationSettingsResponseDTO, error) {
	return nil, s.err
}

func TestThuBugs_NotificationSettings_ErrorHasCodeNoLeak(t *testing.T) {
	const leak = "pq: relation \"notification_settings\" does not exist"
	h := handler.NewNotificationHandler(&thuNotifSvc{err: errors.New(leak)})
	app := fiber.New()
	app.Use(qa7AsUser(uuid.New()))
	app.Get("/settings", h.GetSettings)
	app.Put("/settings", h.UpdateSettings)
	for _, tc := range []struct{ method, body string }{{"GET", ""}, {"PUT", `{"push_promotions":true}`}} {
		code, out, raw := qa7Do(t, app, tc.method, "/settings", tc.body)
		if code != 500 || out["code"] != "ERR_INTERNAL" || out["message"] == "" || strings.Contains(raw, "notification_settings") {
			t.Fatalf("%s: status=%d body=%s, muốn 500 ERR_INTERNAL không lộ lỗi nội bộ", tc.method, code, raw)
		}
	}
	code, out, raw := qa7Do(t, app, "PUT", "/settings", `{"push_promotions":`)
	if code != 400 || out["code"] != "ERR_INVALID_REQUEST" {
		t.Fatalf("body hỏng: status=%d body=%s, muốn 400 ERR_INVALID_REQUEST", code, raw)
	}
}

type thuInviteSvc struct {
	service.ParentInvitationServiceInterface
	err error
}

func (s *thuInviteSvc) RespondToInvitation(context.Context, uuid.UUID, uuid.UUID, string) error {
	return s.err
}
func (s *thuInviteSvc) GetPendingInvitations(context.Context, uuid.UUID) ([]dto.PendingInvitationDto, error) {
	return nil, s.err
}

func TestThuBugs_Invitations_ErrorStatusAndCode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"hết hạn", apperr.ConflictCode("INVITATION_EXPIRED", "Lời mời đã hết hạn"), 409, "INVITATION_EXPIRED"},
		{"không tồn tại", apperr.NotFound("Lời mời không tồn tại"), 404, apperr.NotFoundCode},
		{"lỗi DB", errors.New("pq: deadlock detected on parent_invitations"), 500, "ERR_INTERNAL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := handler.NewParentInvitationHandler(&thuInviteSvc{err: tc.err})
			app := fiber.New()
			app.Use(qa7AsUser(uuid.New()))
			app.Post("/:id/respond", h.RespondToInvitation)
			app.Get("/pending", h.GetPendingInvitations)
			code, out, raw := qa7Do(t, app, "POST", "/"+uuid.NewString()+"/respond", `{"action":"accept"}`)
			if code != tc.status || out["code"] != tc.code || strings.Contains(raw, "pq:") {
				t.Fatalf("respond: status=%d body=%s, muốn %d %s", code, raw, tc.status, tc.code)
			}
			if tc.status == 500 {
				code, out, raw = qa7Do(t, app, "GET", "/pending", "")
				if code != 500 || out["code"] != "ERR_INTERNAL" || strings.Contains(raw, "pq:") {
					t.Fatalf("pending: status=%d body=%s, muốn 500 ERR_INTERNAL không lộ lỗi", code, raw)
				}
			}
		})
	}
}
