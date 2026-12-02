package service

// Test Postgres thật cho việc sao link ngoài về MinIO qua một server HTTPS cục bộ (danh sách host, cờ địa chỉ nội bộ
// và cổng đổi riêng cho test): thành công, chỉ nhận video, idempotent, semaphore, giới hạn kích thước, lỗi, panic,
// máy chủ dừng, lần sao dở quá hạn, chặn địa chỉ nội bộ sau DNS.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

func netIP(t *testing.T, s string) net.IP {
	t.Helper()
	ip := net.ParseIP(s)
	if ip == nil {
		t.Fatalf("IP sai: %s", s)
	}
	return ip
}

// mp4Bytes: size byte bắt đầu bằng hộp ftyp của MP4.
func mp4Bytes(size int) []byte {
	b := make([]byte, size)
	copy(b, []byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'})
	return b
}

// mp4Server: /file trả size byte MP4 (chunked=true thì không có Content-Length); /start chuyển hướng tới /file;
// /away chuyển hướng tới host không được phép; /missing trả 404; /page trả HTML 200; /fake trả video/mp4 không có ftyp;
// /slow gửi một ít rồi treo tới khi request bị huỷ.
func mp4Server(t *testing.T, size int, chunked bool) *httptest.Server {
	t.Helper()
	body := mp4Bytes(size)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			http.Redirect(rw, r, "/file", http.StatusFound)
		case "/away":
			http.Redirect(rw, r, "https://evil.example.com/file", http.StatusFound)
		case "/page":
			rw.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = rw.Write([]byte("<html><body>Đăng nhập để xem</body></html>"))
		case "/fake":
			rw.Header().Set("Content-Type", "video/mp4")
			_, _ = rw.Write([]byte("<html>not a video at all</html>"))
		case "/slow":
			rw.Header().Set("Content-Type", "video/mp4")
			_, _ = rw.Write(mp4Bytes(4096))
			rw.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/file":
			rw.Header().Set("Content-Type", "video/mp4")
			if !chunked {
				rw.Header().Set("Content-Length", fmt.Sprint(size))
			}
			for off := 0; off < size; off += 32 << 10 {
				end := off + 32<<10
				if end > size {
					end = size
				}
				if _, err := rw.Write(body[off:end]); err != nil {
					return
				}
				if chunked {
					rw.(http.Flusher).Flush()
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

func (w *externalRecWorld) importNow(id uuid.UUID) {
	w.t.Helper()
	if _, err := w.recs.StartImport(w.ctx, w.teacher, false, w.ended.ID, id); err != nil {
		w.t.Fatal(err)
	}
}

func (w *externalRecWorld) wantFailed(id uuid.UUID, reason string) model.LivestreamRecording {
	w.t.Helper()
	rec := w.row(id)
	if rec.ImportStatus != model.RecordingImportFailed || rec.FileKey != "" || rec.ImportError == nil || *rec.ImportError != reason {
		w.t.Fatalf("muốn failed với lý do %q, file_key rỗng; nhận status=%s file_key=%q error=%v", reason, rec.ImportStatus, rec.FileKey, rec.ImportError)
	}
	return rec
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
	if w.uploader.bytes != 300<<10 || len(w.uploader.cleanups) != 0 {
		t.Fatalf("uploader nhận %d byte (muốn %d), dọn %v", w.uploader.bytes, 300<<10, w.uploader.cleanups)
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

func TestExternalRecordingImportRejectsNonVideo(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	srv := mp4Server(t, 1024, false)
	w.useTestServer(srv)
	for _, path := range []string{"/page", "/fake"} {
		id := w.addFrom(srv, path)
		w.importNow(id)
		w.wantFailed(id, importReasonNotVideo)
		// Link gốc vẫn là thứ được phát.
		items, err := w.recs.List(w.ctx, w.student, false, w.ended.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if it.ID == id && (it.Source != "external" || it.PlaybackURL == nil || *it.PlaybackURL != srv.URL+path) {
				t.Fatalf("%s: link gốc phải được giữ để phát: %+v", path, it)
			}
		}
	}
	if w.uploader.calls != 0 {
		t.Fatal("không phải video thì không được ghi gì vào MinIO")
	}
}

func TestExternalRecordingImportRunsOnceAndRespectsConcurrency(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	srv := mp4Server(t, 1024, false)
	w.useTestServer(srv)
	a, b, c := w.addFrom(srv, "/file"), w.addFrom(srv, "/file"), w.addFrom(srv, "/file")
	var queued []func()
	w.recs.external.spawn = func(f func()) { queued = append(queued, f) } // job chưa chạy: bản ghi còn pending
	for i := 0; i < 3; i++ {
		res, err := w.recs.StartImport(w.ctx, w.teacher, false, w.ended.ID, a)
		if err != nil || res.ImportStatus != "pending" {
			t.Fatalf("lần %d: %+v, %v", i, res, err)
		}
	}
	if len(queued) != 1 {
		t.Fatalf("đang pending chỉ được mở một job, có %d", len(queued))
	}
	w.importNow(b) // chỗ thứ 2 (mặc định 2 chỗ)
	_, err := w.recs.StartImport(w.ctx, w.teacher, false, w.ended.ID, c)
	wantRecordingCode(t, err, "RECORDING_IMPORT_BUSY")
	if rec := w.row(c); rec.ImportStatus != model.RecordingImportNone {
		t.Fatalf("hết chỗ thì không được đổi trạng thái bản ghi: %s", rec.ImportStatus)
	}
	queued[0]() // job xong nhả chỗ
	w.importNow(c)
	if len(queued) != 3 {
		t.Fatalf("sau khi nhả chỗ phải nhận job mới, có %d", len(queued))
	}
	for _, f := range queued[1:] {
		f()
	}
	for _, id := range []uuid.UUID{a, b, c} {
		if rec := w.row(id); rec.ImportStatus != model.RecordingImportDone {
			t.Fatalf("job %s phải done: %s", id, rec.ImportStatus)
		}
	}
}

func TestExternalRecordingImportSizeCap(t *testing.T) {
	for name, chunked := range map[string]bool{"có Content-Length": false, "chunked": true} {
		t.Run(name, func(t *testing.T) {
			w := newExternalRecWorld(t, "playback.eeo.cn")
			srv := mp4Server(t, 3<<20, chunked) // 3 MiB > giới hạn 1 MiB
			w.useTestServer(srv)
			id := w.addFrom(srv, "/file")
			w.importNow(id)
			w.wantFailed(id, importReasonTooLarge)
			if w.uploader.bytes > 1<<20 {
				t.Fatalf("uploader đọc %d byte, vượt giới hạn", w.uploader.bytes)
			}
			if chunked && len(w.uploader.cleanups) != 1 {
				t.Fatalf("đã bắt đầu ghi thì phải dọn object dở: %v", w.uploader.cleanups)
			}
		})
	}
}

func TestExternalRecordingImportFailuresAndRetry(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	srv := mp4Server(t, 2048, false)
	w.useTestServer(srv)

	id := w.addFrom(srv, "/missing")
	w.importNow(id)
	w.wantFailed(id, "Link không truy cập được (HTTP 404)")
	// Chạy lại được sau failed: đổi link gốc sang file có thật rồi sao lại.
	if err := w.db.Model(&model.LivestreamRecording{}).Where("id = ?", id).Update("source_url", srv.URL+"/file").Error; err != nil {
		t.Fatal(err)
	}
	w.importNow(id)
	if rec := w.row(id); rec.ImportStatus != model.RecordingImportDone || rec.ImportError != nil {
		t.Fatalf("chạy lại sau failed phải done: %+v", rec)
	}

	away := w.addFrom(srv, "/away") // chuyển hướng ra host KHÔNG được phép
	w.importNow(away)
	w.wantFailed(away, importReasonHostDenied)
}

func TestExternalRecordingImportPanicAndShutdownMarkFailed(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	srv := mp4Server(t, 2048, false)
	w.useTestServer(srv)

	w.uploader.panicMsg = "minio nổ"
	id := w.addFrom(srv, "/file")
	w.importNow(id)
	w.wantFailed(id, importReasonUnknown)
	if len(w.recs.external.slots) != 0 {
		t.Fatal("panic vẫn phải nhả chỗ chạy")
	}
	w.uploader.panicMsg = ""

	// Máy chủ dừng giữa chừng: baseCtx huỷ, job ghi failed và dọn object dở.
	slow := w.addFrom(srv, "/slow")
	w.recs.external.spawn = func(f func()) { go f() }
	w.importNow(slow)
	time.Sleep(200 * time.Millisecond)
	w.stop()
	w.recs.WaitImports(10 * time.Second)
	w.wantFailed(slow, importReasonTimedOut)
	if len(w.uploader.cleanups) == 0 {
		t.Fatal("dừng giữa chừng phải dọn object dở")
	}
}

func TestStaleImportIsMarkedFailedAndCanRetry(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	srv := mp4Server(t, 2048, false)
	w.useTestServer(srv)
	id := w.addFrom(srv, "/file")
	old := time.Now().Add(-3 * time.Hour)
	if err := w.db.Model(&model.LivestreamRecording{}).Where("id = ?", id).
		Updates(map[string]interface{}{"import_status": "pending", "import_started_at": old}).Error; err != nil {
		t.Fatal(err)
	}
	items, err := w.recs.List(w.ctx, w.teacher, false, w.ended.ID)
	if err != nil || len(items) != 1 || items[0].ImportStatus != "failed" || items[0].ImportError == nil || *items[0].ImportError != importReasonTimedOut {
		t.Fatalf("pending quá hạn phải hiện failed để chạy lại: %+v, %v", items, err)
	}
	w.importNow(id)
	if rec := w.row(id); rec.ImportStatus != model.RecordingImportDone {
		t.Fatalf("chạy lại sau lần dở phải done: %s", rec.ImportStatus)
	}

	// Quét lúc khởi động (EnableExternal) cũng xử lý mọi phiên.
	id2 := w.addFrom(srv, "/file")
	if err := w.db.Model(&model.LivestreamRecording{}).Where("id = ?", id2).
		Updates(map[string]interface{}{"import_status": "pending", "import_started_at": old}).Error; err != nil {
		t.Fatal(err)
	}
	w.recs.EnableExternal(context.Background(), w.repo, w.uploader, RecordingExternalOptions{Hosts: "playback.eeo.cn", MaxBytes: -5})
	if rec := w.row(id2); rec.ImportStatus != model.RecordingImportFailed {
		t.Fatalf("quét khởi động phải chuyển pending quá hạn sang failed: %s", rec.ImportStatus)
	}
	if w.recs.external.maxBytes != 2<<30 {
		t.Fatalf("RECORDING_IMPORT_MAX_BYTES <= 0 phải về mặc định 2 GiB, nhận %d", w.recs.external.maxBytes)
	}
}

func TestExternalRecordingImportBlocksPrivateAddressAfterDNS(t *testing.T) {
	// "localhost" là tên host (qua được kiểm link) nhưng phân giải về 127.0.0.1: dialer phải chặn.
	w := newExternalRecWorld(t, "localhost")
	srv := mp4Server(t, 1024, false)
	u, _ := url.Parse(srv.URL)
	w.recs.external.guard.allowAnyPort = true
	w.recs.external.client = w.recs.external.guard.httpClient(srv.Client().Transport.(*http.Transport))
	item, err := w.add(w.teacher, "https://localhost:"+u.Port()+"/file", nil)
	if err != nil {
		t.Fatal(err)
	}
	w.importNow(item.ID)
	w.wantFailed(item.ID, importReasonUnreachable) // lý do chung, không lộ địa chỉ
	if w.uploader.calls != 0 {
		t.Fatal("không được ghi gì vào MinIO")
	}
}
