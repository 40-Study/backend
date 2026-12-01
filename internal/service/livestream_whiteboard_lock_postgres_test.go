package service

// Bảng trắng khi khoá và lưu đồng thời (Postgres thật): instructor khoá phát được; học sinh lưu bị ErrWhiteboardLocked;
// admin hệ thống (không phải thành viên lớp) giám sát được; hai lần lưu đầu đồng thời đều thành công.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func (f *liveRoomFixture) whiteboard() *WhiteboardService {
	return NewWhiteboardService(repository.NewWhiteboardRepository(f.db), repository.NewLivestreamRepository(f.db), nil, f.svc)
}

func snapshotReq(s model.LivestreamSession, mark int) dto.WhiteboardSnapshotDTO {
	return dto.WhiteboardSnapshotDTO{SessionID: s.ID.String(), Elements: []any{mark}, AppState: map[string]any{}}
}

func TestWhiteboardLocked_InstructorBroadcastsAndStudentCannotSave(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, true)
	wb := f.whiteboard()

	if err := wb.BroadcastEvent(ctx, f.instructor, s.ID, dto.WhiteboardEventDTO{Type: "draw", Action: "add"}, f.lk); err != nil {
		t.Fatalf("instructor khoá phát khi bảng khoá: %v", err)
	}
	if p := f.lk.nextPacket(t); p.Topic != "whiteboard" {
		t.Fatalf("topic = %s", p.Topic)
	}

	if err := wb.SaveSnapshot(ctx, f.student, snapshotReq(s, 1)); !errors.Is(err, ErrWhiteboardLocked) {
		t.Fatalf("học sinh lưu khi bảng khoá: err = %v, muốn ErrWhiteboardLocked", err)
	}
	if err := wb.SaveSnapshot(ctx, f.instructor, snapshotReq(s, 2)); err != nil {
		t.Fatalf("instructor lưu khi bảng khoá: %v", err)
	}
}

func TestWhiteboardLocked_SystemAdminSupervisesBoard(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, true)
	admin := f.user("Quản Trị Hệ Thống")
	wb := f.whiteboard()
	ev := dto.WhiteboardEventDTO{Type: "draw", Action: "add"}

	if err := wb.BroadcastEvent(ctx, admin, s.ID, ev, f.lk); !IsForbiddenErr(err) {
		t.Fatalf("chưa nối kiểm admin: err = %v, muốn 403", err)
	}
	wb.SetAdminCheck(func(_ context.Context, id uuid.UUID) bool { return id == admin })
	if err := wb.BroadcastEvent(ctx, admin, s.ID, ev, f.lk); err != nil {
		t.Fatalf("admin phát khi bảng khoá: %v", err)
	}
	f.lk.nextPacket(t)
	if err := wb.SaveSnapshot(ctx, admin, snapshotReq(s, 1)); err != nil {
		t.Fatalf("admin lưu khi bảng khoá: %v", err)
	}
	// Kiểm admin không mở cho người khác.
	if err := wb.SaveSnapshot(ctx, f.student, snapshotReq(s, 2)); !errors.Is(err, ErrWhiteboardLocked) {
		t.Fatalf("học sinh: err = %v, muốn ErrWhiteboardLocked", err)
	}
}

func TestWhiteboardSaveSnapshot_ConcurrentFirstSavesBothSucceed(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	wb := f.whiteboard()
	for round := 0; round < 5; round++ {
		s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
		start := make(chan struct{})
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i, who := range []uuid.UUID{f.host, f.student} {
			wg.Add(1)
			go func(i int, who uuid.UUID) {
				defer wg.Done()
				<-start
				errs[i] = wb.SaveSnapshot(ctx, who, snapshotReq(s, i))
			}(i, who)
		}
		close(start)
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("vòng %d, lần lưu %d: %v", round, i, err)
			}
		}
		got, err := wb.GetSnapshot(ctx, f.host, s.ID)
		if err != nil || got.Version != 2 {
			t.Fatalf("vòng %d: version = %v (%v), muốn 2", round, got, err)
		}
	}
}

// Snapshot đã xoá mềm: lưu lại thành bản mới (version 1, đọc được), không đụng unique index.
func TestWhiteboardSaveSnapshot_AfterDeleteStartsOver(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	wb := f.whiteboard()
	repo := repository.NewWhiteboardRepository(f.db)
	for i := 0; i < 2; i++ {
		if err := wb.SaveSnapshot(ctx, f.host, snapshotReq(s, i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.DeleteSnapshot(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	if err := wb.SaveSnapshot(ctx, f.host, snapshotReq(s, 9)); err != nil {
		t.Fatalf("lưu sau khi xoá: %v", err)
	}
	got, err := wb.GetSnapshot(ctx, f.host, s.ID)
	if err != nil || got.Version != 1 || got.ID == uuid.Nil {
		t.Fatalf("sau khi xoá rồi lưu: %+v (%v), muốn version 1", got, err)
	}
}
