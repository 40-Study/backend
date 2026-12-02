package service

// Test Postgres thật cho bản ghi ngoài: GV thêm link vào buổi đã kết thúc (kiểm link, giới hạn mỗi buổi, lớp lưu trữ),
// ai xem được, thứ tự phần, import_error chỉ cho người quản trị. Phần sao về MinIO ở livestream_recording_import_postgres_test.go.
// MinIO được thay bằng một uploader đọc hết stream (đếm byte), nên phần giới hạn kích thước chạy đúng như thật.

import (
	"context"
	"errors"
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
	mu           sync.Mutex
	calls        int
	keys         []string
	bytes        int64
	cleanups     []string
	panicMsg     string // != "" thì PutStream panic (kiểm recover)
	cleanupPanic bool   // CleanupObject panic (kiểm panic bên trong bước ghi kết quả)
}

func (u *countingUploader) PutStream(_ context.Context, _, key string, r io.Reader, _ int64, _ string) error {
	if u.panicMsg != "" {
		panic(u.panicMsg)
	}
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

func (u *countingUploader) CleanupObject(_ context.Context, _, key string) error {
	if u.cleanupPanic {
		panic("cleanup nổ")
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.cleanups = append(u.cleanups, key)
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
	baseCtx  context.Context
	stop     context.CancelFunc
}

func newExternalRecWorld(t *testing.T, hosts string) *externalRecWorld {
	t.Helper()
	w := &externalRecWorld{recordingAccessWorld: newRecordingAccessWorld(t), uploader: &countingUploader{}}
	w.baseCtx, w.stop = context.WithCancel(context.Background())
	t.Cleanup(w.stop)
	w.repo = repository.NewLivestreamRecordingRepository(w.db)
	w.recs = NewLivestreamRecordingService(w.svc, w.repo, nil, stubPresigner{}, "videos")
	w.recs.EnableExternal(w.baseCtx, w.repo, w.uploader, RecordingExternalOptions{Hosts: hosts, MaxBytes: 1 << 20, MaxPerSession: 5})
	w.recs.external.spawn = func(f func()) { f() } // chạy đồng bộ để đọc kết quả ngay
	w.ended = w.session(model.LivestreamStatusEnded, -3*time.Hour, 100, false)
	return w
}

// useTestServer cho phép host của server HTTPS cục bộ (cổng ngẫu nhiên, địa chỉ loopback) và tin chứng chỉ của nó.
func (w *externalRecWorld) useTestServer(srv *httptest.Server) {
	u, _ := url.Parse(srv.URL)
	w.recs.external.guard = newRecordingURLGuard(u.Hostname())
	w.recs.external.guard.allowPrivate, w.recs.external.guard.allowAnyPort = true, true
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
	w := newExternalRecWorld(t, "playback.eeo.cn,10.0.0.5,127.0.0.1,198.18.0.1")
	item, err := w.add(w.teacher, "https://playback.eeo.cn/v/abc.mp4", intp(1))
	if err != nil {
		t.Fatal(err)
	}
	if item.Source != "external" || item.PlaybackURL == nil || *item.PlaybackURL != "https://playback.eeo.cn/v/abc.mp4" ||
		item.ImportStatus != "none" || item.Status != "completed" || item.Part == nil || *item.Part != 1 {
		t.Fatalf("bản ghi ngoài sai: %+v", item)
	}
	if _, err := w.add(w.teacher, "https://playback.eeo.cn:443/v/abc.mp4", nil); err != nil {
		t.Fatalf("cổng 443 tường minh phải được nhận: %v", err)
	}

	for name, link := range map[string]string{
		"http":               "http://playback.eeo.cn/v/abc.mp4",
		"host lạ":            "https://evil.example.com/v.mp4",
		"host con":           "https://x.playback.eeo.cn/v.mp4",
		"cổng khác 443":      "https://playback.eeo.cn:22/v.mp4",
		"IP private":         "https://10.0.0.5/v.mp4",
		"loopback":           "https://127.0.0.1/v.mp4",
		"dải benchmark":      "https://198.18.0.1/v.mp4",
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
	wantRecordingCode(t, err, "RECORDING_SESSION_NOT_ENDED")
}

func TestExternalRecordingPerSessionCapAndArchivedClass(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	for i := 1; i <= 5; i++ {
		if _, err := w.add(w.teacher, "https://playback.eeo.cn/v/x.mp4", intp(i)); err != nil {
			t.Fatalf("bản ghi %d: %v", i, err)
		}
	}
	_, err := w.add(w.teacher, "https://playback.eeo.cn/v/6.mp4", nil)
	wantRecordingCode(t, err, "RECORDING_LIMIT_REACHED")

	// Lớp đã lưu trữ chỉ đọc: không thêm, không sao (cùng luật với sửa/bắt đầu buổi).
	var rec model.LivestreamRecording
	if err := w.db.Where("livestream_session_id = ?", w.ended.ID).First(&rec).Error; err != nil {
		t.Fatal(err)
	}
	if err := w.db.Model(&model.Class{}).Where("id = ?", w.classID).Update("status", "archived").Error; err != nil {
		t.Fatal(err)
	}
	other := w.session(model.LivestreamStatusEnded, -5*time.Hour, 100, false)
	if _, err := w.recs.AddExternal(w.ctx, w.teacher, false, other.ID, dto.AddExternalRecordingRequest{URL: "https://playback.eeo.cn/v.mp4"}); !errors.Is(err, ErrClassArchived) {
		t.Fatalf("lớp lưu trữ: muốn ErrClassArchived, nhận %v", err)
	}
	if _, err := w.recs.StartImport(w.ctx, w.teacher, false, w.ended.ID, rec.ID); !errors.Is(err, ErrClassArchived) {
		t.Fatalf("lớp lưu trữ không được sao: %v", err)
	}
	// Vẫn xem được bản ghi của lớp lưu trữ.
	if items, err := w.recs.List(w.ctx, w.student, false, w.ended.ID); err != nil || len(items) != 5 {
		t.Fatalf("lớp lưu trữ vẫn xem được: %d, %v", len(items), err)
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

func TestImportErrorVisibleOnlyToSessionManagers(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	item, err := w.add(w.teacher, "https://playback.eeo.cn/v/1.mp4", nil)
	if err != nil {
		t.Fatal(err)
	}
	reason := importReasonTooLarge
	if err := w.db.Model(&model.LivestreamRecording{}).Where("id = ?", item.ID).
		Updates(map[string]interface{}{"import_status": "failed", "import_error": reason}).Error; err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		user uuid.UUID
		see  bool
	}{"giáo viên lớp": {w.teacher, true}, "host": {w.host, true}, "học viên": {w.student, false}, "phụ huynh liên kết": {w.linkedParent, false}} {
		items, err := w.recs.List(w.ctx, c.user, false, w.ended.ID)
		if err != nil || len(items) != 1 || items[0].ImportStatus != "failed" {
			t.Fatalf("%s: %+v, %v", name, items, err)
		}
		got := items[0].ImportError != nil && *items[0].ImportError == reason
		if got != c.see || (!c.see && items[0].ImportError != nil) {
			t.Errorf("%s: thấy import_error = %v, muốn %v", name, items[0].ImportError, c.see)
		}
	}
	// Admin (không thuộc lớp) cũng thấy.
	if items, err := w.recs.List(w.ctx, w.other, true, w.ended.ID); err != nil || items[0].ImportError == nil {
		t.Fatalf("admin phải thấy import_error: %+v, %v", items, err)
	}
}

func TestRecordingURLGuardRules(t *testing.T) {
	for _, ip := range []string{"0.1.2.3", "100.64.0.1", "192.0.0.8", "198.19.255.1", "240.0.0.1", "64:ff9b::a00:1",
		"2002:a00:1::1", "::ffff:127.0.0.1", "169.254.169.254", "fd00:ec2::254", "::1"} {
		if !blockedRecordingIP(netIP(t, ip)) {
			t.Errorf("%s phải bị chặn", ip)
		}
	}
	for _, ip := range []string{"8.8.8.8", "2606:4700::1111", "47.246.1.1"} {
		if blockedRecordingIP(netIP(t, ip)) {
			t.Errorf("%s là địa chỉ công khai, không được chặn", ip)
		}
	}
	g := newRecordingURLGuard("cdn.example.com")
	long := "https://cdn.example.com/v.mp4?sig=" + strings.Repeat("a", 3000)
	if _, err := g.check(long, recordingURLMaxLen); err == nil {
		t.Error("link GV nhập dài quá 1000 ký tự phải bị từ chối")
	}
	if _, err := g.check(long, recordingRedirectMaxLen); err != nil {
		t.Errorf("đích chuyển hướng ký sẵn dài phải được nhận: %v", err)
	}
	if got := clipRunes(strings.Repeat("ệ", 300), 200); len([]rune(got)) != 200 || !strings.HasPrefix(got, "ệ") {
		t.Errorf("cắt theo ký tự sai: %d ký tự", len([]rune(got)))
	}
}

func TestExternalRecordingPartStartTimesFollowPartOrder(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	var base time.Time
	if err := w.db.Model(&model.LivestreamSession{}).Select("scheduled_at").Where("id = ?", w.ended.ID).Scan(&base).Error; err != nil {
		t.Fatal(err)
	}
	add := func(part int, dur *int) time.Time {
		t.Helper()
		item, err := w.recs.AddExternal(w.ctx, w.teacher, false, w.ended.ID,
			dto.AddExternalRecordingRequest{URL: "https://playback.eeo.cn/v.mp4", Part: intp(part), DurationSeconds: dur})
		if err != nil {
			t.Fatal(err)
		}
		return item.StartedAt
	}
	p1 := add(1, intp(300))
	p2 := add(2, nil)
	p3 := add(3, intp(60))
	if !p1.Equal(base.UTC()) {
		t.Fatalf("phần 1 bắt đầu ở giờ buổi học: %v, muốn %v", p1, base)
	}
	if want := base.Add(300 * time.Second); !p2.Equal(want.UTC()) {
		t.Fatalf("phần 2 = giờ buổi + thời lượng phần 1: %v, muốn %v", p2, want)
	}
	if want := base.Add(300*time.Second + time.Minute); !p3.Equal(want.UTC()) {
		t.Fatalf("phần 3 = + phần 1 (300 s) + phần 2 không rõ thời lượng (1 phút): %v, muốn %v", p3, want)
	}
}

func TestCanManageRecordingsFollowsWriteRule(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	for name, c := range map[string]struct {
		user  uuid.UUID
		admin bool
		want  bool
	}{
		"giáo viên lớp": {w.teacher, false, true}, "host": {w.host, false, true}, "instructor khoá": {w.instructor, false, true},
		"admin": {w.other, true, true}, "học viên": {w.student, false, false}, "phụ huynh liên kết": {w.linkedParent, false, false},
	} {
		if got := w.recs.CanManage(w.ctx, c.user, c.admin, w.ended.ID); got != c.want {
			t.Errorf("%s: can_manage = %v, muốn %v", name, got, c.want)
		}
	}
	if err := w.db.Model(&model.Class{}).Where("id = ?", w.classID).Update("status", "archived").Error; err != nil {
		t.Fatal(err)
	}
	if w.recs.CanManage(w.ctx, w.teacher, false, w.ended.ID) {
		t.Fatal("lớp lưu trữ: can_manage phải false (cùng luật thêm / lưu / xoá)")
	}
}
