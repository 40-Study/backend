package service

// Test Postgres thật cho bản ghi ngoài: GV thêm link vào buổi đã kết thúc (kiểm link), ai xem được, thứ tự phần, và sao
// link về MinIO ở nền qua một server HTTPS cục bộ (danh sách host được phép và cờ địa chỉ nội bộ đổi riêng cho test).
// MinIO được thay bằng một uploader đọc hết stream (đếm byte), nên phần giới hạn kích thước chạy đúng như thật.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type countingUploader struct {
	mu    sync.Mutex
	calls int
	keys  []string
	bytes int64
}

func (u *countingUploader) PutStream(_ context.Context, _, key string, r io.Reader, _ int64, _ string) error {
	n, err := io.Copy(io.Discard, r)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.calls++
	u.bytes = n
	if err != nil {
		return err
	}
	u.keys = append(u.keys, key)
	return nil
}

type stubPresigner struct{}

func (stubPresigner) GetPresignedDownloadURL(_ context.Context, bucket, key string, _ time.Duration) (string, error) {
	return "https://minio.test/" + bucket + "/" + key + "?X-Amz-Signature=x", nil
}

type externalRecWorld struct {
	*recordingAccessWorld
	recs     *LivestreamRecordingService
	repo     *repository.LivestreamRecordingRepository
	uploader *countingUploader
	ended    model.LivestreamSession
}

func newExternalRecWorld(t *testing.T, hosts string) *externalRecWorld {
	t.Helper()
	w := &externalRecWorld{recordingAccessWorld: newRecordingAccessWorld(t), uploader: &countingUploader{}}
	w.repo = repository.NewLivestreamRecordingRepository(w.db)
	w.recs = NewLivestreamRecordingService(w.svc, w.repo, nil, stubPresigner{}, "videos")
	w.recs.EnableExternal(w.repo, w.uploader, hosts, 1<<20)
	w.recs.external.spawn = func(f func()) { f() } // chạy đồng bộ để đọc kết quả ngay
	w.ended = w.session(model.LivestreamStatusEnded, -3*time.Hour, 100, false)
	return w
}

// useTestServer cho phép host của server HTTPS cục bộ và tin chứng chỉ của nó.
func (w *externalRecWorld) useTestServer(srv *httptest.Server, extraHosts ...string) {
	u, _ := url.Parse(srv.URL)
	w.recs.external.guard = newRecordingURLGuard(strings.Join(append([]string{u.Hostname()}, extraHosts...), ","))
	w.recs.external.guard.allowPrivate = true
	w.recs.external.client = w.recs.external.guard.httpClient(srv.Client().Transport.(*http.Transport))
}

func (w *externalRecWorld) add(user uuid.UUID, link string, part *int) (*dto.RecordingItemResponse, error) {
	return w.recs.AddExternal(w.ctx, user, false, w.ended.ID, dto.AddExternalRecordingRequest{URL: link, Part: part})
}

func (w *externalRecWorld) row(id uuid.UUID) model.LivestreamRecording {
	w.t.Helper()
	var rec model.LivestreamRecording
	if err := w.db.First(&rec, "id = ?", id).Error; err != nil {
		w.t.Fatal(err)
	}
	return rec
}

func wantRecordingCode(t *testing.T, err error, code string) {
	t.Helper()
	var known *apperr.KnownError
	if !errors.As(err, &known) || known.Code != code {
		t.Fatalf("muốn lỗi %s, nhận %v", code, err)
	}
}

func TestExternalRecordingAddValidation(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn,10.0.0.5,127.0.0.1")
	item, err := w.add(w.teacher, "https://playback.eeo.cn/v/abc.mp4", intp(1))
	if err != nil {
		t.Fatal(err)
	}
	if item.Source != "external" || item.PlaybackURL == nil || *item.PlaybackURL != "https://playback.eeo.cn/v/abc.mp4" ||
		item.ImportStatus != "none" || item.Status != "completed" || item.Part == nil || *item.Part != 1 {
		t.Fatalf("bản ghi ngoài sai: %+v", item)
	}

	for name, link := range map[string]string{
		"http":               "http://playback.eeo.cn/v/abc.mp4",
		"host lạ":            "https://evil.example.com/v.mp4",
		"host con":           "https://x.playback.eeo.cn/v.mp4",
		"IP private":         "https://10.0.0.5/v.mp4",
		"loopback":           "https://127.0.0.1/v.mp4",
		"có user:pass":       "https://u:p@playback.eeo.cn/v.mp4",
		"rỗng":               "",
		"dài quá 1000 ký tự": "https://playback.eeo.cn/" + strings.Repeat("a", 1000),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := w.add(w.teacher, link, nil)
			wantRecordingCode(t, err, "RECORDING_URL_INVALID")
		})
	}
	_, err = w.add(w.teacher, "https://playback.eeo.cn/v.mp4", intp(0))
	wantRecordingCode(t, err, "ERR_VALIDATION")

	if _, err := w.add(w.student, "https://playback.eeo.cn/v.mp4", nil); !IsForbiddenErr(err) {
		t.Fatalf("học viên không được thêm bản ghi: %v", err)
	}
	// Người không xem được lớp nhận 404 (không lộ lớp), như mọi route quản trị phiên.
	if _, err := w.add(w.linkedParent, "https://playback.eeo.cn/v.mp4", nil); !errors.Is(err, ErrClassNotFound) {
		t.Fatalf("phụ huynh không được thêm bản ghi: %v", err)
	}
	live := w.session(model.LivestreamStatusLive, -10*time.Minute, 100, false)
	_, err = w.recs.AddExternal(w.ctx, w.teacher, false, live.ID, dto.AddExternalRecordingRequest{URL: "https://playback.eeo.cn/v.mp4"})
	if !errors.Is(err, ErrLivestreamStateConflict) {
		t.Fatalf("buổi đang live: muốn 409, nhận %v", err)
	}
}

func TestExternalRecordingAccessMatrixAndPartOrder(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	p2, err := w.add(w.teacher, "https://playback.eeo.cn/v/2.mp4", intp(2))
	if err != nil {
		t.Fatal(err)
	}
	p1, err := w.add(w.host, "https://playback.eeo.cn/v/1.mp4", intp(1))
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		user uuid.UUID
		ok   bool
	}{
		"học viên lớp": {w.student, true}, "giáo viên lớp": {w.teacher, true}, "phụ huynh liên kết": {w.linkedParent, true},
		"học viên ngoài": {w.other, false}, "phụ huynh không liên kết": {w.unlinkedParent, false}, "liên kết đã huỷ": {w.revoked, false},
	} {
		items, err := w.recs.List(w.ctx, c.user, false, w.ended.ID)
		if !c.ok {
			if !errors.Is(err, ErrNotSessionMember) {
				t.Errorf("%s: muốn 403, nhận %v", name, err)
			}
			continue
		}
		if err != nil || len(items) != 2 || items[0].ID != p1.ID || items[1].ID != p2.ID || items[0].PlaybackURL == nil {
			t.Errorf("%s: muốn phần 1 rồi phần 2 có playback_url, nhận %+v, %v", name, items, err)
		}
	}
}

// mp4Server: /file trả size byte (chunked=true thì không có Content-Length); /start chuyển hướng tới /file;
// /away chuyển hướng tới host không được phép; /missing trả 404.
func mp4Server(t *testing.T, size int, chunked bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			http.Redirect(rw, r, "/file", http.StatusFound)
		case "/away":
			http.Redirect(rw, r, "https://evil.example.com/file", http.StatusFound)
		case "/file":
			rw.Header().Set("Content-Type", "video/mp4")
			if !chunked {
				rw.Header().Set("Content-Length", fmt.Sprint(size))
			}
			chunk := make([]byte, 32<<10)
			for left := size; left > 0; left -= len(chunk) {
				if left < len(chunk) {
					chunk = chunk[:left]
				}
				if _, err := rw.Write(chunk); err != nil {
					return
				}
				if f, ok := rw.(http.Flusher); ok && chunked {
					f.Flush()
				}
			}
		default:
			http.NotFound(rw, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (w *externalRecWorld) addFrom(srv *httptest.Server, path string) uuid.UUID {
	w.t.Helper()
	item, err := w.add(w.teacher, srv.URL+path, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	return item.ID
}

func TestExternalRecordingImportSuccessIsIdempotent(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	srv := mp4Server(t, 300<<10, false)
	w.useTestServer(srv)
	id := w.addFrom(srv, "/start") // chuyển hướng trong cùng host được phép

	if _, err := w.recs.StartImport(w.ctx, w.student, false, w.ended.ID, id); !IsForbiddenErr(err) {
		t.Fatalf("học viên không được sao bản ghi: %v", err)
	}
	res, err := w.recs.StartImport(w.ctx, w.teacher, false, w.ended.ID, id)
	if err != nil || res.ImportStatus != "pending" {
		t.Fatalf("muốn pending, nhận %+v, %v", res, err)
	}
	rec := w.row(id)
	wantKey := fmt.Sprintf("recordings/%s/%s.mp4", w.ended.ID, id)
	if rec.ImportStatus != model.RecordingImportDone || rec.FileKey != wantKey || rec.SourceURL == nil || rec.ImportError != nil {
		t.Fatalf("sao xong phải có file_key, giữ source_url: %+v", rec)
	}
	if w.uploader.bytes != 300<<10 {
		t.Fatalf("uploader nhận %d byte, muốn %d", w.uploader.bytes, 300<<10)
	}
	items, err := w.recs.List(w.ctx, w.linkedParent, false, w.ended.ID)
	if err != nil || len(items) != 1 || items[0].Source != "hosted" || items[0].ImportStatus != "done" ||
		items[0].PlaybackURL == nil || !strings.Contains(*items[0].PlaybackURL, "minio.test") {
		t.Fatalf("sau khi sao phải phát từ MinIO: %+v, %v", items, err)
	}
	again, err := w.recs.StartImport(w.ctx, w.teacher, false, w.ended.ID, id)
	if err != nil || again.ImportStatus != "done" || w.uploader.calls != 1 {
		t.Fatalf("gọi lại khi đã xong không được sao lần nữa: %+v, %v, calls=%d", again, err, w.uploader.calls)
	}
}

func TestExternalRecordingImportRunsOnceWhilePending(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	srv := mp4Server(t, 1024, false)
	w.useTestServer(srv)
	id := w.addFrom(srv, "/file")
	var queued []func()
	w.recs.external.spawn = func(f func()) { queued = append(queued, f) } // job chưa chạy: bản ghi còn pending
	for i := 0; i < 3; i++ {
		res, err := w.recs.StartImport(w.ctx, w.teacher, false, w.ended.ID, id)
		if err != nil || res.ImportStatus != "pending" {
			t.Fatalf("lần %d: %+v, %v", i, res, err)
		}
	}
	if len(queued) != 1 {
		t.Fatalf("đang pending chỉ được mở một job, có %d", len(queued))
	}
	queued[0]()
	if rec := w.row(id); rec.ImportStatus != model.RecordingImportDone {
		t.Fatalf("job chạy xong phải done: %+v", rec)
	}
}

func TestExternalRecordingImportSizeCap(t *testing.T) {
	for name, chunked := range map[string]bool{"có Content-Length": false, "chunked": true} {
		t.Run(name, func(t *testing.T) {
			w := newExternalRecWorld(t, "playback.eeo.cn")
			srv := mp4Server(t, 3<<20, chunked) // 3 MiB > giới hạn 1 MiB
			w.useTestServer(srv)
			id := w.addFrom(srv, "/file")
			if _, err := w.recs.StartImport(w.ctx, w.teacher, false, w.ended.ID, id); err != nil {
				t.Fatal(err)
			}
			rec := w.row(id)
			if rec.ImportStatus != model.RecordingImportFailed || rec.FileKey != "" || rec.ImportError == nil ||
				!strings.Contains(*rec.ImportError, "vượt giới hạn") {
				t.Fatalf("vượt giới hạn phải failed, không có file_key: %+v", rec)
			}
			if w.uploader.bytes > 1<<20 {
				t.Fatalf("uploader đọc %d byte, vượt giới hạn", w.uploader.bytes)
			}
		})
	}
}

func TestExternalRecordingImportFailuresAndRetry(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	srv := mp4Server(t, 2048, false)
	w.useTestServer(srv)

	for path, want := range map[string]string{"/missing": "HTTP 404"} {
		id := w.addFrom(srv, path)
		if _, err := w.recs.StartImport(w.ctx, w.teacher, false, w.ended.ID, id); err != nil {
			t.Fatal(err)
		}
		rec := w.row(id)
		if rec.ImportStatus != model.RecordingImportFailed || rec.ImportError == nil || !strings.Contains(*rec.ImportError, want) {
			t.Fatalf("%s: muốn failed chứa %q, nhận %+v", path, want, rec)
		}
		// Chạy lại được sau failed: đổi link gốc sang file có thật rồi sao lại.
		if err := w.db.Model(&model.LivestreamRecording{}).Where("id = ?", id).Update("source_url", srv.URL+"/file").Error; err != nil {
			t.Fatal(err)
		}
		if _, err := w.recs.StartImport(w.ctx, w.teacher, false, w.ended.ID, id); err != nil {
			t.Fatal(err)
		}
		if rec := w.row(id); rec.ImportStatus != model.RecordingImportDone || rec.ImportError != nil {
			t.Fatalf("chạy lại sau failed phải done: %+v", rec)
		}
	}

	// Chuyển hướng ra host KHÔNG được phép: dừng, failed.
	id := w.addFrom(srv, "/away")
	if _, err := w.recs.StartImport(w.ctx, w.teacher, false, w.ended.ID, id); err != nil {
		t.Fatal(err)
	}
	if rec := w.row(id); rec.ImportStatus != model.RecordingImportFailed || !strings.Contains(*rec.ImportError, "chuyển hướng") {
		t.Fatalf("chuyển hướng ra host lạ phải failed: %+v", rec)
	}
}

func TestExternalRecordingImportBlocksPrivateAddressAfterDNS(t *testing.T) {
	// "localhost" là tên host (qua được kiểm link) nhưng phân giải về 127.0.0.1: dialer phải chặn.
	w := newExternalRecWorld(t, "localhost")
	srv := mp4Server(t, 1024, false)
	u, _ := url.Parse(srv.URL)
	w.recs.external.client = w.recs.external.guard.httpClient(srv.Client().Transport.(*http.Transport))
	id := w.addFrom(&httptest.Server{URL: "https://localhost:" + u.Port()}, "/file")
	if _, err := w.recs.StartImport(w.ctx, w.teacher, false, w.ended.ID, id); err != nil {
		t.Fatal(err)
	}
	if rec := w.row(id); rec.ImportStatus != model.RecordingImportFailed || !strings.Contains(*rec.ImportError, "nội bộ") {
		t.Fatalf("địa chỉ nội bộ phải bị chặn khi kết nối: %+v", rec)
	}
	if w.uploader.calls != 0 {
		t.Fatal("không được ghi gì vào MinIO")
	}
}
