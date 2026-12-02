package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

var (
	// ErrRecordingUnavailable -> 503 RECORDING_UNAVAILABLE: Egress chưa cấu hình hoặc không trả lời khi bắt đầu/dừng.
	ErrRecordingUnavailable = errors.New("Chức năng ghi hình hiện chưa sẵn sàng. Vui lòng thử lại sau hoặc liên hệ quản trị viên.")
	// ErrRecordingActive -> 409 RECORDING_ACTIVE: phiên đang có bản ghi chưa kết thúc.
	ErrRecordingActive = errors.New("Buổi học đang được ghi hình.")
	// ErrNoOpenRecording -> 404: dừng ghi khi không có bản ghi nào đang mở.
	ErrNoOpenRecording = errors.New("Không có bản ghi hình nào đang chạy.")
)

// recordingPlaybackTTL: hạn URL xem lại (contract C3: presigned 1 giờ).
const recordingPlaybackTTL = time.Hour

// recordingSessionAccess: luật quyền phiên live (LivestreamService.ManageableSession/ViewableSession).
type recordingSessionAccess interface {
	ManageableSession(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID) (*model.LivestreamSession, error)
	ViewableSession(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID) (*model.LivestreamSession, error)
}

type recordingStore interface {
	Create(ctx context.Context, rec *model.LivestreamRecording) error
	FindOpen(ctx context.Context, sessionID uuid.UUID) (*model.LivestreamRecording, error)
	ListBySession(ctx context.Context, sessionID uuid.UUID) ([]model.LivestreamRecording, error)
	UpdateIfOpen(ctx context.Context, id uuid.UUID, updates map[string]interface{}) error
}

// recordingPresigner: phần storage.MinioClient dùng để ký URL xem lại.
type recordingPresigner interface {
	GetPresignedDownloadURL(ctx context.Context, bucket, objectKey string, expires time.Duration) (string, error)
}

// LivestreamRecordingService (C3): ghi hình phòng LiveKit bằng Egress ra MP4 trên MinIO. Repo chưa có webhook LiveKit,
// nên trạng thái được chốt khi dừng ghi và được poll (Egress Get) mỗi lần liệt kê / bắt đầu lại.
type LivestreamRecordingService struct {
	access    recordingSessionAccess
	store     recordingStore
	egress    EgressClient // nil = chưa cấu hình -> 503
	presigner recordingPresigner
	bucket    string
	now       func() time.Time
	external  *recordingExternal // nil = chưa bật bản ghi ngoài (EnableExternal)
}

func NewLivestreamRecordingService(access recordingSessionAccess, store recordingStore, egress EgressClient, presigner recordingPresigner, bucket string) *LivestreamRecordingService {
	return &LivestreamRecordingService{access: access, store: store, egress: egress, presigner: presigner, bucket: bucket, now: time.Now}
}

func (s *LivestreamRecordingService) Start(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID) (*dto.RecordingActionResponse, error) {
	// Quyền TRƯỚC, cấu hình sau: người lạ phải nhận 403/404 như mọi route phiên live, không được biết qua 503 rằng
	// máy chủ chưa bật Egress.
	session, err := s.access.ManageableSession(ctx, userID, isAdmin, sessionID)
	if err != nil {
		return nil, err
	}
	if s.egress == nil {
		return nil, ErrRecordingUnavailable
	}
	if session.Status != model.LivestreamStatusLive {
		return nil, fmt.Errorf("%w: chỉ ghi hình được khi buổi học đang diễn ra", ErrLivestreamStateConflict)
	}
	// Bản ghi "đang mở" cũ có thể đã kết thúc phía Egress (phòng đóng, lỗi) mà DB chưa biết: đồng bộ trước khi kết
	// luận 409, nếu không một egress chết sẽ khoá ghi hình của phiên mãi mãi.
	if open, err := s.store.FindOpen(ctx, sessionID); err != nil {
		return nil, err
	} else if open != nil && s.refresh(ctx, open).IsOpen() {
		return nil, ErrRecordingActive
	}

	now := s.now().UTC()
	rec := &model.LivestreamRecording{
		LivestreamSessionID: sessionID,
		Status:              model.RecordingStatusStarting,
		StartedBy:           userID,
		StartedAt:           now,
	}
	rec.ID = uuid.New()
	rec.FileKey = fmt.Sprintf("recordings/%s/%s.mp4", sessionID, rec.ID)
	if err := s.store.Create(ctx, rec); err != nil {
		if isUniqueViolation(err) {
			return nil, ErrRecordingActive // request song song vừa giữ chỗ trước
		}
		return nil, err
	}

	snap, err := s.egress.StartRoomCompositeMP4(ctx, session.RoomName, rec.FileKey)
	if err != nil {
		log.Printf("[RECORDING] bắt đầu egress phiên=%s thất bại: %v", sessionID, err)
		s.update(ctx, rec.ID, map[string]interface{}{"status": model.RecordingStatusFailed, "ended_at": now})
		return nil, ErrRecordingUnavailable
	}
	status := model.RecordingStatusStarting
	if snap.Active {
		status = model.RecordingStatusActive
	}
	s.update(ctx, rec.ID, map[string]interface{}{"egress_id": snap.EgressID, "status": status})
	return &dto.RecordingActionResponse{RecordingID: rec.ID, Status: string(status)}, nil
}

func (s *LivestreamRecordingService) Stop(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID) (*dto.RecordingActionResponse, error) {
	if _, err := s.access.ManageableSession(ctx, userID, isAdmin, sessionID); err != nil {
		return nil, err
	}
	return s.StopAsSystem(ctx, sessionID)
}

// StopAsSystem dừng bản ghi đang mở của phiên KHÔNG xét quyền người gọi: chỉ cho job nền đóng phòng hết giờ
// (LivestreamService.EndAsSystem). Không gọi từ handler.
func (s *LivestreamRecordingService) StopAsSystem(ctx context.Context, sessionID uuid.UUID) (*dto.RecordingActionResponse, error) {
	if s.egress == nil {
		return nil, ErrRecordingUnavailable
	}
	rec, err := s.store.FindOpen(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, ErrNoOpenRecording
	}
	if rec.EgressID == nil {
		// Lần bắt đầu chết giữa chừng (chưa từng có egress): không có gì để dừng, chốt failed để mở khoá phiên.
		s.update(ctx, rec.ID, map[string]interface{}{"status": model.RecordingStatusFailed, "ended_at": s.now().UTC()})
		return nil, ErrNoOpenRecording
	}
	snap, err := s.egress.Stop(ctx, *rec.EgressID)
	if err != nil {
		// Egress đã tự kết thúc thì StopEgress báo lỗi; đọc trạng thái thật thay vì báo người dùng thất bại.
		if snap, err = s.egress.Get(ctx, *rec.EgressID); err != nil {
			log.Printf("[RECORDING] dừng egress %s thất bại: %v", *rec.EgressID, err)
			return nil, ErrRecordingUnavailable
		}
	}
	status := s.apply(ctx, rec, snap, true)
	return &dto.RecordingActionResponse{RecordingID: rec.ID, Status: string(status)}, nil
}

func (s *LivestreamRecordingService) List(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID) ([]dto.RecordingItemResponse, error) {
	if _, err := s.access.ViewableSession(ctx, userID, isAdmin, sessionID); err != nil {
		return nil, err
	}
	if s.external != nil {
		// Lần sao 'pending' đã quá hạn (tiến trình chết) hiện là failed để GV bấm chạy lại, không treo "đang sao".
		if _, err := s.external.store.FailStaleImports(ctx, &sessionID, s.now().Add(-recordingImportStaleAfter), importReasonTimedOut); err != nil {
			log.Printf("[RECORDING] đánh dấu lần sao quá hạn của phiên %s thất bại: %v", sessionID, err)
		}
	}
	recs, err := s.store.ListBySession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	// import_error chỉ cho người quản trị phiên (host, GV lớp, instructor khoá, admin); học viên, phụ huynh không thấy.
	showImportError := false
	for i := range recs {
		if recs[i].ImportError != nil {
			_, merr := s.access.ManageableSession(ctx, userID, isAdmin, sessionID)
			showImportError = merr == nil
			break
		}
	}
	out := make([]dto.RecordingItemResponse, 0, len(recs))
	for i := range recs {
		rec := &recs[i]
		if rec.Status.IsOpen() {
			s.refresh(ctx, rec)
		}
		item := s.toItem(ctx, rec)
		if showImportError {
			item.ImportError = rec.ImportError
		}
		out = append(out, item)
	}
	return out, nil
}

// IsActive: có bản ghi đang mở (nguồn cờ active_recording của chi tiết phiên). Lỗi DB -> false (cờ chỉ để hiển thị).
func (s *LivestreamRecordingService) IsActive(ctx context.Context, sessionID uuid.UUID) bool {
	rec, err := s.store.FindOpen(ctx, sessionID)
	return err == nil && rec != nil
}
