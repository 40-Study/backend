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
	recordingURLMaxLen      = 1000
	recordingImportRedirect = 5
)

// errRecordingAddrBlocked: kết nối tới địa chỉ nội bộ bị chặn (chống SSRF khi sao bản ghi về MinIO).
var errRecordingAddrBlocked = errors.New("địa chỉ nội bộ không được phép")

// cgnatRange: 100.64.0.0/10 (shared address space), không phải địa chỉ Internet công khai.
var cgnatRange = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// blockedRecordingIP: loopback, private, link-local, multicast, unspecified, CGNAT.
func blockedRecordingIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || cgnatRange.Contains(ip)
}

// recordingURLGuard: luật link bản ghi ngoài, dùng chung cho lúc GV thêm link, lúc tải về và cho MỌI bước chuyển hướng.
// allowPrivate chỉ bật trong test (server HTTP cục bộ).
type recordingURLGuard struct {
	hosts        map[string]bool
	allowPrivate bool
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

// check: https, không có user:pass, host nằm trong danh sách cho phép (khớp đúng tên), không phải IP nội bộ.
func (g *recordingURLGuard) check(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > recordingURLMaxLen {
		return nil, recordingURLInvalid(fmt.Sprintf("Link bản ghi phải có từ 1 đến %d ký tự.", recordingURLMaxLen))
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, recordingURLInvalid("Link bản ghi không hợp lệ.")
	}
	if u.Scheme != "https" {
		return nil, recordingURLInvalid("Link bản ghi phải dùng https.")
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
			return errors.New("quá nhiều lần chuyển hướng")
		}
		if _, err := g.check(req.URL.String()); err != nil {
			return fmt.Errorf("chuyển hướng tới link không được phép: %w", err)
		}
		return nil
	}}
}
