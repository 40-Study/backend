package service

import (
	"bytes"
	"errors"
	"log"
	"net"
	"strings"
	"testing"

	"study.com/v1/internal/config"
)

// captureStdLog gom log chuẩn trong lúc chạy fn.
func captureStdLog(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	prev, flags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() { log.SetOutput(prev); log.SetFlags(flags) }()
	fn()
	return buf.String()
}

// Lúc khởi động: địa chỉ quản trị LiveKit không tới được thì cảnh báo, nêu địa chỉ đã phân giải và gợi ý localhost; tới
// được thì im lặng.
func TestWarnIfLivekitUnreachable(t *testing.T) {
	addr := closedAddr(t)
	var ok bool
	out := captureStdLog(t, func() { ok = warnIfLivekitUnreachable(addr, net.DialTimeout) })
	if ok || !strings.Contains(out, addr) || !strings.Contains(out, "localhost") || !strings.Contains(out, "LIVEKIT_UNREACHABLE") {
		t.Fatalf("ok=%v, log=%q", ok, out)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	out = captureStdLog(t, func() { ok = warnIfLivekitUnreachable(ln.Addr().String(), net.DialTimeout) })
	if !ok || out != "" {
		t.Fatalf("LiveKit tới được: ok=%v, log=%q", ok, out)
	}
}

// Lỗi mở phòng được ghi kèm lỗi gốc và địa chỉ quản trị, không bao giờ kèm khoá/secret.
func TestLogCreateRoomFailure_LogsCauseWithoutSecrets(t *testing.T) {
	cfg := &config.Config{LivekitAPIKey: "key-should-not-leak", LivekitAPISecret: "secret-should-not-leak",
		LivekitNodeIP: "host.docker.internal", LivekitNodePort: "7880"}
	cause := errors.New("dial tcp: lookup host.docker.internal: no such host")
	cases := []struct {
		kind error
		want []string
	}{
		{ErrLivekitUnavailable, []string{"room-1", "host.docker.internal:7880", "no such host"}},
		{ErrLivekitRequestFailed, []string{"room-1", "host.docker.internal:7880", "từ chối"}},
		{ErrLivekitNotConfigured, []string{"room-1", "chưa cấu hình"}},
	}
	for _, c := range cases {
		out := captureStdLog(t, func() { logCreateRoomFailure(cfg, "room-1", c.kind, cause) })
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%v: log thiếu %q: %q", c.kind, w, out)
			}
		}
		if strings.Contains(out, "should-not-leak") {
			t.Errorf("%v: log lộ khoá/secret: %q", c.kind, out)
		}
	}
}
