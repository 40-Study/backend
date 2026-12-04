package service

// Ảnh chèn vào bảng vẽ phải được lưu cùng snapshot (map fileId -> URL ảnh đã tải lên) để tải lại
// phòng không mất ảnh; dữ liệu base64/scheme lạ bị bỏ để snapshot không phình và client khác không
// tải theo URL nguy hiểm.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type memWhiteboardRepo struct {
	repository.WhiteboardRepositoryInterface
	saved *model.WhiteboardSnapshot
}

func (m *memWhiteboardRepo) GetSnapshot(ctx context.Context, sessionID uuid.UUID) (*model.WhiteboardSnapshot, error) {
	return m.saved, nil
}

func (m *memWhiteboardRepo) SaveSnapshot(ctx context.Context, snapshot *model.WhiteboardSnapshot) error {
	snapshot.SavedAt = time.Now()
	m.saved = snapshot
	return nil
}

func TestWhiteboardSnapshot_LuuVaTraLaiAnh(t *testing.T) {
	repo := &memWhiteboardRepo{}
	s := NewWhiteboardService(repo, &fakeSessionRepoForWhiteboard{}, nil, &fakeLivestreamSvcForWhiteboard{})
	sessionID := uuid.New()

	var files any
	if err := json.Unmarshal([]byte(`{
		"img1": {"id": "img1", "mimeType": "image/png", "dataURL": "https://cdn.example/images/a.png", "created": 1733400000000},
		"b64":  {"id": "b64", "mimeType": "image/png", "dataURL": "data:image/png;base64,AAAA"},
		"js":   {"id": "js", "mimeType": "image/png", "dataURL": "javascript:alert(1)"},
		"doc":  {"id": "doc", "mimeType": "application/pdf", "dataURL": "https://cdn.example/a.pdf"},
		"lech": {"id": "khac", "mimeType": "image/png", "dataURL": "https://cdn.example/b.png"},
		"sai":  "khong phai object"
	}`), &files); err != nil {
		t.Fatal(err)
	}
	req := dto.WhiteboardSnapshotDTO{SessionID: sessionID.String(), Elements: []any{map[string]any{"id": "e1", "type": "image", "fileId": "img1"}}, Files: files}
	if err := s.SaveSnapshot(context.Background(), uuid.New(), req); err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}

	got, err := s.GetSnapshot(context.Background(), uuid.New(), sessionID)
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if len(got.Files) != 1 {
		t.Fatalf("muốn giữ đúng 1 ảnh hợp lệ, nhận %d: %+v", len(got.Files), got.Files)
	}
	want := dto.WhiteboardFileDTO{ID: "img1", MimeType: "image/png", DataURL: "https://cdn.example/images/a.png", Created: 1733400000000}
	if got.Files["img1"] != want {
		t.Errorf("ảnh nhận lại = %+v, muốn %+v", got.Files["img1"], want)
	}
}

func TestWhiteboardSnapshot_KhongCoAnh_TraMapRong(t *testing.T) {
	repo := &memWhiteboardRepo{}
	s := NewWhiteboardService(repo, &fakeSessionRepoForWhiteboard{}, nil, &fakeLivestreamSvcForWhiteboard{})
	sessionID := uuid.New()

	// Chưa lưu lần nào.
	got, err := s.GetSnapshot(context.Background(), uuid.New(), sessionID)
	if err != nil || got.Files == nil || len(got.Files) != 0 {
		t.Fatalf("chưa có snapshot: files=%v err=%v, muốn map rỗng", got.Files, err)
	}

	// Client cũ không gửi files, snapshot cũ không có khoá "files".
	if err := s.SaveSnapshot(context.Background(), uuid.New(), dto.WhiteboardSnapshotDTO{SessionID: sessionID.String(), Elements: []any{}}); err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}
	repo.saved.SnapshotData = `{"elements":[],"app_state":null}`
	got, err = s.GetSnapshot(context.Background(), uuid.New(), sessionID)
	if err != nil || got.Files == nil || len(got.Files) != 0 {
		t.Fatalf("snapshot cũ: files=%v err=%v, muốn map rỗng", got.Files, err)
	}
}
