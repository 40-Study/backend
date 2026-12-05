package service

import (
	"context"
	"errors"
	"net"
	"strings"
	"syscall"
	"testing"

	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
)

// Lệnh quản trị LiveKit hỏng phải ra đúng loại lỗi (mạng / bị từ chối / chưa cấu hình) để handler trả 503/502 kèm reason,
// thay vì lỗi SDK thô (500) hoặc bị bỏ qua. Lỗi gốc vẫn đi theo Unwrap cho log.
func TestWrapLivekitAdminError_ClassifiesAndKeepsCause(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	rejected := errors.New("twirp error unauthenticated: invalid API key")
	cases := []struct {
		name string
		in   error
		kind error
	}{
		{"không kết nối được", refused, ErrLivekitUnavailable},
		{"LiveKit từ chối (401 sai khoá)", rejected, ErrLivekitRequestFailed},
		{"chưa cấu hình", ErrLivekitNotConfigured, ErrLivekitNotConfigured},
	}
	for _, c := range cases {
		got := wrapLivekitAdminError("127.0.0.1:7880", "UpdateParticipant", "room", c.in)
		if !errors.Is(got, c.kind) {
			t.Errorf("%s: errors.Is(%v) = false, lỗi = %v", c.name, c.kind, got)
		}
		if !errors.Is(got, c.in) {
			t.Errorf("%s: mất lỗi gốc", c.name)
		}
		if again := wrapLivekitAdminError("x", "UpdateParticipant", "room", got); again != got {
			t.Errorf("%s: bọc lần hai phải giữ nguyên lỗi đã phân loại", c.name)
		}
		known := LivekitFailureKnownError(got)
		if known == nil || known.Fields["reason"] == "" || known.Code == "" {
			t.Errorf("%s: thiếu mã/reason: %+v", c.name, known)
		}
	}
	if wrapLivekitAdminError("x", "DeleteRoom", "r", nil) != nil {
		t.Error("nil phải giữ nil")
	}
	if LivekitFailureKnownError(errors.New("lỗi khác")) != nil {
		t.Error("lỗi không thuộc LiveKit không được ánh xạ")
	}
}

func TestLivekitFailureKnownError_StatusCodeAndReason(t *testing.T) {
	want := map[error][3]any{
		ErrLivekitNotConfigured: {503, "ERR_LIVE_UNAVAILABLE", LivekitReasonNotConfigured},
		ErrLivekitUnavailable:   {503, "ERR_LIVE_UNAVAILABLE", LivekitReasonUnreachable},
		ErrLivekitRequestFailed: {502, "ERR_LIVE_ROOM_FAILED", LivekitReasonRequestFailed},
	}
	for sentinel, w := range want {
		k := LivekitFailureKnownError(errors.Join(errors.New("bọc"), sentinel))
		if k == nil || k.Status != w[0] || k.Code != w[1] || k.Fields["reason"] != w[2] || k.Message == "" {
			t.Errorf("%v: %+v, muốn %v", sentinel, k, w)
		}
	}
}

// Mọi lệnh quản trị của LivekitService (không chỉ CreateRoom) phải báo "chưa cấu hình" bằng sentinel, không gọi SDK.
func TestLivekitService_EveryAdminCommandReportsNotConfigured(t *testing.T) {
	svc := NewLivekitService(&config.Config{})
	ctx := context.Background()
	calls := map[string]error{}
	_, calls["ListRooms"] = svc.ListRooms(ctx)
	_, calls["GetRoom"] = svc.GetRoom(ctx, "r")
	calls["DeleteRoom"] = svc.DeleteRoom(ctx, "r")
	_, calls["UpdateRoomMetadata"] = svc.UpdateRoomMetadata(ctx, "r", dto.UpdateRoomMetadataDTO{})
	_, calls["ListParticipants"] = svc.ListParticipants(ctx, "r")
	_, calls["GetParticipant"] = svc.GetParticipant(ctx, "r", "u")
	calls["RemoveParticipant"] = svc.RemoveParticipant(ctx, "r", "u")
	_, calls["UpdateParticipant"] = svc.UpdateParticipant(ctx, "r", "u", dto.UpdateParticipantDTO{})
	calls["SendData"] = svc.SendData(ctx, "r", dto.SendDataDTO{Data: "x"})
	for op, err := range calls {
		if !errors.Is(err, ErrLivekitNotConfigured) {
			t.Errorf("%s: err = %v, muốn ErrLivekitNotConfigured", op, err)
		}
	}
}

// Gọi thật qua SDK tới cổng không ai nghe (cấu hình sai máy): lỗi phải là "không kết nối được" với địa chỉ trong log, chứ
// không phải 500 thô. Đây là đúng tình huống LIVEKIT_NODE_IP trỏ nhầm máy.
func TestLivekitService_UnreachableHostSurfacesAsUnavailable(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("không mở được cổng thử:", err)
	}
	host, port, _ := net.SplitHostPort(l.Addr().String())
	_ = l.Close() // cổng vừa đóng: connection refused
	svc := NewLivekitService(&config.Config{LivekitAPIKey: "k", LivekitAPISecret: strings.Repeat("s", 32), LivekitNodeIP: host, LivekitNodePort: port})
	ctx := context.Background()
	if err := svc.DeleteRoom(ctx, "r"); !errors.Is(err, ErrLivekitUnavailable) {
		t.Errorf("DeleteRoom: %v, muốn ErrLivekitUnavailable", err)
	}
	if _, err := svc.UpdateParticipant(ctx, "r", "u", dto.UpdateParticipantDTO{}); !errors.Is(err, ErrLivekitUnavailable) {
		t.Errorf("UpdateParticipant: %v, muốn ErrLivekitUnavailable", err)
	}
	if err := svc.SendData(ctx, "r", dto.SendDataDTO{Data: "x"}); !errors.Is(err, ErrLivekitUnavailable) {
		t.Errorf("SendData: %v, muốn ErrLivekitUnavailable", err)
	}
}
