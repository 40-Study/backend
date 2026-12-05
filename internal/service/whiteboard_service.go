package service

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// WhiteboardServiceInterface (V3-6, issue #58): userID la nguoi goi THAT SU (access token). Ca ba
// thao tac deu doi hoi la THANH VIEN cua phien (EnsureSessionMember) — truoc day khong kiem gi
// ca, bat ky user dang nhap nao cung doc/ghi/phat song bang trang cua bat ky phien nao.
type WhiteboardServiceInterface interface {
	GetSnapshot(ctx context.Context, userID, sessionID uuid.UUID) (*dto.WhiteboardSnapshotResponseDTO, error)
	SaveSnapshot(ctx context.Context, userID uuid.UUID, req dto.WhiteboardSnapshotDTO) error
	BroadcastEvent(ctx context.Context, userID, sessionID uuid.UUID, event dto.WhiteboardEventDTO, livekitSvc LivekitServiceInterface) error
}

type WhiteboardService struct {
	repo        repository.WhiteboardRepositoryInterface
	sessionRepo repository.LivestreamRepositoryInterface
	redis       *redis.Client
	// livestreamSvc (V3-6, issue #58): nguon su that duy nhat cho "nguoi nay co quan he gi voi
	// phien khong" — xem LivestreamService.EnsureSessionMember.
	livestreamSvc LivestreamServiceInterface
	// isAdmin: xem SetAdminCheck.
	isAdmin func(ctx context.Context, userID uuid.UUID) bool
	// filesURLPrefix: xem SetFilesURLPrefix.
	filesURLPrefix string
}

func NewWhiteboardService(
	repo repository.WhiteboardRepositoryInterface,
	sessionRepo repository.LivestreamRepositoryInterface,
	redis *redis.Client,
	livestreamSvc LivestreamServiceInterface,
) *WhiteboardService {
	return &WhiteboardService{
		repo:          repo,
		sessionRepo:   sessionRepo,
		redis:         redis,
		livestreamSvc: livestreamSvc,
	}
}

func (s *WhiteboardService) GetSnapshot(ctx context.Context, userID, sessionID uuid.UUID) (*dto.WhiteboardSnapshotResponseDTO, error) {
	if err := s.ensureBoardMember(ctx, sessionID, userID); err != nil {
		return nil, err
	}

	snapshot, err := s.repo.GetSnapshot(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if snapshot == nil {
		return &dto.WhiteboardSnapshotResponseDTO{
			SessionID:  sessionID,
			Elements:   []any{},
			AppState:   map[string]any{},
			Files:      map[string]any{},
			Version:    0,
			SavedAt:    time.Now().Format(time.RFC3339),
		}, nil
	}

	var data map[string]any
	if err := json.Unmarshal([]byte(snapshot.SnapshotData), &data); err != nil {
		data = map[string]any{}
	}

	// Snapshot cũ (lưu trước khi có ảnh) không có "files": trả map rỗng để client không phải xử lý null.
	files := data["files"]
	if files == nil {
		files = map[string]any{}
	}

	return &dto.WhiteboardSnapshotResponseDTO{
		ID:        snapshot.ID,
		SessionID: snapshot.SessionID,
		Elements:  data["elements"],
		AppState:  data["app_state"],
		Files:     files,
		Version:   snapshot.Version,
		SavedAt:   snapshot.SavedAt.Format(time.RFC3339),
	}, nil
}

func (s *WhiteboardService) SaveSnapshot(ctx context.Context, userID uuid.UUID, req dto.WhiteboardSnapshotDTO) error {
	sessionID, err := uuid.Parse(req.SessionID)
	if err != nil {
		return err
	}

	if err := s.ensureBoardMember(ctx, sessionID, userID); err != nil {
		return err
	}

	// F-4 (issue #58 review vong 2): truoc day SaveSnapshot khong kiem Settings.WhiteboardLocked
	// (BroadcastEvent co kiem, o duoi) — hoc sinh ghi de duoc TOAN BO snapshot da luu ke ca khi GV
	// da khoa bang, nen tinh nang "khoa bang" chi chan duoc realtime, khong chan duoc trang thai
	// da LUU. Chi nguoi quan tri phien (host/GV lop/instructor khoa) moi duoc ghi khi dang khoa.
	session, err := s.sessionRepo.GetByID(ctx, sessionID)
	if err != nil {
		return err
	}
	if session != nil && session.Settings.WhiteboardLocked {
		allowed, err := s.canWriteLockedBoard(ctx, sessionID, userID)
		if err != nil {
			return err
		}
		if !allowed {
			return ErrWhiteboardLocked
		}
	}

	if err := s.validateSnapshotFiles(req.Files); err != nil {
		return err
	}

	// Serialize elements + appState to JSON string for storage
	data := map[string]any{
		"elements":  req.Elements,
		"app_state": req.AppState,
		"files":     req.Files,
	}
	jsonData, err := json.Marshal(data)
	if err != nil {
		return err
	}

	// Version do server giữ: bản lưu đầu là 1, mỗi lần lưu sau repo tăng thêm 1. req.Version của client bị bỏ qua
	// (trước đây bản lưu đầu nhận nguyên giá trị client gửi).
	snapshot := &model.WhiteboardSnapshot{
		SessionID:    sessionID,
		SnapshotData: string(jsonData),
		Version:      1,
	}

	return s.repo.SaveSnapshot(ctx, snapshot)
}

func (s *WhiteboardService) BroadcastEvent(ctx context.Context, userID, sessionID uuid.UUID, event dto.WhiteboardEventDTO, livekitSvc LivekitServiceInterface) error {
	if err := s.ensureBoardMember(ctx, sessionID, userID); err != nil {
		return err
	}

	session, err := s.sessionRepo.GetByID(ctx, sessionID)
	if err != nil {
		return err
	}
	if session == nil {
		return nil
	}

	// Bảng khoá chỉ chặn người thường (sự kiện bị bỏ, giữ hành vi cũ); host/GV lớp/instructor khoá vẫn phát được,
	// trước đây sự kiện của chính người khoá bảng cũng bị bỏ.
	if session.Settings.WhiteboardLocked {
		allowed, err := s.canWriteLockedBoard(ctx, sessionID, userID)
		if err != nil {
			return err
		}
		if !allowed {
			return nil
		}
	}

	eventData := map[string]interface{}{
		"type":    event.Type,
		"action":  event.Action,
		"payload": event.Payload,
	}
	eventJSON, _ := json.Marshal(eventData)

	sendReq := dto.SendDataDTO{
		Data:  string(eventJSON),
		Topic: "whiteboard",
	}

	return livekitSvc.SendData(ctx, session.RoomName, sendReq)
}
