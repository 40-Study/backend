package service

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

const (
	recordingMaxPart     = 100
	recordingMaxDuration = 24 * 3600
)

// recordingExternalStore: phần repository cho bản ghi ngoài và việc sao về MinIO.
type recordingExternalStore interface {
	CreateExternalCapped(ctx context.Context, rec *model.LivestreamRecording, maxPerSession int) (bool, error)
	FindInSession(ctx context.Context, sessionID, id uuid.UUID) (*model.LivestreamRecording, error)
	ClaimImport(ctx context.Context, id uuid.UUID, now, staleBefore time.Time) (bool, error)
	FinishImport(ctx context.Context, id uuid.UUID, startedAt time.Time, updates map[string]interface{}) error
	FailStaleImports(ctx context.Context, sessionID *uuid.UUID, staleBefore time.Time, reason string) (int64, error)
	DeleteExternal(ctx context.Context, id uuid.UUID) (bool, error)
}

// recordingUploader: phần storage.MinioClient dùng để stream file về bucket và dọn khi thất bại.
type recordingUploader interface {
	PutStream(ctx context.Context, bucket, objectKey string, reader io.Reader, size int64, contentType string) error
	CleanupObject(ctx context.Context, bucket, objectKey string) error
}

// sessionClassWriter: luật "lớp đã lưu trữ chỉ đọc" (LivestreamService.EnsureSessionClassWritable), như sửa/bắt đầu
// buổi. Kiểm qua type assertion để các stub quyền cũ trong test không phải thêm hàm.
type sessionClassWriter interface {
	EnsureSessionClassWritable(ctx context.Context, sessionID uuid.UUID) error
}

// RecordingExternalOptions: cấu hình bản ghi ngoài (RECORDING_* trong config).
type RecordingExternalOptions struct {
	Hosts         string // danh sách host cho phép, cách dấu phẩy
	MaxBytes      int64  // giới hạn một file khi sao về MinIO; <= 0 -> mặc định
	Concurrency   int    // số lần sao chạy cùng lúc; <= 0 -> mặc định
	MaxPerSession int    // số bản ghi ngoài tối đa của một buổi; <= 0 -> mặc định
}

// recordingExternal: trạng thái bản ghi ngoài (EnableExternal). spawn chạy job sao file; test thay bằng chạy đồng bộ.
// slots: semaphore toàn instance cho các lần sao; baseCtx huỷ khi máy chủ dừng; running để chờ job ghi kết quả.
type recordingExternal struct {
	store         recordingExternalStore
	uploader      recordingUploader // nil = không sao về MinIO được (503)
	guard         *recordingURLGuard
	client        *http.Client
	maxBytes      int64
	maxPerSession int
	slots         chan struct{}
	baseCtx       context.Context
	running       sync.WaitGroup
	spawn         func(func())
}

// EnableExternal bật bản ghi ngoài. baseCtx huỷ khi máy chủ dừng: các lần sao đang chạy dừng lại và ghi failed (xem
// WaitImports). Quét luôn các lần sao 'pending' đã quá hạn từ lần chạy trước sang failed.
func (s *LivestreamRecordingService) EnableExternal(baseCtx context.Context, store recordingExternalStore, uploader recordingUploader, opts RecordingExternalOptions) {
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = config.DefaultRecordingImportMaxBytes
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = config.DefaultRecordingImportConcurrency
	}
	if opts.MaxPerSession <= 0 {
		opts.MaxPerSession = config.DefaultRecordingExternalMaxPerSession
	}
	guard := newRecordingURLGuard(opts.Hosts)
	s.external = &recordingExternal{store: store, uploader: uploader, guard: guard, client: guard.httpClient(nil),
		maxBytes: opts.MaxBytes, maxPerSession: opts.MaxPerSession, slots: make(chan struct{}, opts.Concurrency),
		baseCtx: baseCtx, spawn: func(f func()) { go f() }}
	sweepCtx, cancel := context.WithTimeout(baseCtx, 10*time.Second)
	defer cancel()
	if n, err := store.FailStaleImports(sweepCtx, nil, s.now().Add(-recordingImportStaleAfter), importReasonTimedOut); err != nil {
		log.Printf("[RECORDING] quét lần sao bản ghi dở thất bại: %v", err)
	} else if n > 0 {
		log.Printf("[RECORDING] %d lần sao bản ghi dở từ lần chạy trước được chuyển sang failed", n)
	}
}

// WaitImports chờ tối đa timeout cho các lần sao đang chạy ghi kết quả (gọi sau khi huỷ baseCtx lúc máy chủ dừng).
func (s *LivestreamRecordingService) WaitImports(timeout time.Duration) {
	if s.external == nil {
		return
	}
	done := make(chan struct{})
	go func() { s.external.running.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(timeout):
		log.Printf("[RECORDING] hết %s chờ các lần sao bản ghi dừng", timeout)
	}
}

func badRecordingRequest(msg string) error {
	return &apperr.KnownError{Status: 400, Code: "ERR_VALIDATION", Message: msg}
}

// manageableWritableSession: quyền quản trị phiên + lớp chưa lưu trữ (luật của mọi thao tác ghi lên phiên).
func (s *LivestreamRecordingService) manageableWritableSession(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID) (*model.LivestreamSession, error) {
	session, err := s.access.ManageableSession(ctx, userID, isAdmin, sessionID)
	if err != nil {
		return nil, err
	}
	if w, ok := s.access.(sessionClassWriter); ok {
		if err := w.EnsureSessionClassWritable(ctx, sessionID); err != nil {
			return nil, err
		}
	}
	return session, nil
}

// AddExternal: GV lớp / host / admin thêm link bản ghi ở nền tảng khác vào một buổi ĐÃ KẾT THÚC của lớp chưa lưu trữ.
func (s *LivestreamRecordingService) AddExternal(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID, req dto.AddExternalRecordingRequest) (*dto.RecordingItemResponse, error) {
	session, err := s.manageableWritableSession(ctx, userID, isAdmin, sessionID)
	if err != nil {
		return nil, err
	}
	if s.external == nil || s.external.baseCtx.Err() != nil {
		return nil, ErrRecordingUnavailable // chưa bật, hoặc máy chủ đang dừng
	}
	if session.EffectiveStatus(s.now()) != model.LivestreamStatusEnded {
		return nil, &apperr.KnownError{Status: 409, Code: "RECORDING_SESSION_NOT_ENDED",
			Message: "Buổi học chưa kết thúc nên chưa thêm được bản ghi."}
	}
	u, err := s.external.guard.check(req.URL, recordingURLMaxLen)
	if err != nil {
		return nil, err
	}
	if req.DurationSeconds != nil && (*req.DurationSeconds < 0 || *req.DurationSeconds > recordingMaxDuration) {
		return nil, badRecordingRequest(fmt.Sprintf("duration_seconds phải từ 0 đến %d.", recordingMaxDuration))
	}
	if req.Part != nil && (*req.Part < 1 || *req.Part > recordingMaxPart) {
		return nil, badRecordingRequest(fmt.Sprintf("part phải từ 1 đến %d.", recordingMaxPart))
	}

	startedAt, err := s.externalStartedAt(ctx, session, req.Part)
	if err != nil {
		return nil, err
	}
	link := u.String()
	rec := &model.LivestreamRecording{
		LivestreamSessionID: sessionID, Status: model.RecordingStatusCompleted, StartedBy: userID, StartedAt: startedAt,
		EndedAt: session.EndedAt, DurationSeconds: req.DurationSeconds, SourceURL: &link, Part: req.Part,
		ImportStatus: model.RecordingImportNone,
	}
	rec.ID = uuid.New()
	created, err := s.external.store.CreateExternalCapped(ctx, rec, s.external.maxPerSession)
	if err != nil {
		return nil, err
	}
	if !created {
		return nil, &apperr.KnownError{Status: 409, Code: "RECORDING_LIMIT_REACHED",
			Message: fmt.Sprintf("Mỗi buổi học có tối đa %d bản ghi ngoài.", s.external.maxPerSession)}
	}
	item := s.toItem(ctx, rec)
	return &item, nil
}

// StartImport: sao link ngoài của một bản ghi về MinIO ở nền. Idempotent: đã xong trả "done", đang chạy trả "pending"
// mà không mở lần chạy thứ hai (ClaimImport là một câu UPDATE có điều kiện). Hết chỗ chạy (semaphore toàn instance):
// 429 RECORDING_IMPORT_BUSY, không xếp hàng, GV bấm lại sau.
func (s *LivestreamRecordingService) StartImport(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID, recID uuid.UUID) (*dto.RecordingImportResponse, error) {
	if _, err := s.manageableWritableSession(ctx, userID, isAdmin, sessionID); err != nil {
		return nil, err
	}
	if s.external == nil || s.external.uploader == nil || s.external.baseCtx.Err() != nil {
		return nil, ErrRecordingUnavailable // chưa bật, không có MinIO, hoặc máy chủ đang dừng (không nhận job mới)
	}
	// Lần lưu dở quá hạn của phiên hiện là failed trước khi xét (rồi được nhận lại như mọi lần failed).
	if _, err := s.external.store.FailStaleImports(ctx, &sessionID, s.now().Add(-recordingImportStaleAfter), importReasonTimedOut); err != nil {
		return nil, err
	}
	rec, err := s.external.store.FindInSession(ctx, sessionID, recID)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, apperr.NotFound("Không tìm thấy bản ghi của buổi học này.")
	}
	if rec.FileKey != "" {
		return &dto.RecordingImportResponse{RecordingID: rec.ID, ImportStatus: string(model.RecordingImportDone)}, nil
	}
	if rec.SourceURL == nil {
		return nil, &apperr.KnownError{Status: 409, Code: "RECORDING_NO_SOURCE", Message: "Bản ghi này không có link ngoài để lưu về hệ thống."}
	}
	if _, err := s.external.guard.check(*rec.SourceURL, recordingURLMaxLen); err != nil {
		return nil, err // danh sách host đã đổi từ lúc thêm link
	}
	if rec.ImportStatus == model.RecordingImportPending && rec.ImportStartedAt != nil &&
		s.now().Sub(*rec.ImportStartedAt) < recordingImportStaleAfter {
		return &dto.RecordingImportResponse{RecordingID: rec.ID, ImportStatus: string(model.RecordingImportPending)}, nil
	}

	select {
	case s.external.slots <- struct{}{}:
	default:
		return nil, &apperr.KnownError{Status: 429, Code: "RECORDING_IMPORT_BUSY",
			Message: "Hệ thống đang lưu các bản ghi khác. Vui lòng thử lại sau ít phút."}
	}
	// Nhả chỗ ở MỌI đường ra (kể cả panic trong ClaimImport), trừ khi job đã nhận chỗ đó.
	spawned := false
	defer func() {
		if !spawned {
			<-s.external.slots
		}
	}()
	now := s.now().UTC().Truncate(time.Microsecond) // khớp độ chính xác timestamptz để FinishImport so được
	claimed, err := s.external.store.ClaimImport(ctx, rec.ID, now, now.Add(-recordingImportStaleAfter))
	if err != nil {
		return nil, err
	}
	if !claimed {
		// Request song song vừa nhận trước: lần chạy đó đang pending.
		return &dto.RecordingImportResponse{RecordingID: rec.ID, ImportStatus: string(model.RecordingImportPending)}, nil
	}
	src, key := *rec.SourceURL, importObjectKey(sessionID, rec.ID)
	s.external.running.Add(1)
	spawned = true
	s.external.spawn(func() {
		defer s.external.running.Done()
		defer func() { <-s.external.slots }()
		s.runImport(rec.ID, src, key, now)
	})
	return &dto.RecordingImportResponse{RecordingID: rec.ID, ImportStatus: string(model.RecordingImportPending)}, nil
}

// DeleteExternal: người quản trị phiên xoá một bản ghi NGOÀI (có source_url, kể cả đã lưu về hệ thống), vd link sai hoặc
// đã đủ giới hạn mỗi buổi. Bản ghi Egress không xoá ở đây. Đang lưu (pending): 409, chờ xong hoặc quá hạn. Có file trên
// MinIO thì xoá luôn (sau khi xoá dòng, để không còn dòng nào trỏ tới file đã mất).
func (s *LivestreamRecordingService) DeleteExternal(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID, recID uuid.UUID) error {
	if _, err := s.manageableWritableSession(ctx, userID, isAdmin, sessionID); err != nil {
		return err
	}
	if s.external == nil {
		return ErrRecordingUnavailable
	}
	if _, err := s.external.store.FailStaleImports(ctx, &sessionID, s.now().Add(-recordingImportStaleAfter), importReasonTimedOut); err != nil {
		return err
	}
	rec, err := s.external.store.FindInSession(ctx, sessionID, recID)
	if err != nil {
		return err
	}
	if rec == nil {
		return apperr.NotFound("Không tìm thấy bản ghi của buổi học này.")
	}
	if rec.SourceURL == nil {
		return &apperr.KnownError{Status: 409, Code: "RECORDING_NOT_EXTERNAL", Message: "Chỉ xoá được bản ghi thêm bằng link ngoài."}
	}
	deleted, err := s.external.store.DeleteExternal(ctx, rec.ID)
	if err != nil {
		return err
	}
	if !deleted {
		return &apperr.KnownError{Status: 409, Code: "RECORDING_IMPORT_PENDING",
			Message: "Bản ghi đang được lưu về hệ thống. Vui lòng chờ xong rồi xoá."}
	}
	s.cleanupDeletedRecording(rec, sessionID)
	return nil
}

// cleanupDeletedRecording dọn file của bản ghi vừa xoá: LUÔN dọn khoá cố định recordings/<phiên>/<bản ghi>.mp4 (object
// và multipart dở), không chỉ file_key đọc lúc tra cứu. Bao cả hai ca mà file_key cũ không thấy: một lần lưu nhanh xong
// giữa lúc tra cứu và lúc xoá, và lần lưu chết giữa chừng để lại phần dở. Xoá khoá không tồn tại là no-op ở MinIO.
func (s *LivestreamRecordingService) cleanupDeletedRecording(rec *model.LivestreamRecording, sessionID uuid.UUID) {
	key := importObjectKey(sessionID, rec.ID)
	if s.external.uploader == nil {
		if rec.FileKey != "" || rec.ImportStatus != model.RecordingImportNone {
			log.Printf("[RECORDING] MinIO tắt: bỏ qua dọn file %s của bản ghi đã xoá %s", key, rec.ID)
		}
		return
	}
	s.cleanupImport(key)
	if rec.FileKey != "" && rec.FileKey != key {
		s.cleanupImport(rec.FileKey)
	}
}

// importObjectKey: khoá cố định của file lưu về hệ thống cho một bản ghi.
func importObjectKey(sessionID, recID uuid.UUID) string {
	return fmt.Sprintf("recordings/%s/%s.mp4", sessionID, recID)
}

// externalStartedAt: giờ bắt đầu (ước lượng) của một bản ghi ngoài. Gốc = giờ bắt đầu buổi (không có thì giờ hẹn, rồi
// bây giờ). Có part: cộng thời lượng các phần nhỏ hơn đã thêm (duration_seconds; phần không rõ thời lượng tính 1 phút)
// để các phần không hiện cùng một giờ. Phần nhỏ hơn thêm SAU không dời giờ các phần đã có.
func (s *LivestreamRecordingService) externalStartedAt(ctx context.Context, session *model.LivestreamSession, part *int) (time.Time, error) {
	base := s.now().UTC()
	if session.StartedAt != nil {
		base = session.StartedAt.UTC()
	} else if session.ScheduledAt != nil {
		base = session.ScheduledAt.UTC()
	}
	if part == nil {
		return base, nil
	}
	recs, err := s.store.ListBySession(ctx, session.ID)
	if err != nil {
		return time.Time{}, err
	}
	for _, r := range recs {
		if r.SourceURL == nil || r.Part == nil || *r.Part >= *part {
			continue
		}
		if r.DurationSeconds != nil {
			base = base.Add(time.Duration(*r.DurationSeconds) * time.Second)
		} else {
			base = base.Add(time.Minute)
		}
	}
	return base, nil
}

// CanManage: người gọi được quản lý bản ghi của phiên này (cùng luật manageableWritableSession: quyền quản trị phiên và
// lớp chưa lưu trữ) VÀ tính năng bản ghi ngoài đang bật. Thêm bản ghi còn cần buổi đã kết thúc. Trả ở GET recordings để
// web bật công cụ theo từng phiên.
func (s *LivestreamRecordingService) CanManage(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID) bool {
	if s.external == nil {
		return false
	}
	_, err := s.manageableWritableSession(ctx, userID, isAdmin, sessionID)
	return err == nil
}
