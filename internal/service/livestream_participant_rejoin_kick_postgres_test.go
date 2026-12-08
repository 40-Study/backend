package service

// Người rời phòng và người bị kick trên Postgres THẬT: cả hai đều có is_active=false, nên tra participant theo
// (phiên, người) phải thấy dòng bất kể is_active. Đỏ khi: tra lại lọc is_active (người bị kick vào lại/chat/ghi bảng
// được, mỗi lần vào lại sinh thêm một dòng), hoặc Join tạo dòng không an toàn khi hai request đến cùng lúc.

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

func participantRows(t *testing.T, f *liveRoomFixture, sessionID, userID uuid.UUID) []model.Participant {
	t.Helper()
	var rows []model.Participant
	if err := f.db.Where("session_id = ? AND user_id = ?", sessionID, userID).Order("created_at").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

func onlyParticipantRow(t *testing.T, f *liveRoomFixture, sessionID, userID uuid.UUID) model.Participant {
	t.Helper()
	rows := participantRows(t, f, sessionID, userID)
	if len(rows) != 1 {
		t.Fatalf("muốn đúng 1 dòng participants cho (phiên, người), có %d: %+v", len(rows), rows)
	}
	return rows[0]
}

func TestKickedStudent_CannotRejoinChatOrWriteBoard_Postgres(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	chat := NewChatService(repository.NewChatMessageRepository(f.db), repository.NewAnalyticsRepository(f.db),
		repository.NewLivestreamRepository(f.db), f.lk, f.svc)
	wb := NewWhiteboardService(repository.NewWhiteboardRepository(f.db), repository.NewLivestreamRepository(f.db), nil, f.svc)
	joinDTO := dto.JoinLivestreamDTO{}

	if _, err := f.svc.Join(ctx, s.ID, f.student, false, joinDTO); err != nil {
		t.Fatal(err)
	}
	if _, err := chat.SendMessage(ctx, f.student, dto.SendChatMessageDTO{SessionID: s.ID.String(), Message: "trước khi bị kick"}); err != nil {
		t.Fatalf("chat trước khi bị kick: %v", err)
	}
	if err := f.svc.KickParticipant(ctx, f.host, false, s.ID, f.student); err != nil {
		t.Fatal(err)
	}
	row := onlyParticipantRow(t, f, s.ID, f.student)
	if !row.IsKicked || row.IsActive || row.LeftAt == nil || row.KickedAt == nil {
		t.Fatalf("sau kick: %+v", row)
	}

	if _, err := f.svc.Join(ctx, s.ID, f.student, false, joinDTO); !errors.Is(err, ErrParticipantKicked) {
		t.Fatalf("Join sau kick: err=%v, muốn ErrParticipantKicked", err)
	}
	if _, err := chat.SendMessage(ctx, f.student, dto.SendChatMessageDTO{SessionID: s.ID.String(), Message: "vẫn chat được?"}); !errors.Is(err, ErrParticipantKicked) {
		t.Fatalf("chat sau kick: err=%v, muốn ErrParticipantKicked", err)
	}
	if _, err := chat.GetMessages(ctx, f.student, s.ID, 1, 10); !errors.Is(err, ErrParticipantKicked) {
		t.Fatalf("đọc chat sau kick: err=%v, muốn ErrParticipantKicked", err)
	}
	snap := dto.WhiteboardSnapshotDTO{SessionID: s.ID.String(), Elements: []any{1}, AppState: map[string]any{}}
	if err := wb.SaveSnapshot(ctx, f.student, snap); !errors.Is(err, ErrParticipantKicked) {
		t.Fatalf("ghi bảng sau kick: err=%v, muốn ErrParticipantKicked", err)
	}
	ev := dto.WhiteboardEventDTO{Type: "draw", Action: "add", Payload: `{"x":1}`}
	if err := wb.BroadcastEvent(ctx, f.student, s.ID, ev, f.lk); !errors.Is(err, ErrParticipantKicked) {
		t.Fatalf("phát sự kiện bảng sau kick: err=%v, muốn ErrParticipantKicked", err)
	}
	if _, err := f.svc.GetByID(ctx, f.student, false, s.ID); !errors.Is(err, ErrParticipantKicked) {
		t.Fatalf("GetByID sau kick: err=%v, muốn ErrParticipantKicked", err)
	}
	if _, _, err := f.svc.GetParticipants(ctx, f.student, false, s.ID, 1, 10); !errors.Is(err, ErrParticipantKicked) {
		t.Fatalf("danh sách người tham gia sau kick: err=%v, muốn ErrParticipantKicked", err)
	}
	if err := f.svc.EnsureSessionMember(ctx, s.ID, f.student); !errors.Is(err, ErrParticipantKicked) {
		t.Fatalf("EnsureSessionMember sau kick: err=%v, muốn ErrParticipantKicked", err)
	}
	// Người bị kick không còn ở trong phòng nên Leave không còn việc gì làm, và không được xoá dấu kick.
	if err := f.svc.Leave(ctx, s.ID, f.student); err == nil {
		t.Fatal("Leave của người đã bị kick phải báo không tìm thấy người tham gia")
	}
	if after := onlyParticipantRow(t, f, s.ID, f.student); !after.IsKicked || after.LeftAt == nil || !after.LeftAt.Equal(*row.LeftAt) {
		t.Fatalf("Leave làm đổi dòng đã kick: trước %+v, sau %+v", row, after)
	}
	// Người khác trong lớp không bị ảnh hưởng.
	if _, err := f.svc.Join(ctx, s.ID, f.teacher, false, joinDTO); err != nil {
		t.Fatalf("giáo viên vào phòng: %v", err)
	}
}

func TestKickAfterLeave_StillBlocksRejoin_Postgres(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)

	if _, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Leave(ctx, s.ID, f.student); err != nil {
		t.Fatal(err)
	}
	// Kick người vừa rời phòng: dòng đã is_active=false vẫn phải được đánh dấu kick.
	if err := f.svc.KickParticipant(ctx, f.host, false, s.ID, f.student); err != nil {
		t.Fatal(err)
	}
	if row := onlyParticipantRow(t, f, s.ID, f.student); !row.IsKicked {
		t.Fatalf("kick người đã rời không ghi is_kicked: %+v", row)
	}
	if _, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{}); !errors.Is(err, ErrParticipantKicked) {
		t.Fatalf("Join sau khi bị kick lúc đã rời: err=%v, muốn ErrParticipantKicked", err)
	}
}

func TestLeftStudent_RejoinsOnSameRow_Postgres(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)

	if _, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatal(err)
	}
	first := onlyParticipantRow(t, f, s.ID, f.student)
	for i := 0; i < 3; i++ {
		if err := f.svc.Leave(ctx, s.ID, f.student); err != nil {
			t.Fatal(err)
		}
		if left := onlyParticipantRow(t, f, s.ID, f.student); left.IsActive || left.LeftAt == nil {
			t.Fatalf("lần rời %d: %+v", i+1, left)
		}
		if _, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
			t.Fatalf("vào lại lần %d: %v", i+1, err)
		}
		back := onlyParticipantRow(t, f, s.ID, f.student)
		if back.ID != first.ID || !back.IsActive || back.LeftAt != nil || back.IsKicked {
			t.Fatalf("vào lại lần %d phải dùng lại dòng %s và xoá left_at: %+v", i+1, first.ID, back)
		}
	}
}

// Rời hai lần liên tiếp: lần hai không tìm thấy người đang có mặt và không được dời mốc rời của lần một.
func TestLeaveTwice_KeepsFirstLeftAt_Postgres(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)

	if _, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Leave(ctx, s.ID, f.student); err != nil {
		t.Fatal(err)
	}
	left := onlyParticipantRow(t, f, s.ID, f.student)
	time.Sleep(20 * time.Millisecond)
	if err := f.svc.Leave(ctx, s.ID, f.student); err == nil {
		t.Fatal("rời lần hai phải báo không tìm thấy người tham gia")
	}
	if again := onlyParticipantRow(t, f, s.ID, f.student); !again.LeftAt.Equal(*left.LeftAt) {
		t.Fatalf("left_at bị dời: %v -> %v", left.LeftAt, again.LeftAt)
	}
}

func TestConcurrentJoin_CreatesSingleRow_Postgres(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)

	const callers = 12
	var wg sync.WaitGroup
	errs := make([]error, callers)
	start := make(chan struct{})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, errs[i] = f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{})
		}(i)
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("Join đồng thời #%d: %v", i, err)
		}
	}
	if row := onlyParticipantRow(t, f, s.ID, f.student); !row.IsActive || row.LeftAt != nil {
		t.Fatalf("sau join đồng thời: %+v", row)
	}
}

// Sức chứa chỉ tính người đang có mặt: người đã rời không chiếm chỗ nhưng khi vào lại phải xin chỗ như người mới.
func TestCapacity_CountsOnlyActive_WithRejoin_Postgres(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 1, false)
	other := f.user("Học Sinh Thứ Hai")
	mustCreate(t, f.db, &model.StudentClass{StudentID: other, ClassID: f.classID, Status: "active"})
	join := func(u uuid.UUID) error {
		_, err := f.svc.Join(ctx, s.ID, u, false, dto.JoinLivestreamDTO{})
		return err
	}

	if err := join(f.student); err != nil {
		t.Fatal(err)
	}
	wantJoinConflict(t, join(other), JoinCodeSessionFull)
	if err := f.svc.Leave(ctx, s.ID, f.student); err != nil {
		t.Fatal(err)
	}
	if err := join(other); err != nil {
		t.Fatalf("chỗ đã trống: %v", err)
	}
	wantJoinConflict(t, join(f.student), JoinCodeSessionFull)
	if n := len(participantRows(t, f, s.ID, f.student)); n != 1 {
		t.Fatalf("bị từ chối vì đầy không được sinh thêm dòng: %d dòng", n)
	}
	if err := join(other); err != nil { // người đang có mặt vào lại (tải lại trang) không chiếm thêm chỗ
		t.Fatalf("người đang có mặt vào lại: %v", err)
	}
	var active int64
	if err := f.db.Model(&model.Participant{}).Where("session_id = ? AND is_active = true", s.ID).Count(&active).Error; err != nil || active != 1 {
		t.Fatalf("số người đang có mặt = %d (err=%v), muốn 1", active, err)
	}
}
