package service

// Khoá bảng vẽ (bug "khoá bảng làm hỏng giơ tay, chat, xin share của học sinh"): khoá/mở bảng chỉ
// ghi metadata phòng + Settings, KHÔNG được đụng grant LiveKit của ai. Trước đây LockWhiteboard tắt
// CanPublishData của mọi học sinh, nên cả kênh dữ liệu (giơ tay, xin chia sẻ màn hình, xin rời lớp,
// chat realtime, bảng ghi chú chung) chết im lặng khi bảng khoá.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	livekit "github.com/livekit/protocol/livekit"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

type fakeLivekitSvcLock struct {
	fakeLivekitSvcJoin
	metadata  []string
	listCalls int
}

func (f *fakeLivekitSvcLock) UpdateRoomMetadata(ctx context.Context, roomName string, req dto.UpdateRoomMetadataDTO) (*livekit.Room, error) {
	f.metadata = append(f.metadata, req.Metadata)
	return &livekit.Room{Name: roomName, Metadata: req.Metadata}, nil
}

// GetRoom: LockWhiteboard gộp vào metadata hiện có của phòng (giữ các khoá khác như ai_notes) nên cần đọc phòng trước.
func (f *fakeLivekitSvcLock) GetRoom(ctx context.Context, roomName string) (*livekit.Room, error) {
	meta := ""
	if n := len(f.metadata); n > 0 {
		meta = f.metadata[n-1]
	}
	return &livekit.Room{Name: roomName, Metadata: meta}, nil
}

func (f *fakeLivekitSvcLock) ListParticipants(ctx context.Context, roomName string) ([]*livekit.ParticipantInfo, error) {
	f.listCalls++
	return []*livekit.ParticipantInfo{{Identity: uuid.NewString()}}, nil
}

type fakeLivestreamRepoLock struct {
	fakeLivestreamRepoJoin
	updated []model.LivestreamSettings
}

func (f *fakeLivestreamRepoLock) Update(ctx context.Context, session *model.LivestreamSession) error {
	f.updated = append(f.updated, session.Settings)
	return nil
}

func newLockFixture(classRepo *fakeClassRepoJoin) (*LivestreamService, *fakeLivestreamRepoLock, *fakeLivekitSvcLock, *model.LivestreamSession) {
	session := &model.LivestreamSession{
		BaseModel: model.BaseModel{ID: uuid.New()},
		HostID:    uuid.New(),
		ClassID:   uuid.New(),
		RoomName:  "room-lock",
	}
	if classRepo.class == nil {
		classRepo.class = &model.Class{BaseModel: model.BaseModel{ID: session.ClassID}}
	}
	repo := &fakeLivestreamRepoLock{fakeLivestreamRepoJoin: fakeLivestreamRepoJoin{session: session}}
	lk := &fakeLivekitSvcLock{}
	svc := newLivestreamServiceForJoin(classRepo, &fakeCourseRepoJoin{}, repo, &fakeParticipantRepoJoin{}, lk)
	return svc, repo, lk, session
}

func TestLockWhiteboard_KhongDoiGrantLiveKitCuaAi(t *testing.T) {
	for _, locked := range []bool{true, false} {
		svc, repo, lk, session := newLockFixture(&fakeClassRepoJoin{})
		if err := svc.LockWhiteboard(context.Background(), session.HostID, false, session.ID, locked); err != nil {
			t.Fatalf("locked=%v: khong mong doi loi: %v", locked, err)
		}
		if lk.updateCalls != 0 {
			t.Errorf("locked=%v: UpdateParticipant duoc goi %d lan, muon 0 (khoa bang khong tat kenh du lieu cua hoc sinh)", locked, lk.updateCalls)
		}
		if lk.listCalls != 0 {
			t.Errorf("locked=%v: ListParticipants duoc goi %d lan, muon 0", locked, lk.listCalls)
		}
		if len(lk.metadata) != 1 {
			t.Fatalf("locked=%v: UpdateRoomMetadata duoc goi %d lan, muon 1", locked, len(lk.metadata))
		}
		var meta model.LivestreamSettings
		if err := json.Unmarshal([]byte(lk.metadata[0]), &meta); err != nil {
			t.Fatalf("metadata khong phai JSON settings: %v", err)
		}
		if meta.WhiteboardLocked != locked {
			t.Errorf("metadata whiteboard_locked = %v, muon %v", meta.WhiteboardLocked, locked)
		}
		if len(repo.updated) != 1 || repo.updated[0].WhiteboardLocked != locked {
			t.Errorf("Settings luu DB = %+v, muon WhiteboardLocked=%v", repo.updated, locked)
		}
	}
}

// GV phu (teacher_classes, ke ca role "assistant") la nguoi quan ly lop -> khoa duoc bang.
func TestLockWhiteboard_GiaoVienDongDayCuaLop_DuocKhoa(t *testing.T) {
	svc, _, lk, session := newLockFixture(&fakeClassRepoJoin{isTeacher: true})
	if err := svc.LockWhiteboard(context.Background(), uuid.New(), false, session.ID, true); err != nil {
		t.Fatalf("GV dong day khoa bang: err = %v, muon nil", err)
	}
	if len(lk.metadata) != 1 {
		t.Fatalf("UpdateRoomMetadata duoc goi %d lan, muon 1", len(lk.metadata))
	}
}

// Hoc sinh (khong quan ly lop) khong khoa duoc bang, va khong cham toi LiveKit.
func TestLockWhiteboard_HocSinh_BiTuChoi(t *testing.T) {
	svc, repo, lk, session := newLockFixture(&fakeClassRepoJoin{isStudent: true, relatedFlag: true})
	if err := svc.LockWhiteboard(context.Background(), uuid.New(), false, session.ID, true); err == nil {
		t.Fatal("hoc sinh khoa bang: err = nil, muon loi uy quyen")
	}
	if len(lk.metadata) != 0 || len(repo.updated) != 0 {
		t.Errorf("hoc sinh bi tu choi nhung van ghi metadata=%v / settings=%v", lk.metadata, repo.updated)
	}
}
