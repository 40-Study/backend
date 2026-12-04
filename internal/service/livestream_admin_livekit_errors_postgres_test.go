package service

// Lệnh quản trị trong phòng đang live (chia sẻ màn hình, khoá bảng trắng) khi LiveKit lỗi (Postgres thật, LivekitService
// thật gọi qua SDK): lỗi trả về đã phân loại để handler trả 503 LIVEKIT_UNREACHABLE / 502 LIVEKIT_AUTH_FAILED thay vì 500.

import (
	"context"
	"errors"
	"testing"
	"time"

	"study.com/v1/internal/model"
)

func TestLivestreamAdminCalls_LivekitErrorsAreClassified(t *testing.T) {
	f := newLiveRoomFixture(t)
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	ctx := context.Background()
	cases := []struct {
		name string
		addr string
		want error
	}{
		{"không gọi được", closedAddr(t), ErrLivekitUnavailable},
		{"sai secret", twirpUnauthenticated(t).Listener.Addr().String(), ErrLivekitAuthFailed},
	}
	for _, c := range cases {
		f.svc.livekitSvc = realLivekitAt(t, c.addr)
		calls := map[string]error{
			"StartScreenShare": f.svc.StartScreenShare(ctx, f.host, false, s.ID, f.student),
			"StopScreenShare":  f.svc.StopScreenShare(ctx, f.host, false, s.ID, f.student),
			"LockWhiteboard":   f.svc.LockWhiteboard(ctx, f.host, false, s.ID, true),
			"KickParticipant":  f.svc.KickParticipant(ctx, f.host, false, s.ID, f.student),
		}
		for op, err := range calls {
			var callErr *LivekitCallError
			if !errors.As(err, &callErr) || !errors.Is(err, c.want) {
				t.Errorf("%s/%s: err = %v, muốn LivekitCallError bọc %v", c.name, op, err, c.want)
			}
		}
	}
}
