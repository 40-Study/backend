package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"study.com/v1/internal/apperr"
)

const (
	recordingURLMaxLen      = 1000 // link GV nhập (vừa cột source_url)
	recordingRedirectMaxLen = 8000 // đích chuyển hướng (URL CDN ký sẵn có thể rất dài, không lưu vào DB)
	recordingImportRedirect = 5
)

var (
	// errRecordingAddrBlocked: kết nối tới địa chỉ nội bộ bị chặn (chống SSRF khi sao bản ghi về MinIO).
	errRecordingAddrBlocked = errors.New("địa chỉ nội bộ không được phép")
	// errRecordingRedirectRejected: chuyển hướng tới link ngoài luật (host lạ, http, cổng khác, quá nhiều lần).
	errRecordingRedirectRejected = errors.New("chuyển hướng không được phép")
)

// blockedRecordingNets: dải đặc biệt ngoài các hàm net.IP.Is* bên dưới: CGNAT, "this network", IETF protocol
// assignments, benchmarking, dự trữ (240/4), NAT64 (map về IPv4 nội bộ trên máy có NAT64) và 6to4 (nhúng IPv4 bất kỳ).
var blockedRecordingNets = func() []*net.IPNet {
	var out []*net.IPNet
	for _, cidr := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4",
		"64:ff9b::/96", "64:ff9b:1::/48", "2002::/16"} {
		_, n, err := net.ParseCIDR(cidr)
		if err != nil {
			panic(err)
		}
		out = append(out, n)
	}
	return out
}()

// blockedRecordingIP: loopback, private, link-local, multicast, unspecified và các dải ở blockedRecordingNets.
func blockedRecordingIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	for _, n := range blockedRecordingNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// recordingURLGuard: luật link bản ghi ngoài, dùng chung cho lúc GV thêm link, lúc tải về và cho MỌI bước chuyển hướng.
// allowPrivate/allowAnyPort chỉ bật trong test (server HTTPS cục bộ).
type recordingURLGuard struct {
	hosts        map[string]bool
	allowPrivate bool
	allowAnyPort bool // chỉ test: server HTTPS cục bộ chạy ở cổng ngẫu nhiên
}

func newRecordingURLGuard(hostsCSV string) *recordingURLGuard {
	g := &recordingURLGuard{hosts: map[string]bool{}}
	for _, h := range strings.Split(hostsCSV, ",") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			g.hosts[h] = true
		}
	}
	return g
}

func recordingURLInvalid(msg string) error {
	return &apperr.KnownError{Status: 400, Code: "RECORDING_URL_INVALID", Message: msg}
}

// check: https, cổng mặc định (443), không có user:pass, host nằm trong danh sách cho phép (khớp đúng tên), không phải
// IP nội bộ. maxLen: recordingURLMaxLen cho link GV nhập, recordingRedirectMaxLen cho đích chuyển hướng.
func (g *recordingURLGuard) check(raw string, maxLen int) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxLen {
		return nil, recordingURLInvalid(fmt.Sprintf("Link bản ghi phải có từ 1 đến %d ký tự.", maxLen))
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, recordingURLInvalid("Link bản ghi không hợp lệ.")
	}
	if u.Scheme != "https" {
		return nil, recordingURLInvalid("Link bản ghi phải dùng https.")
	}
	if p := u.Port(); p != "" && p != "443" && !g.allowAnyPort {
		return nil, recordingURLInvalid("Link bản ghi phải dùng cổng https mặc định (443).")
	}
	if u.User != nil {
		return nil, recordingURLInvalid("Link bản ghi không được chứa tên đăng nhập hay mật khẩu.")
	}
	host := strings.ToLower(u.Hostname())
	if ip := net.ParseIP(host); ip != nil && blockedRecordingIP(ip) && !g.allowPrivate {
		return nil, recordingURLInvalid("Link bản ghi không được trỏ tới địa chỉ nội bộ.")
	}
	if !g.hosts[host] {
		return nil, recordingURLInvalid("Link bản ghi phải thuộc nền tảng được phép: " + g.hostList() + ".")
	}
	return u, nil
}

func (g *recordingURLGuard) hostList() string {
	out := make([]string, 0, len(g.hosts))
	for h := range g.hosts {
		out = append(out, h)
	}
	return strings.Join(out, ", ")
}

// httpClient: client tải bản ghi. Mọi bước chuyển hướng phải qua check (host cho phép, https); dialer từ chối địa chỉ
// nội bộ SAU khi phân giải DNS, nên một host cho phép trỏ về IP nội bộ cũng bị chặn. tlsTransport != nil chỉ trong test.
func (g *recordingURLGuard) httpClient(tlsTransport *http.Transport) *http.Client {
	dialer := &net.Dialer{Timeout: 15 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if ip := net.ParseIP(host); ip == nil || (blockedRecordingIP(ip) && !g.allowPrivate) {
			return errRecordingAddrBlocked
		}
		return nil
	}}
	transport := &http.Transport{Proxy: nil, TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 30 * time.Second}
	if tlsTransport != nil {
		transport.TLSClientConfig = tlsTransport.TLSClientConfig
	}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, addr)
	}
	return &http.Client{Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= recordingImportRedirect {
			return fmt.Errorf("%w: quá %d lần", errRecordingRedirectRejected, recordingImportRedirect)
		}
		if _, err := g.check(req.URL.String(), recordingRedirectMaxLen); err != nil {
			return fmt.Errorf("%w: %v", errRecordingRedirectRejected, err)
		}
		return nil
	}}
}
