package service

// Test Postgres thật: xoá bản ghi ngoài (quyền, chỉ bản ghi có source_url, chặn khi đang lưu, xoá file đã lưu, gỡ
// được giới hạn mỗi buổi) và các chốt an toàn khi máy chủ dừng / panic trong job lưu.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func (w *externalRecWorld) del(user uuid.UUID, id uuid.UUID) error {
	return w.recs.DeleteExternal(w.ctx, user, false, w.ended.ID, id)
}

func (w *externalRecWorld) gone(id uuid.UUID) bool {
	w.t.Helper()
	var n int64
	if err := w.db.Model(&model.LivestreamRecording{}).Where("id = ?", id).Count(&n).Error; err != nil {
		w.t.Fatal(err)
	}
	return n == 0
}

func TestDeleteExternalRecording(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	srv := mp4Server(t, 2048, false)
	w.useTestServer(srv)

	plain := w.addFrom(srv, "/file")
	if err := w.del(w.student, plain); !IsForbiddenErr(err) {
		t.Fatalf("học viên không được xoá: %v", err)
	}
	if err := w.del(w.linkedParent, plain); !errors.Is(err, ErrClassNotFound) {
		t.Fatalf("phụ huynh không được xoá: %v", err)
	}
	if err := w.del(w.teacher, plain); err != nil || !w.gone(plain) {
		t.Fatalf("GV xoá bản ghi ngoài: %v, gone=%v", err, w.gone(plain))
	}
	// Luôn dọn khoá cố định (bao ca lần lưu chạy xong giữa lúc tra cứu và lúc xoá, hoặc phần dở của lần lưu chết).
	if want := importObjectKey(w.ended.ID, plain); len(w.uploader.cleanups) != 1 || w.uploader.cleanups[0] != want {
		t.Fatalf("phải dọn khoá cố định %s, nhận %v", want, w.uploader.cleanups)
	}
	if err := w.del(w.teacher, plain); err == nil {
		t.Fatal("xoá lần hai phải 404")
	}

	imported := w.addFrom(srv, "/file")
	w.importNow(imported)
	key := w.row(imported).FileKey
	if err := w.del(w.host, imported); err != nil || !w.gone(imported) {
		t.Fatalf("host xoá bản ghi đã lưu: %v", err)
	}
	if len(w.uploader.cleanups) != 2 || w.uploader.cleanups[1] != key {
		t.Fatalf("phải xoá file đã lưu %s (một lần, khoá cố định trùng file_key), nhận %v", key, w.uploader.cleanups)
	}

	// Đang lưu: 409; lần lưu dở quá hạn thì xoá được.
	pending := w.addFrom(srv, "/file")
	if err := w.db.Model(&model.LivestreamRecording{}).Where("id = ?", pending).
		Updates(map[string]interface{}{"import_status": "pending", "import_started_at": time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	wantRecordingCode(t, w.del(w.teacher, pending), "RECORDING_IMPORT_PENDING")
	if err := w.db.Model(&model.LivestreamRecording{}).Where("id = ?", pending).
		Update("import_started_at", time.Now().Add(-3*time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if err := w.del(w.teacher, pending); err != nil {
		t.Fatalf("lần lưu dở quá hạn phải xoá được: %v", err)
	}

	// Bản ghi Egress (không có source_url) không xoá ở đây; bản ghi phiên khác: 404.
	egress := w.recording(w.ended.ID, time.Now().Add(-2*time.Hour), model.RecordingStatusCompleted)
	wantRecordingCode(t, w.del(w.teacher, egress.ID), "RECORDING_NOT_EXTERNAL")
	other := w.session(model.LivestreamStatusEnded, -6*time.Hour, 100, false)
	foreign, err := w.recs.AddExternal(w.ctx, w.teacher, false, other.ID, dto.AddExternalRecordingRequest{URL: srv.URL + "/file"})
	if err != nil {
		t.Fatal(err)
	}
	wantRecordingCode(t, w.del(w.teacher, foreign.ID), "ERR_NOT_FOUND")
}

func TestDeleteFreesPerSessionCap(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	var first uuid.UUID
	for i := 1; i <= 5; i++ {
		item, err := w.add(w.teacher, "https://playback.eeo.cn/v/x.mp4", intp(i))
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			first = item.ID
		}
	}
	_, err := w.add(w.teacher, "https://playback.eeo.cn/v/6.mp4", nil)
	wantRecordingCode(t, err, "RECORDING_LIMIT_REACHED")
	if err := w.del(w.teacher, first); err != nil {
		t.Fatal(err)
	}
	if _, err := w.add(w.teacher, "https://playback.eeo.cn/v/6.mp4", nil); err != nil {
		t.Fatalf("xoá một bản ghi phải gỡ được giới hạn: %v", err)
	}
}

func TestNoNewImportsAfterShutdownStarts(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	srv := mp4Server(t, 2048, false)
	w.useTestServer(srv)
	id := w.addFrom(srv, "/file")
	w.stop()
	if _, err := w.recs.StartImport(w.ctx, w.teacher, false, w.ended.ID, id); !errors.Is(err, ErrRecordingUnavailable) {
		t.Fatalf("máy chủ đang dừng: import phải 503, nhận %v", err)
	}
	if _, err := w.add(w.teacher, srv.URL+"/file", nil); !errors.Is(err, ErrRecordingUnavailable) {
		t.Fatalf("máy chủ đang dừng: thêm link phải 503, nhận %v", err)
	}
	if rec := w.row(id); rec.ImportStatus != model.RecordingImportNone {
		t.Fatalf("không được nhận job khi đang dừng: %s", rec.ImportStatus)
	}
}

// panicClaimStore: ClaimImport panic (mô phỏng lỗi trong GORM) để kiểm chỗ chạy vẫn được nhả.
type panicClaimStore struct {
	*repository.LivestreamRecordingRepository
}

func (panicClaimStore) ClaimImport(context.Context, uuid.UUID, time.Time, time.Time) (bool, error) {
	panic("claim nổ")
}

func TestImportPanicsDoNotLeakSlotsOrCrash(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	srv := mp4Server(t, 3<<20, true) // vượt giới hạn sau khi đã bắt đầu ghi -> bước kết quả gọi CleanupObject
	w.useTestServer(srv)

	id := w.addFrom(srv, "/file")
	w.recs.external.store = panicClaimStore{w.repo}
	func() {
		defer func() { _ = recover() }()
		_, _ = w.recs.StartImport(w.ctx, w.teacher, false, w.ended.ID, id)
	}()
	if len(w.recs.external.slots) != 0 {
		t.Fatal("panic trong ClaimImport không được giữ chỗ chạy")
	}
	w.recs.external.store = w.repo

	// Panic NGAY TRONG bước ghi kết quả (dọn object): không được panic lần hai làm sập tiến trình.
	w.uploader.cleanupPanic = true
	w.importNow(id) // spawn đồng bộ: nếu recover gọi lại finish, panic sẽ thoát ra đây và test hỏng
	if len(w.recs.external.slots) != 0 {
		t.Fatal("job panic vẫn phải nhả chỗ chạy")
	}
	if rec := w.row(id); rec.ImportStatus != model.RecordingImportPending {
		t.Fatalf("kết quả chưa ghi được thì để pending (sẽ được quét khi quá hạn): %s", rec.ImportStatus)
	}
}

func TestDeleteExternalRecordingActorsAndArchivedClass(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	a, _ := w.add(w.teacher, "https://playback.eeo.cn/v/a.mp4", nil)
	b, _ := w.add(w.teacher, "https://playback.eeo.cn/v/b.mp4", nil)
	c, _ := w.add(w.teacher, "https://playback.eeo.cn/v/c.mp4", nil)
	if err := w.recs.DeleteExternal(w.ctx, w.instructor, false, w.ended.ID, a.ID); err != nil || !w.gone(a.ID) {
		t.Fatalf("instructor khoá xoá được: %v", err)
	}
	if err := w.recs.DeleteExternal(w.ctx, w.other, true, w.ended.ID, b.ID); err != nil || !w.gone(b.ID) {
		t.Fatalf("admin xoá được: %v", err)
	}
	if err := w.db.Model(&model.Class{}).Where("id = ?", w.classID).Update("status", "archived").Error; err != nil {
		t.Fatal(err)
	}
	if err := w.del(w.teacher, c.ID); !errors.Is(err, ErrClassArchived) || w.gone(c.ID) {
		t.Fatalf("lớp lưu trữ: muốn 409 CLASS_ARCHIVED và giữ bản ghi, nhận %v", err)
	}
}

func TestDeleteWithMinioDisabledStillDeletesRow(t *testing.T) {
	w := newExternalRecWorld(t, "playback.eeo.cn")
	item, err := w.add(w.teacher, "https://playback.eeo.cn/v/a.mp4", nil)
	if err != nil {
		t.Fatal(err)
	}
	w.recs.external.uploader = nil
	if err := w.del(w.teacher, item.ID); err != nil || !w.gone(item.ID) {
		t.Fatalf("MinIO tắt vẫn xoá được dòng: %v", err)
	}
}
