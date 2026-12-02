package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

const (
	// recordingImportTimeout: một lần sao tối đa; recordingImportStaleAfter: "pending" lâu hơn thế là lần chạy đã chết.
	recordingImportTimeout    = 2 * time.Hour
	recordingImportStaleAfter = recordingImportTimeout + 30*time.Minute
	recordingImportErrMaxLen  = 1000
	recordingMaxPart          = 100
	recordingMaxDuration      = 24 * 3600
)

var errRecordingTooLarge = errors.New("file vượt giới hạn kích thước")

// recordingExternalStore: phần repository cho bản ghi ngoài và việc sao về MinIO.
type recordingExternalStore interface {
	Create(ctx context.Context, rec *model.LivestreamRecording) error
	FindInSession(ctx context.Context, sessionID, id uuid.UUID) (*model.LivestreamRecording, error)
	ClaimImport(ctx context.Context, id uuid.UUID, now, staleBefore time.Time) (bool, error)
	FinishImport(ctx context.Context, id uuid.UUID, startedAt time.Time, updates map[string]interface{}) error
}

// recordingUploader: phần storage.MinioClient dùng để stream file về bucket.
type recordingUploader interface {
	PutStream(ctx context.Context, bucket, objectKey string, reader io.Reader, size int64, contentType string) error
}

// recordingExternal: cấu hình bản ghi ngoài (EnableExternal). spawn chạy job sao file; test thay bằng chạy đồng bộ.
type recordingExternal struct {
	store    recordingExternalStore
	uploader recordingUploader // nil = không sao về MinIO được (503)
	guard    *recordingURLGuard
	client   *http.Client
	maxBytes int64
	spawn    func(func())
}

// EnableExternal bật bản ghi ngoài: hostsCSV là danh sách host được phép (RECORDING_EXTERNAL_HOSTS), maxBytes giới hạn
// một file khi sao về MinIO (RECORDING_IMPORT_MAX_BYTES).
func (s *LivestreamRecordingService) EnableExternal(store recordingExternalStore, uploader recordingUploader, hostsCSV string, maxBytes int64) {
	guard := newRecordingURLGuard(hostsCSV)
	s.external = &recordingExternal{store: store, uploader: uploader, guard: guard, client: guard.httpClient(nil),
		maxBytes: maxBytes, spawn: func(f func()) { go f() }}
}

func badRecordingRequest(msg string) error {
	return &apperr.KnownError{Status: 400, Code: "ERR_VALIDATION", Message: msg}
}

// AddExternal: GV lớp / host / admin thêm link bản ghi ở nền tảng khác vào một buổi ĐÃ KẾT THÚC.
func (s *LivestreamRecordingService) AddExternal(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID, req dto.AddExternalRecordingRequest) (*dto.RecordingItemResponse, error) {
	session, err := s.access.ManageableSession(ctx, userID, isAdmin, sessionID)
	if err != nil {
		return nil, err
	}
	if s.external == nil {
		return nil, ErrRecordingUnavailable
	}
	if session.EffectiveStatus(s.now()) != model.LivestreamStatusEnded {
		return nil, fmt.Errorf("%w: chỉ thêm bản ghi cho buổi học đã kết thúc", ErrLivestreamStateConflict)
	}
	u, err := s.external.guard.check(req.URL)
	if err != nil {
		return nil, err
	}
	if req.DurationSeconds != nil && (*req.DurationSeconds < 0 || *req.DurationSeconds > recordingMaxDuration) {
		return nil, badRecordingRequest(fmt.Sprintf("duration_seconds phải từ 0 đến %d.", recordingMaxDuration))
	}
	if req.Part != nil && (*req.Part < 1 || *req.Part > recordingMaxPart) {
		return nil, badRecordingRequest(fmt.Sprintf("part phải từ 1 đến %d.", recordingMaxPart))
	}

	startedAt := s.now().UTC()
	if session.StartedAt != nil {
		startedAt = session.StartedAt.UTC()
	} else if session.ScheduledAt != nil {
		startedAt = session.ScheduledAt.UTC()
	}
	link := u.String()
	rec := &model.LivestreamRecording{
		LivestreamSessionID: sessionID, Status: model.RecordingStatusCompleted, StartedBy: userID, StartedAt: startedAt,
		EndedAt: session.EndedAt, DurationSeconds: req.DurationSeconds, SourceURL: &link, Part: req.Part,
		ImportStatus: model.RecordingImportNone,
	}
	rec.ID = uuid.New()
	if err := s.external.store.Create(ctx, rec); err != nil {
		return nil, err
	}
	item := s.toItem(ctx, rec)
	return &item, nil
}

// StartImport: sao link ngoài của một bản ghi về MinIO ở nền. Idempotent: đã xong trả "done", đang chạy trả "pending"
// mà không mở lần chạy thứ hai (ClaimImport là một câu UPDATE có điều kiện).
func (s *LivestreamRecordingService) StartImport(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID, recID uuid.UUID) (*dto.RecordingImportResponse, error) {
	if _, err := s.access.ManageableSession(ctx, userID, isAdmin, sessionID); err != nil {
		return nil, err
	}
	if s.external == nil || s.external.uploader == nil {
		return nil, ErrRecordingUnavailable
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
		return nil, &apperr.KnownError{Status: 409, Code: "RECORDING_NO_SOURCE", Message: "Bản ghi này không có link ngoài để sao về."}
	}
	if _, err := s.external.guard.check(*rec.SourceURL); err != nil {
		return nil, err // danh sách host đã đổi từ lúc thêm link
	}
	now := s.now().UTC().Truncate(time.Microsecond) // khớp độ chính xác timestamptz để FinishImport so được
	claimed, err := s.external.store.ClaimImport(ctx, rec.ID, now, now.Add(-recordingImportStaleAfter))
	if err != nil {
		return nil, err
	}
	if claimed {
		src, key := *rec.SourceURL, fmt.Sprintf("recordings/%s/%s.mp4", sessionID, rec.ID)
		s.external.spawn(func() { s.runImport(rec.ID, src, key, now) })
	}
	return &dto.RecordingImportResponse{RecordingID: rec.ID, ImportStatus: string(model.RecordingImportPending)}, nil
}

// runImport tải source_url và stream thẳng vào MinIO (không đệm cả file), dừng khi vượt maxBytes. Thành công: ghi
// file_key, giữ source_url. Thất bại: import_status failed + import_error.
func (s *LivestreamRecordingService) runImport(recID uuid.UUID, src, key string, claimedAt time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), recordingImportTimeout)
	defer cancel()
	updates := map[string]interface{}{"import_status": model.RecordingImportDone, "file_key": key, "import_error": nil}
	if err := s.copyToStorage(ctx, src, key); err != nil {
		log.Printf("[RECORDING] sao bản ghi %s về MinIO thất bại: %v", recID, err)
		msg := err.Error()
		if len(msg) > recordingImportErrMaxLen {
			msg = msg[:recordingImportErrMaxLen]
		}
		updates = map[string]interface{}{"import_status": model.RecordingImportFailed, "import_error": msg}
	}
	if err := s.external.store.FinishImport(context.Background(), recID, claimedAt, updates); err != nil {
		log.Printf("[RECORDING] lưu kết quả sao bản ghi %s thất bại: %v", recID, err)
	}
}

func (s *LivestreamRecordingService) copyToStorage(ctx context.Context, src, key string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return err
	}
	resp, err := s.external.client.Do(req)
	if err != nil {
		return fmt.Errorf("tải link gốc: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("link gốc trả HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > s.external.maxBytes {
		return fmt.Errorf("%w (%d > %d byte)", errRecordingTooLarge, resp.ContentLength, s.external.maxBytes)
	}
	body := &cappedReader{r: resp.Body, left: s.external.maxBytes}
	if err := s.external.uploader.PutStream(ctx, s.bucket, key, body, resp.ContentLength, "video/mp4"); err != nil {
		if body.exceeded {
			return fmt.Errorf("%w (> %d byte)", errRecordingTooLarge, s.external.maxBytes)
		}
		return fmt.Errorf("ghi MinIO: %w", err)
	}
	return nil
}

// cappedReader trả lỗi ngay khi đọc quá left byte, để upload bị huỷ thay vì ghi một file vượt giới hạn.
type cappedReader struct {
	r        io.Reader
	left     int64
	exceeded bool
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if c.left <= 0 {
		// Còn dữ liệu sau giới hạn là vượt; hết đúng ở giới hạn thì EOF bình thường.
		var one [1]byte
		n, err := c.r.Read(one[:])
		if n > 0 {
			c.exceeded = true
			return 0, errRecordingTooLarge
		}
		return 0, err
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	return n, err
}
