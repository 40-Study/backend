package service

// Lệnh quản trị LiveKit (ngoài CreateRoom) lỗi: phân loại như CreateRoom (không gọi được -> ErrLivekitUnavailable, sai
// khoá/secret -> ErrLivekitAuthFailed, còn lại -> ErrLivekitRequestFailed), ghi log có ngữ cảnh, không nuốt lỗi.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// twirpStatus: server trả lỗi twirp với mã code và HTTP status cho trước.
func twirpStatus(t *testing.T, status int, code string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"code":"` + code + `","msg":"x"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Phân loại trên lỗi thật của SDK cho UpdateParticipant/UpdateRoomMetadata/DeleteRoom.
func TestClassifyLivekitError_AdminCallsWithRealSDK(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		addr string
		want error
	}{
		{"không gọi được", closedAddr(t), ErrLivekitUnavailable},
		{"sai secret (401)", twirpUnauthenticated(t).Listener.Addr().String(), ErrLivekitAuthFailed},
		{"không đủ quyền (403)", twirpStatus(t, http.StatusForbidden, "permission_denied").Listener.Addr().String(), ErrLivekitAuthFailed},
		{"không tìm thấy người tham gia", twirpStatus(t, http.StatusNotFound, "not_found").Listener.Addr().String(), ErrLivekitRequestFailed},
	}
	for _, c := range cases {
		lk := realLivekitAt(t, c.addr)
		_, upErr := lk.UpdateParticipant(ctx, "room", "u", dto.UpdateParticipantDTO{CanPublish: ptrBool(false)})
		_, mdErr := lk.UpdateRoomMetadata(ctx, "room", dto.UpdateRoomMetadataDTO{Metadata: "{}"})
		delErr := lk.DeleteRoom(ctx, "room")
		for op, err := range map[string]error{"UpdateParticipant": upErr, "UpdateRoomMetadata": mdErr, "DeleteRoom": delErr} {
			if got := classifyLivekitError(err); got != c.want {
				t.Errorf("%s/%s: %v -> %v, muốn %v", c.name, op, err, got, c.want)
			}
		}
	}
	// Sai khoá vẫn là "LiveKit từ chối" (502), không phải "không gọi được".
	if !errors.Is(ErrLivekitAuthFailed, ErrLivekitRequestFailed) || errors.Is(ErrLivekitAuthFailed, ErrLivekitUnavailable) {
		t.Fatal("ErrLivekitAuthFailed phải bọc ErrLivekitRequestFailed")
	}
}

func TestLivekitFailureReason(t *testing.T) {
	cases := map[error]string{
		fmt.Errorf("x: %w", ErrLivekitNotConfigured): LivekitReasonNotConfigured,
		fmt.Errorf("x: %w", ErrLivekitUnavailable):   LivekitReasonUnreachable,
		fmt.Errorf("x: %w", ErrLivekitAuthFailed):    LivekitReasonAuthFailed,
		fmt.Errorf("x: %w", ErrLivekitRequestFailed): LivekitReasonRequestFailed,
		errors.New("lớp chưa có giảng viên"):         "",
		nil: "",
	}
	for err, want := range cases {
		if got := LivekitFailureReason(err); got != want {
			t.Errorf("%v -> %q, muốn %q", err, got, want)
		}
	}
}

// livekitCallFailure: lỗi gốc chỉ vào log (kèm thao tác + phòng + reason), lỗi trả về mang sentinel cho handler.
func TestLivekitCallFailure_ClassifiesAndLogsWithContext(t *testing.T) {
	if livekitCallFailure(nil, "op", "room", nil) != nil {
		t.Fatal("không lỗi thì trả nil")
	}
	_, raw := realLivekitAt(t, closedAddr(t)).UpdateParticipant(context.Background(), "room-x", "u", dto.UpdateParticipantDTO{})
	var got error
	out := captureStdLog(t, func() { got = livekitCallFailure(nil, "tắt mic người tham gia", "room-x", raw) })
	var callErr *LivekitCallError
	if !errors.As(got, &callErr) || !errors.Is(got, ErrLivekitUnavailable) || !errors.Is(got, raw) {
		t.Fatalf("got %v", got)
	}
	if strings.Contains(got.Error(), raw.Error()) {
		t.Errorf("Error() không được chứa lỗi gốc: %q", got.Error())
	}
	for _, want := range []string{"tắt mic người tham gia", "room-x", LivekitReasonUnreachable} {
		if !strings.Contains(out, want) {
			t.Errorf("log thiếu %q: %q", want, out)
		}
	}
}

// deleteLivekit: LiveKit giả chỉ có DeleteRoom trả lỗi cho trước.
type deleteLivekit struct {
	LivekitServiceInterface
	err error
}

func (l deleteLivekit) DeleteRoom(context.Context, string) error { return l.err }

// Xoá phòng vẫn không chặn thao tác (hành vi cũ) nhưng lỗi được ghi log kèm phòng và phiên; phòng đã mất thì im lặng.
func TestDeleteRoomLogged(t *testing.T) {
	session := &model.LivestreamSession{RoomName: "room-del"}
	session.ID = uuid.New()
	svc := &LivestreamService{livekitSvc: deleteLivekit{err: errors.New("twirp error unauthenticated: invalid token")}}
	out := captureStdLog(t, func() { svc.deleteRoomLogged(context.Background(), session, "kết thúc buổi") })
	for _, want := range []string{"room-del", session.ID.String(), "kết thúc buổi"} {
		if !strings.Contains(out, want) {
			t.Errorf("log thiếu %q: %q", want, out)
		}
	}
	for _, err := range []error{nil, errors.New("twirp error not_found: room does not exist")} {
		svc.livekitSvc = deleteLivekit{err: err}
		if out := captureStdLog(t, func() { svc.deleteRoomLogged(context.Background(), session, "x") }); out != "" {
			t.Errorf("%v: không được ghi log, có %q", err, out)
		}
	}
}

// Bắt đầu buổi ngay: phòng không mở được thì ERR_ROOM_NOT_OPEN luôn kèm buổi đã tạo (session_id, class_id, livestream_id nếu đã
// gắn) để web thử mở lại đúng buổi; reason chỉ có khi lỗi do LiveKit.
func TestStartNowRoomNotOpenErr_CarriesReason(t *testing.T) {
	classID, liveID := uuid.New(), uuid.New()
	cs := &model.ClassSession{BaseModel: model.BaseModel{ID: uuid.New()}}
	var ke *apperr.KnownError
	if got := startNowRoomNotOpenErr(nil, classID, cs); !errors.As(got, &ke) || ke.Code != "ERR_ROOM_NOT_OPEN" ||
		ke.Fields["session_id"] != cs.ID.String() || ke.Fields["class_id"] != classID.String() {
		t.Fatalf("không có lỗi LiveKit: vẫn kèm buổi đã tạo, có %+v", ke)
	} else if _, has := ke.Fields["reason"]; has {
		t.Fatalf("không có lỗi LiveKit thì không có reason: %+v", ke.Fields)
	} else if _, has := ke.Fields["livestream_id"]; has {
		t.Fatalf("chưa gắn phòng thì không có livestream_id: %+v", ke.Fields)
	}
	cs.LivestreamSessionID = &liveID
	got := startNowRoomNotOpenErr(fmt.Errorf("failed to create livekit room: %w", ErrLivekitUnavailable), classID, cs)
	if !errors.As(got, &ke) || ke.Code != "ERR_ROOM_NOT_OPEN" || ke.Status != http.StatusServiceUnavailable || ke.Fields["reason"] != LivekitReasonUnreachable ||
		ke.Fields["session_id"] != cs.ID.String() || ke.Fields["livestream_id"] != liveID.String() {
		t.Fatalf("got %+v", ke)
	}
	if errStartNowRoomNotOpen.Fields != nil {
		t.Fatal("không được sửa lỗi dùng chung")
	}
}
