package handler

// GD1 B1d: lỗi gắn phòng từ ClassService đi qua classErrorStatus/classErrorBody với đúng status và mã (không rơi về 400
// "Failed to update class" chung). Lỗi buổi học đi qua scheduleFail (KnownError có mã) nên không cần thêm gì.

import (
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/service"
)

func TestClassErrorMapping_RoomErrors(t *testing.T) {
	busy := service.ErrRoomBusy.WithFields(map[string]any{"room_id": uuid.New(), "conflict_session_id": uuid.New()})
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{service.ErrRoomInvalid, 400, service.ErrRoomInvalidCode},
		{service.ErrRoomOrgClassOnly, 400, service.ErrRoomOrgClassOnlyCode},
		{busy, 409, service.ErrRoomBusyCode},
	}
	for _, c := range cases {
		if got := classErrorStatus(c.err); got != c.status {
			t.Errorf("%v: status %d, muốn %d", c.err, got, c.status)
		}
		body := classErrorBody(c.err)
		if body["code"] != c.code {
			t.Errorf("%v: code %v, muốn %s", c.err, body["code"], c.code)
		}
	}
	if body := classErrorBody(busy); body["conflict_session_id"] == nil {
		t.Errorf("ERR_ROOM_BUSY thiếu conflict_session_id: %v", body)
	}
}
