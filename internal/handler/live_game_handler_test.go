package handler

// Lane BE-LIVE-GAME (C3): mã lỗi của contract (503 RECORDING_UNAVAILABLE, 409 RECORDING_ACTIVE, 409 INSUFFICIENT_COINS,
// 409 OUT_OF_STOCK) phải nằm ở cả "code" lẫn "error", và lỗi hạ tầng không lộ chuỗi gốc.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/service"
)

type stubRecAccess struct{ session *model.LivestreamSession }

func (s stubRecAccess) ManageableSession(context.Context, uuid.UUID, bool, uuid.UUID) (*model.LivestreamSession, error) {
	return s.session, nil
}
func (s stubRecAccess) ViewableSession(context.Context, uuid.UUID, bool, uuid.UUID) (*model.LivestreamSession, error) {
	return s.session, nil
}

func liveGameCall(t *testing.T, h fiber.Handler, method string) (int, map[string]interface{}) {
	t.Helper()
	app := fiber.New()
	uid := uuid.New()
	app.Add(method, "/x/:id", func(c *fiber.Ctx) error { c.Locals("user_id", uid); return c.Next() }, h)
	resp, err := app.Test(httptest.NewRequest(method, "/x/"+uuid.NewString(), nil))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	var body map[string]interface{}
	_ = json.Unmarshal(raw, &body)
	return resp.StatusCode, body
}

func TestLiveGame_RecordingUnavailable503(t *testing.T) {
	recs := service.NewLivestreamRecordingService(stubRecAccess{&model.LivestreamSession{Status: model.LivestreamStatusLive}}, nil, nil, nil, "videos")
	h := NewLiveGameHandler(recs, nil, nil, nil)
	for name, fn := range map[string]fiber.Handler{"start": h.StartRecording, "stop": h.StopRecording} {
		status, body := liveGameCall(t, fn, fiber.MethodPost)
		if status != fiber.StatusServiceUnavailable || body["code"] != "RECORDING_UNAVAILABLE" || body["error"] != "RECORDING_UNAVAILABLE" {
			t.Fatalf("%s: %d %v", name, status, body)
		}
	}
}

func TestLiveGame_ErrorMapping(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{service.ErrRecordingActive, 409, "RECORDING_ACTIVE"},
		{service.ErrInsufficientCoins, 409, "INSUFFICIENT_COINS"},
		{service.ErrRewardOutOfStock, 409, "OUT_OF_STOCK"},
		{service.ErrCoinRewardNotFound, 404, "ERR_NOT_FOUND"},
		{service.ErrNotSessionMember, 403, "NOT_SESSION_MEMBER"},
		{service.ErrSessionNotFound, 404, "ERR_NOT_FOUND"},
		{errors.New("pq: relation coin_rewards does not exist"), 500, "ERR_INTERNAL"},
	}
	for _, c := range cases {
		app := fiber.New()
		app.Get("/", func(ctx *fiber.Ctx) error { return respondLiveGameError(ctx, c.err) })
		resp, _ := app.Test(httptest.NewRequest("GET", "/", nil))
		raw, _ := io.ReadAll(resp.Body)
		var body map[string]interface{}
		_ = json.Unmarshal(raw, &body)
		if resp.StatusCode != c.status || body["code"] != c.code || body["error"] != c.code {
			t.Errorf("%v: %d %v, muốn %d %s", c.err, resp.StatusCode, body, c.status, c.code)
		}
		if strings.Contains(string(raw), "relation") {
			t.Errorf("lộ lỗi hạ tầng: %s", raw)
		}
	}
}

func TestLiveGame_ExternalRecordingRoutes(t *testing.T) {
	recs := service.NewLivestreamRecordingService(stubRecAccess{&model.LivestreamSession{Status: model.LivestreamStatusEnded}}, nil, nil, nil, "videos")
	h := NewLiveGameHandler(recs, nil, nil, nil)
	app := fiber.New()
	uid := uuid.New()
	auth := func(c *fiber.Ctx) error { c.Locals("user_id", uid); return c.Next() }
	app.Post("/livestream/:id/recordings/external", auth, h.AddExternalRecording)
	app.Post("/livestream/:id/recordings/:recId/import", auth, h.ImportRecording)
	app.Delete("/livestream/:id/recordings/:recId", auth, h.DeleteExternalRecording)
	call := func(path, body string) (int, map[string]interface{}) {
		method := fiber.MethodPost
		if strings.HasPrefix(path, "DELETE ") {
			method, path = fiber.MethodDelete, strings.TrimPrefix(path, "DELETE ")
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]interface{}
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}
	sid := uuid.NewString()
	if status, body := call("/livestream/"+sid+"/recordings/external", "{bad"); status != 400 || body["code"] != "ERR_VALIDATION" {
		t.Fatalf("body hỏng: %d %v", status, body)
	}
	// Chưa bật bản ghi ngoài (EnableExternal): 503 như ghi hình.
	if status, body := call("/livestream/"+sid+"/recordings/external", `{"url":"https://playback.eeo.cn/v.mp4"}`); status != 503 || body["code"] != "RECORDING_UNAVAILABLE" {
		t.Fatalf("chưa bật: %d %v", status, body)
	}
	if status, body := call("/livestream/"+sid+"/recordings/abc/import", ""); status != 404 {
		t.Fatalf("recId sai dạng: %d %v", status, body)
	}
	if status, body := call("DELETE /livestream/"+sid+"/recordings/abc", ""); status != 404 {
		t.Fatalf("DELETE recId sai dạng: %d %v", status, body)
	}
	if status, body := call("DELETE /livestream/"+sid+"/recordings/"+uuid.NewString(), ""); status != 503 || body["code"] != "RECORDING_UNAVAILABLE" {
		t.Fatalf("DELETE khi chưa bật: %d %v", status, body)
	}
}

func TestLiveGame_ListRecordingsHasCanManage(t *testing.T) {
	recs := service.NewLivestreamRecordingService(stubRecAccess{&model.LivestreamSession{Status: model.LivestreamStatusEnded}}, newEmptyRecStore(), nil, nil, "videos")
	h := NewLiveGameHandler(recs, nil, nil, nil)
	status, body := liveGameCall(t, h.ListRecordings, fiber.MethodGet)
	// Tính năng bản ghi ngoài chưa bật (không EnableExternal): can_manage false dù người gọi quản trị được phiên.
	if status != 200 || body["can_manage"] != false {
		t.Fatalf("GET recordings phải có can_manage=false cạnh data khi chưa bật: %d %v", status, body)
	}
	if _, isList := body["data"].([]interface{}); !isList {
		t.Fatalf("data vẫn là mảng: %v", body["data"])
	}
}

// emptyRecStore: kho bản ghi rỗng cho test handler (không cần DB).
type emptyRecStore struct{}

func newEmptyRecStore() emptyRecStore { return emptyRecStore{} }

func (emptyRecStore) Create(context.Context, *model.LivestreamRecording) error { return nil }
func (emptyRecStore) FindOpen(context.Context, uuid.UUID) (*model.LivestreamRecording, error) {
	return nil, nil
}
func (emptyRecStore) ListBySession(context.Context, uuid.UUID) ([]model.LivestreamRecording, error) {
	return nil, nil
}
func (emptyRecStore) UpdateIfOpen(context.Context, uuid.UUID, map[string]interface{}) error {
	return nil
}

func TestLiveGame_ClassArchivedMessagePerRoute(t *testing.T) {
	for name, c := range map[string]struct {
		fn   func(*fiber.Ctx, error) error
		want string
	}{
		"route bản ghi": {respondRecordingWriteError, "Lớp đã lưu trữ, không thể thay đổi bản ghi."},
		"route khác":    {respondLiveGameError, "Lớp đã lưu trữ, chỉ được xem. Hãy mở lại lớp để thay đổi."},
	} {
		fn := c.fn
		status, body := liveGameCall(t, func(ctx *fiber.Ctx) error { return fn(ctx, service.ErrClassArchived) }, fiber.MethodGet)
		if status != 409 || body["code"] != "CLASS_ARCHIVED" || body["message"] != c.want {
			t.Errorf("%s: %d %v", name, status, body)
		}
	}
}

// Thẻ đóng băng chuỗi đã ngừng bán: client cũ nhận 410 và không có gì bị trừ (handler không chạm service/DB).
func TestPurchaseStreakFreeze_Discontinued(t *testing.T) {
	status, body := liveGameCall(t, (&LiveGameHandler{}).PurchaseStreakFreeze, "POST")
	if status != 410 || body["code"] != "STREAK_FREEZE_DISCONTINUED" {
		t.Fatalf("status/body = %d/%v, muốn 410 STREAK_FREEZE_DISCONTINUED", status, body)
	}
}
