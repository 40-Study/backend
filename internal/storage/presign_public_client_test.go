package storage

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"study.com/v1/internal/config"
)

const (
	testAccessKey = "test-access"
	testSecretKey = "test-secret-key"
)

func hmacSHA256(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

// verifyPresignedV4 tính lại chữ ký SigV4 của request presigned như MinIO làm: host lấy từ chính request nhận được.
// Độc lập với minio-go nên bắt được lỗi ký một host rồi gửi tới host khác.
func verifyPresignedV4(r *http.Request) bool {
	q := r.URL.Query()
	got := q.Get("X-Amz-Signature")
	cred := strings.Split(q.Get("X-Amz-Credential"), "/")
	if got == "" || len(cred) != 5 || cred[0] != testAccessKey || q.Get("X-Amz-SignedHeaders") != "host" {
		return false
	}
	date, region := cred[1], cred[2]
	q.Del("X-Amz-Signature")
	canonical := strings.Join([]string{
		r.Method,
		r.URL.EscapedPath(),
		strings.ReplaceAll(q.Encode(), "+", "%20"),
		"host:" + r.Host + "\n",
		"host",
		"UNSIGNED-PAYLOAD",
	}, "\n")
	sum := sha256.Sum256([]byte(canonical))
	stringToSign := "AWS4-HMAC-SHA256\n" + q.Get("X-Amz-Date") + "\n" + strings.Join(cred[1:], "/") + "\n" + hex.EncodeToString(sum[:])
	key := hmacSHA256([]byte("AWS4"+testSecretKey), date)
	for _, part := range []string{region, "s3", "aws4_request"} {
		key = hmacSHA256(key, part)
	}
	return hex.EncodeToString(hmacSHA256(key, stringToSign)) == got
}

// newVerifyingServer: MinIO giả ở "host công khai"; trả 200 khi chữ ký khớp host nhận được, 403 nếu không.
func newVerifyingServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !verifyPresignedV4(r) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("SignatureDoesNotMatch"))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func do(t *testing.T, method, rawURL string) int {
	t.Helper()
	req, err := http.NewRequest(method, rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

// unreachableInternalCfg: endpoint nội bộ không ai lắng nghe; ký URL công khai không được chạm tới nó.
func unreachableInternalCfg(public string) config.Config {
	return config.Config{
		MinioHost: "127.0.0.1", MinioPort: "1",
		MinioAccessKey: testAccessKey, MinioSecretKey: testSecretKey,
		MinioPublicEndpoint: public,
	}
}

func TestPresignedDownload_KyVoiHostCongKhai_ChuKyHopLe(t *testing.T) {
	pub := newVerifyingServer(t)
	cfg := unreachableInternalCfg(pub.URL + "/")
	m, err := NewMinioClient(&cfg)
	if err != nil {
		t.Fatal(err)
	}

	got, err := m.GetPresignedDownloadURL(t.Context(), "videos", "message-attachments/a/b c.pdf", 15*time.Minute)
	if err != nil {
		t.Fatalf("ký URL không được cần mạng tới host nội bộ: %v", err)
	}
	u, err := url.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != strings.TrimPrefix(pub.URL, "http://") || u.Scheme != "http" {
		t.Fatalf("url=%s, muốn host công khai %s", got, pub.URL)
	}
	if u.Query().Get("X-Amz-SignedHeaders") != "host" || !strings.Contains(u.Query().Get("X-Amz-Credential"), "/us-east-1/s3/") {
		t.Fatalf("url=%s, muốn SignedHeaders=host và region mặc định us-east-1", got)
	}
	if status := do(t, http.MethodGet, got); status != http.StatusOK {
		t.Fatalf("máy chủ ở host công khai từ chối chữ ký: status=%d url=%s", status, got)
	}
}

// Tên file người dùng đặt (tiếng Việt, ký tự đặc biệt) phải qua chữ ký đúng.
func TestPresignedDownload_KeyCoKyTuDacBiet_ChuKyHopLe(t *testing.T) {
	pub := newVerifyingServer(t)
	cfg := unreachableInternalCfg(pub.URL)
	m, err := NewMinioClient(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"message-attachments/a/tài liệu (1)+x.pdf", "a/b'c!d*e,f;g@h$i&j.pdf"} {
		got, err := m.GetPresignedDownloadURL(t.Context(), "videos", key, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if status := do(t, http.MethodGet, got); status != http.StatusOK {
			t.Errorf("key=%q: status=%d url=%s", key, status, got)
		}
	}
}

func TestPresignedUploadPart_KyVoiHostCongKhai_ChuKyHopLe(t *testing.T) {
	pub := newVerifyingServer(t)
	cfg := unreachableInternalCfg(pub.URL)
	m, err := NewMinioClient(&cfg)
	if err != nil {
		t.Fatal(err)
	}

	got, err := m.GetPresignedUploadURL(t.Context(), "videos", "videos/course/x/bai1.mp4", "upload-id-1", 3)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(got)
	if u.Host != strings.TrimPrefix(pub.URL, "http://") || u.Query().Get("uploadId") != "upload-id-1" || u.Query().Get("partNumber") != "3" {
		t.Fatalf("url=%s", got)
	}
	if status := do(t, http.MethodPut, got); status != http.StatusOK {
		t.Fatalf("máy chủ ở host công khai từ chối chữ ký part: status=%d", status)
	}
	urls, err := m.GetMultiplePresignedUploadURLs(t.Context(), "videos", "videos/course/x/bai1.mp4", "upload-id-1", 2)
	if err != nil || len(urls) != 2 || do(t, http.MethodPut, urls[1]) != http.StatusOK {
		t.Fatalf("GetMultiplePresignedUploadURLs: urls=%v err=%v", urls, err)
	}
}

func TestPresignedURL_DungMinioRegionTuCauHinh(t *testing.T) {
	pub := newVerifyingServer(t)
	cfg := unreachableInternalCfg(pub.URL)
	cfg.MinioRegion = "ap-southeast-1"
	m, err := NewMinioClient(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.GetPresignedDownloadURL(t.Context(), "videos", "a.pdf", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "%2Fap-southeast-1%2Fs3%2F") {
		t.Fatalf("url=%s, muốn region ap-southeast-1 trong credential scope", got)
	}
	if status := do(t, http.MethodGet, got); status != http.StatusOK {
		t.Fatalf("status=%d", status)
	}
}

// MINIO_PUBLIC_ENDPOINT có path: URL ký sẵn chỉ gồm scheme+host (chữ ký không sống sót qua việc đổi path), vẫn hợp lệ.
func TestPresignedURL_PublicEndpointCoPath_KyChoGocCuaHost(t *testing.T) {
	pub := newVerifyingServer(t)
	cfg := unreachableInternalCfg(pub.URL + "/x/minio")
	m, err := NewMinioClient(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.GetPresignedDownloadURL(t.Context(), "videos", "a.pdf", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, pub.URL+"/videos/a.pdf?") {
		t.Fatalf("url=%s, muốn path bắt đầu ở gốc host", got)
	}
	if status := do(t, http.MethodGet, got); status != http.StatusOK {
		t.Fatalf("status=%d", status)
	}
	// URL không chữ ký vẫn giữ path như trước.
	if obj := PublicObjectURL(&cfg, "videos", "a.pdf"); !strings.HasPrefix(obj, pub.URL+"/x/minio/videos/a.pdf") {
		t.Fatalf("PublicObjectURL=%s", obj)
	}
}

// Chứng minh bộ kiểm chữ ký có tác dụng: ký bằng host nội bộ rồi đổi host (cách làm cũ) bị từ chối.
func TestPresignedURL_DoiHostSauKhiKy_BiTuChoi(t *testing.T) {
	internalSrv := httptest.NewServer(newFakeS3())
	defer internalSrv.Close()
	pub := newVerifyingServer(t)

	m := newClientFor(t, internalSrv, config.Config{}) // không có public endpoint: ký bằng host nội bộ
	got, err := m.GetPresignedDownloadURL(t.Context(), "videos", "a.pdf", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	rewritten := strings.Replace(got, internalSrv.URL, pub.URL, 1)
	if rewritten == got {
		t.Fatalf("url=%s không chứa host nội bộ %s", got, internalSrv.URL)
	}
	if status := do(t, http.MethodGet, rewritten); status != http.StatusForbidden {
		t.Fatalf("URL bị đổi host sau khi ký phải bị từ chối, status=%d", status)
	}
}

// Endpoint công khai sai định dạng không được làm sập khởi động: cảnh báo rồi ký bằng host nội bộ như trước.
func TestNewMinioClient_PublicEndpointKhongHopLe_KyBangHostNoiBo(t *testing.T) {
	internalSrv := httptest.NewServer(newFakeS3())
	defer internalSrv.Close()
	for _, bad := range []string{"localhost:9000", "ftp://cdn.example.com", "http://", "cdn.example.com"} {
		m := newClientFor(t, internalSrv, config.Config{MinioPublicEndpoint: bad})
		if m.presignClient != nil {
			t.Errorf("MINIO_PUBLIC_ENDPOINT=%q: không được dựng client công khai", bad)
		}
		got, err := m.GetPresignedDownloadURL(t.Context(), "videos", "a.pdf", time.Minute)
		if err != nil {
			t.Errorf("MINIO_PUBLIC_ENDPOINT=%q: %v", bad, err)
			continue
		}
		if !strings.HasPrefix(got, internalSrv.URL+"/videos/a.pdf?") {
			t.Errorf("MINIO_PUBLIC_ENDPOINT=%q: url=%s, muốn ký theo host nội bộ %s", bad, got, internalSrv.URL)
		}
	}
}
