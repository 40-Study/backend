package router

// FCM: route THẬT + AuthMiddleware THẬT (miniredis); service giả. POST/DELETE /notifications/devices phải tới handler
// token thiết bị (DELETE không bị "/:id" bắt nhầm thành xoá thông báo id "devices").

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/utils"
)

type devicesNotificationSvc struct{ deletes int }

func (s *devicesNotificationSvc) GetNotifications(uuid.UUID, int, int) (*dto.NotificationListResponseDTO, error) {
	return &dto.NotificationListResponseDTO{}, nil
}
func (s *devicesNotificationSvc) GetUnreadCount(uuid.UUID) (int64, error)          { return 0, nil }
func (s *devicesNotificationSvc) MarkAsRead(uuid.UUID, uuid.UUID) error            { return nil }
func (s *devicesNotificationSvc) MarkAllAsRead(uuid.UUID) error                    { return nil }
func (s *devicesNotificationSvc) SendNotification(dto.CreateNotificationDTO) error { return nil }
func (s *devicesNotificationSvc) DeleteNotification(uuid.UUID, uuid.UUID) error {
	s.deletes++
	return nil
}
func (s *devicesNotificationSvc) GetSettings(uuid.UUID) (*dto.NotificationSettingsResponseDTO, error) {
	return nil, nil
}
func (s *devicesNotificationSvc) UpdateSettings(uuid.UUID, dto.UpdateNotificationSettingsDTO) (*dto.NotificationSettingsResponseDTO, error) {
	return nil, nil
}

type devicesRegistrar struct {
	registered   []string
	unregistered []string
	user         uuid.UUID
}

func (d *devicesRegistrar) Register(userID uuid.UUID, token, platform string) error {
	d.user = userID
	d.registered = append(d.registered, token+"|"+platform)
	return nil
}
func (d *devicesRegistrar) Unregister(userID uuid.UUID, token string) error {
	d.user = userID
	d.unregistered = append(d.unregistered, token)
	return nil
}

func TestNotificationDeviceRoutes(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "notification-devices-route-test-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}
	userID := uuid.New()
	if err := rdb.Set(context.Background(), constants.KeyUserVersion(userID.String()), int64(1), 0).Err(); err != nil {
		t.Fatal(err)
	}
	tok, _, err := utils.GenerateTokens(cfg, userID, uuid.New(), "STUDENT", nil, 1)
	if err != nil {
		t.Fatal(err)
	}

	svc := &devicesNotificationSvc{}
	devices := &devicesRegistrar{}
	h := handler.NewNotificationHandler(svc)
	h.SetDeviceTokens(devices)
	permChecker := middleware.NewPermissionChecker(&fakeUSRRepoCR{systemRoleID: uuid.New()}, &fakeSRRepoCR{}, nil, nil)
	app := fiber.New()
	SetupNotificationRoutes(app.Group("/api"), cfg, h, rdb, permChecker)

	do := func(method, body string, auth bool) (int, string) {
		req := httptest.NewRequest(method, "/api/notifications/devices", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if auth {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	if code, _ := do("POST", `{"token":"abc","platform":"android"}`, false); code != 401 {
		t.Fatalf("chưa đăng nhập phải 401, có %d", code)
	}
	if code, body := do("POST", `{"token":"abc","platform":"android"}`, true); code != 200 {
		t.Fatalf("đăng ký token phải 200, có %d %s", code, body)
	}
	if len(devices.registered) != 1 || devices.registered[0] != "abc|android" || devices.user != userID {
		t.Fatalf("đăng ký sai: %+v", devices)
	}
	if code, body := do("DELETE", `{"token":"abc"}`, true); code != 200 {
		t.Fatalf("huỷ token phải 200, có %d %s", code, body)
	}
	if len(devices.unregistered) != 1 || svc.deletes != 0 {
		t.Fatalf("DELETE /devices bị route /:id bắt: unregistered=%v deletes=%d", devices.unregistered, svc.deletes)
	}
}
