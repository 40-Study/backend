package handler

// End trả 409 kèm mã riêng (ERR_LIVE_ALREADY_ENDED / ERR_LIVE_NOT_STARTED) để web chỉ coi "đã kết thúc" là thành công;
// xoá phòng LiveKit lỗi thì 200 kèm warning LIVEKIT_ROOM_NOT_CLOSED.

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/service"
)

// roomCloseFailedSvc: End chốt ended nhưng LiveKit không xoá được phòng.
type roomCloseFailedSvc struct{ stubLivestreamService }

func (s *roomCloseFailedSvc) End(_ context.Context, _ uuid.UUID, _ bool, id uuid.UUID) (*model.LivestreamSession, error) {
	return &model.LivestreamSession{BaseModel: model.BaseModel{ID: id}, Status: model.LivestreamStatusEnded, RoomCloseFailed: true}, nil
}

func postEnd(t *testing.T, h *LivestreamHandler) (int, map[string]any) {
	t.Helper()
	app := mountWithCaller("POST", "/livestream/:id/end", uuid.New(), h.End)
	resp, err := app.Test(httptest.NewRequest("POST", "/livestream/"+uuid.NewString()+"/end", nil))
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return resp.StatusCode, body
}

func TestLivestreamEnd_ConflictCarriesCode(t *testing.T) {
	for err, code := range map[error]string{
		service.ErrLivestreamAlreadyEnded: "ERR_LIVE_ALREADY_ENDED",
		service.ErrLivestreamNotStarted:   "ERR_LIVE_NOT_STARTED",
	} {
		status, body := postEnd(t, NewLivestreamHandler(&stubLivestreamService{authzErr: err}, nil))
		if status != fiber.StatusConflict || body["code"] != code || body["message"] != "LIVESTREAM_STATE_CONFLICT" {
			t.Fatalf("%v: status=%d body=%v, muốn 409 code=%s", err, status, body, code)
		}
	}
}

func TestLivestreamEnd_RoomCloseFailedAddsWarning(t *testing.T) {
	svc := &roomCloseFailedSvc{}
	status, body := postEnd(t, NewLivestreamHandler(svc, nil))
	data, _ := body["data"].(map[string]any)
	if status != fiber.StatusOK || body["warning"] != "LIVEKIT_ROOM_NOT_CLOSED" || data["room_close_failed"] != true {
		t.Fatalf("status=%d body=%v", status, body)
	}
}
