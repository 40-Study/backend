package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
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

const testFilesPrefix = "https://cdn.test/images"

func newMemoryWhiteboardService(repo *memoryWhiteboardRepo) *WhiteboardService {
	svc := NewWhiteboardService(repo, &fakeSessionRepoForWhiteboard{session: &model.LivestreamSession{}}, nil, &fakeLivestreamSvcForWhiteboard{})
	svc.SetFilesURLPrefix(testFilesPrefix + "/")
	return svc
}

func TestWhiteboardSnapshot_FilesDuocLuuVaTraLai(t *testing.T) {
	repo := &memoryWhiteboardRepo{}
	svc := newMemoryWhiteboardService(repo)
	sessionID, userID := uuid.New(), uuid.New()

	files := map[string]dto.WhiteboardFileDTO{"img1": {ID: "img1", MimeType: "image/png", Created: 1700000000000, DataURL: testFilesPrefix + "/whiteboard/img1.png"}}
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
	// So sánh theo giá trị JSON (thứ tự khoá không quan trọng).
	var gotFiles, wantFiles map[string]any
	raw, _ := json.Marshal(got.Files)
	want, _ := json.Marshal(files)
	_ = json.Unmarshal(raw, &gotFiles)
	_ = json.Unmarshal(want, &wantFiles)
	if !reflect.DeepEqual(gotFiles, wantFiles) {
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

func saveWithFiles(t *testing.T, svc *WhiteboardService, files map[string]dto.WhiteboardFileDTO) error {
	t.Helper()
	return svc.SaveSnapshot(context.Background(), uuid.New(), dto.WhiteboardSnapshotDTO{SessionID: uuid.NewString(), Files: files})
}

func TestWhiteboardSnapshot_FilesKhongHopLeBiTuChoi(t *testing.T) {
	ok := dto.WhiteboardFileDTO{ID: "a", MimeType: "image/png", DataURL: testFilesPrefix + "/a.png"}
	cases := map[string]dto.WhiteboardFileDTO{
		"mimeType khong phai anh": {ID: "a", MimeType: "text/html", DataURL: ok.DataURL},
		"mimeType rong":           {ID: "a", DataURL: ok.DataURL},
		"url ngoai he thong":      {ID: "a", MimeType: "image/png", DataURL: "https://evil.example/track.png"},
		"javascript url":          {ID: "a", MimeType: "image/png", DataURL: "javascript:alert(1)"},
		"data url":                {ID: "a", MimeType: "image/png", DataURL: "data:image/png;base64,AAAA"},
		"url rong":                {ID: "a", MimeType: "image/png"},
		"tien to giong host khac": {ID: "a", MimeType: "image/png", DataURL: testFilesPrefix + ".evil.example/a.png"},
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			repo := &memoryWhiteboardRepo{}
			err := saveWithFiles(t, newMemoryWhiteboardService(repo), map[string]dto.WhiteboardFileDTO{"a": f})
			if !errors.Is(err, ErrWhiteboardInvalidFile) {
				t.Fatalf("err = %v, muon ErrWhiteboardInvalidFile", err)
			}
			if repo.saved != nil {
				t.Fatal("snapshot khong hop le khong duoc luu")
			}
		})
	}
}

func TestWhiteboardSnapshot_QuaNhieuFilesBiTuChoi(t *testing.T) {
	build := func(n int) map[string]dto.WhiteboardFileDTO {
		m := map[string]dto.WhiteboardFileDTO{}
		for i := 0; i < n; i++ {
			id := fmt.Sprintf("f%d", i)
			m[id] = dto.WhiteboardFileDTO{ID: id, MimeType: "image/jpeg", DataURL: testFilesPrefix + "/" + id + ".jpg"}
		}
		return m
	}
	if err := saveWithFiles(t, newMemoryWhiteboardService(&memoryWhiteboardRepo{}), build(200)); err != nil {
		t.Fatalf("200 anh phai duoc nhan, nhan loi %v", err)
	}
	err := saveWithFiles(t, newMemoryWhiteboardService(&memoryWhiteboardRepo{}), build(201))
	if !errors.Is(err, ErrWhiteboardTooManyFiles) {
		t.Fatalf("err = %v, muon ErrWhiteboardTooManyFiles", err)
	}
}

func TestWhiteboardSnapshot_KhongFilesVanLuuDuoc(t *testing.T) {
	repo := &memoryWhiteboardRepo{}
	if err := saveWithFiles(t, newMemoryWhiteboardService(repo), nil); err != nil {
		t.Fatalf("snapshot khong co files phai luu duoc: %v", err)
	}
	if repo.saved == nil {
		t.Fatal("snapshot phai duoc luu")
	}
}

func TestWhiteboardSnapshot_ChuaCauHinhTienToThiTuChoiMoiAnh(t *testing.T) {
	svc := NewWhiteboardService(&memoryWhiteboardRepo{}, &fakeSessionRepoForWhiteboard{session: &model.LivestreamSession{}}, nil, &fakeLivestreamSvcForWhiteboard{})
	err := saveWithFiles(t, svc, map[string]dto.WhiteboardFileDTO{"a": {ID: "a", MimeType: "image/png", DataURL: testFilesPrefix + "/a.png"}})
	if !errors.Is(err, ErrWhiteboardInvalidFile) {
		t.Fatalf("err = %v, muon ErrWhiteboardInvalidFile", err)
	}
}
