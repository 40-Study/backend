package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// memoryWhiteboardRepo giữ snapshot trong bộ nhớ để kiểm vòng lưu rồi đọc lại.
type memoryWhiteboardRepo struct {
	repository.WhiteboardRepositoryInterface
	saved *model.WhiteboardSnapshot
}

func (m *memoryWhiteboardRepo) GetSnapshot(ctx context.Context, sessionID uuid.UUID) (*model.WhiteboardSnapshot, error) {
	return m.saved, nil
}

func (m *memoryWhiteboardRepo) SaveSnapshot(ctx context.Context, snapshot *model.WhiteboardSnapshot) error {
	m.saved = snapshot
	return nil
}

func newMemoryWhiteboardService(repo *memoryWhiteboardRepo) *WhiteboardService {
	return NewWhiteboardService(repo, &fakeSessionRepoForWhiteboard{session: &model.LivestreamSession{}}, nil, &fakeLivestreamSvcForWhiteboard{})
}

func TestWhiteboardSnapshot_FilesDuocLuuVaTraLai(t *testing.T) {
	repo := &memoryWhiteboardRepo{}
	svc := newMemoryWhiteboardService(repo)
	sessionID, userID := uuid.New(), uuid.New()

	files := map[string]any{"img1": map[string]any{"id": "img1", "mimeType": "image/png", "dataURL": "https://minio.local/whiteboard-img1.png"}}
	err := svc.SaveSnapshot(context.Background(), userID, dto.WhiteboardSnapshotDTO{
		SessionID: sessionID.String(),
		Elements:  []any{map[string]any{"id": "e1", "type": "image", "fileId": "img1"}},
		Files:     files,
	})
	if err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}
	repo.saved.SessionID = sessionID

	got, err := svc.GetSnapshot(context.Background(), userID, sessionID)
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	raw, _ := json.Marshal(got.Files)
	want, _ := json.Marshal(files)
	if string(raw) != string(want) {
		t.Fatalf("files tra ve %s, muon %s", raw, want)
	}
}

func TestWhiteboardSnapshot_SnapshotCuKhongCoFilesTraMapRong(t *testing.T) {
	repo := &memoryWhiteboardRepo{saved: &model.WhiteboardSnapshot{SnapshotData: `{"elements":[],"app_state":{}}`, Version: 1}}
	svc := newMemoryWhiteboardService(repo)

	got, err := svc.GetSnapshot(context.Background(), uuid.New(), uuid.New())
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if m, ok := got.Files.(map[string]any); !ok || len(m) != 0 {
		t.Fatalf("snapshot cu phai tra files la map rong, nhan %#v", got.Files)
	}
}

func TestWhiteboardSnapshot_BangTrangChuaLuuTraFilesRong(t *testing.T) {
	svc := newMemoryWhiteboardService(&memoryWhiteboardRepo{})
	got, err := svc.GetSnapshot(context.Background(), uuid.New(), uuid.New())
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if m, ok := got.Files.(map[string]any); !ok || len(m) != 0 {
		t.Fatalf("chua luu phai tra files la map rong, nhan %#v", got.Files)
	}
}
