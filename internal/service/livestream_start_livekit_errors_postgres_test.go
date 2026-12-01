package service

// Bắt đầu buổi khi LiveKit lỗi (Postgres thật, LivekitService thật gọi qua SDK): chỉ lỗi mạng mới là
// ErrLivekitUnavailable (503 LIVEKIT_UNREACHABLE); LiveKit trả lời nhưng từ chối (sai secret) hoặc request bị huỷ là
// ErrLivekitRequestFailed (502). Mọi trường hợp buổi vẫn "scheduled".

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// realLivekitAt: LivekitService thật trỏ tới addr ("host:port").
func realLivekitAt(t *testing.T, addr string) *LivekitService {
	t.Helper()
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	return NewLivekitService(&config.Config{LivekitAPIKey: "qa-key", LivekitAPISecret: "qa-secret-qa-secret-qa-secret-qa",
		LivekitNodeIP: host, LivekitNodePort: port})
}

// closedAddr: địa chỉ loopback chắc chắn không có ai nghe (connection refused).
func closedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

// twirpUnauthenticated: server trả lỗi twirp như LiveKit khi sai khoá/secret.
func twirpUnauthenticated(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":"unauthenticated","msg":"invalid token"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (f *liveRoomFixture) startAndCheckScheduled(lk LivekitServiceInterface) error {
	f.t.Helper()
	f.svc.livekitSvc = lk
	s := f.session(model.LivestreamStatusScheduled, time.Minute, 100, false)
	_, err := f.svc.Start(context.Background(), f.host, false, s.ID)
	var got model.LivestreamSession
	if dbErr := f.db.First(&got, "id = ?", s.ID).Error; dbErr != nil {
		f.t.Fatal(dbErr)
	}
	if got.Status != model.LivestreamStatusScheduled || got.StartedAt != nil {
		f.t.Fatalf("start lỗi nhưng buổi thành %s (started_at %v), muốn scheduled", got.Status, got.StartedAt)
	}
	return err
}

func TestLivestreamStart_LivekitUnreachableKeepsSessionScheduled(t *testing.T) {
	f := newLiveRoomFixture(t)
	err := f.startAndCheckScheduled(realLivekitAt(t, closedAddr(t)))
	if !errors.Is(err, ErrLivekitUnavailable) || errors.Is(err, ErrLivekitRequestFailed) {
		t.Fatalf("connection refused: err = %v, muốn ErrLivekitUnavailable", err)
	}

	// Thiếu cấu hình vẫn là lỗi riêng của nó.
	f.lk.createRoomErr = ErrLivekitNotConfigured
	err = f.startAndCheckScheduled(f.lk)
	if !errors.Is(err, ErrLivekitNotConfigured) || errors.Is(err, ErrLivekitUnavailable) {
		t.Fatalf("thiếu cấu hình: err = %v", err)
	}
}

func TestLivestreamStart_LivekitRejectionIsNotReportedUnreachable(t *testing.T) {
	f := newLiveRoomFixture(t)
	srv := twirpUnauthenticated(t)
	err := f.startAndCheckScheduled(realLivekitAt(t, srv.Listener.Addr().String()))
	if !errors.Is(err, ErrLivekitRequestFailed) || errors.Is(err, ErrLivekitUnavailable) {
		t.Fatalf("sai secret: err = %v, muốn ErrLivekitRequestFailed", err)
	}
}

// Phân loại trên lỗi thật của SDK: huỷ request không phải "không gọi được", hết deadline thì có.
func TestClassifyCreateRoomError_CancelledVersusTimeout(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
	}))
	t.Cleanup(slow.Close)
	lk := realLivekitAt(t, slow.Listener.Addr().String())
	req := dto.CreateRoomDTO{RoomName: "qa-room"}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := lk.CreateRoom(cancelled, req)
	if got := classifyCreateRoomError(err); got != ErrLivekitRequestFailed {
		t.Errorf("request bị huỷ (%v) -> %v, muốn ErrLivekitRequestFailed", err, got)
	}

	short, cancel2 := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel2()
	_, err = lk.CreateRoom(short, req)
	if got := classifyCreateRoomError(err); got != ErrLivekitUnavailable {
		t.Errorf("hết deadline (%v) -> %v, muốn ErrLivekitUnavailable", err, got)
	}
}
