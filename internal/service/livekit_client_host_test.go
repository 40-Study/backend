package service

import (
	"testing"

	"study.com/v1/internal/config"
)

// Client LiveKit thật dùng đúng địa chỉ của phép thử lúc khởi động: khoảng trắng thừa trong NODE_IP/PORT bị bỏ, IPv6 có
// ngoặc vuông. Trước đây client ghép chuỗi thô nên phép thử im lặng mà mọi CreateRoom đều lỗi.
func TestLivekitClientHostMatchesProbeAddr(t *testing.T) {
	cases := []struct{ ip, port, want string }{
		{"127.0.0.1 ", " 7880", "http://127.0.0.1:7880"},
		{"::1", "7880", "http://[::1]:7880"},
		{"livekit", "7880", "http://livekit:7880"},
	}
	for _, c := range cases {
		cfg := &config.Config{LivekitNodeIP: c.ip, LivekitNodePort: c.port}
		if got := NewLivekitService(cfg).host; got != c.want {
			t.Errorf("NODE_IP=%q NODE_PORT=%q: host %q, muốn %q", c.ip, c.port, got, c.want)
		}
		if got := "http://" + livekitAdminAddr(cfg); got != c.want {
			t.Errorf("probe addr %q, muốn %q", got, c.want)
		}
	}
}
