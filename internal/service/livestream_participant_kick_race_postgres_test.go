package service

// Kick xen vào giữa các bước của Join, và kick người chưa từng vào, trên Postgres THẬT. Các cuộc đua được dựng tất định:
// gọi từng bước repo/service đúng thứ tự xấu, hoặc cho Join đọc một bản chụp cũ của dòng (đọc trước kick, ghi sau kick).
// Đỏ khi: Join ghi cả dòng đã đọc (xoá dấu kick), SetRejoined/UpdateRole không kiểm số dòng được cập nhật (cấp token cho
// người vừa bị kick), Kick ngắt LiveKit trước khi ghi dấu kick, hoặc kick người chưa có dòng không để lại dấu.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// staleLookupRepo: GetBySessionAndUser trả bản chụp cũ (nil = chưa có dòng) trong lần gọi đầu, các lần sau đọc thật.
type staleLookupRepo struct {
	*repository.ParticipantRepository
	snapshot *model.Participant
	used     bool
}

func (r *staleLookupRepo) GetBySessionAndUser(ctx context.Context, sessionID, userID uuid.UUID) (*model.Participant, error) {
	if !r.used {
		r.used = true
		return r.snapshot, nil
	}
	return r.ParticipantRepository.GetBySessionAndUser(ctx, sessionID, userID)
}

// joinThenLeave đưa học sinh vào phòng rồi ra, trả dòng participants của họ (đã rời, chưa kick).
func joinThenLeave(t *testing.T, f *liveRoomFixture, s model.LivestreamSession) model.Participant {
	t.Helper()
	ctx := context.Background()
	if _, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Leave(ctx, s.ID, f.student); err != nil {
		t.Fatal(err)
	}
	return onlyParticipantRow(t, f, s.ID, f.student)
}

// Kick xen vào giữa lúc Join đã đọc dòng và lúc nó ghi: các ghi của Join không được xoá dấu kick.
func TestKickBetweenJoinReadAndWrite_IsNotUndone_Postgres(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	repo := repository.NewParticipantRepository(f.db)
	before := joinThenLeave(t, f, s)

	read, err := repo.GetBySessionAndUser(ctx, s.ID, f.student) // Join đọc: chưa kick
	if err != nil || read == nil || read.IsKicked {
		t.Fatalf("đọc trước kick: %+v err=%v", read, err)
	}
	if err := f.svc.KickParticipant(ctx, f.host, false, s.ID, f.student); err != nil { // kick chen vào
		t.Fatal(err)
	}
	kicked := onlyParticipantRow(t, f, s.ID, f.student)

	if applied, err := repo.UpdateRole(ctx, read.ID, model.ParticipantRoleTeacher); err != nil || applied {
		t.Fatalf("UpdateRole sau kick: applied=%v err=%v, muốn false", applied, err)
	}
	if applied, err := repo.SetRejoined(ctx, read.ID); err != nil || applied {
		t.Fatalf("SetRejoined sau kick: applied=%v err=%v, muốn false", applied, err)
	}
	after := onlyParticipantRow(t, f, s.ID, f.student)
	if !after.IsKicked || after.IsActive || after.Role != before.Role || after.KickedAt == nil || !after.KickedAt.Equal(*kicked.KickedAt) {
		t.Fatalf("dấu kick bị đè: trước %+v, sau %+v", kicked, after)
	}
}

// SetRejoined không cập nhật dòng nào vì dòng vừa bị kick sau lần đọc của Join: Join phải từ chối và không cấp token.
func TestJoin_RowKickedAfterRead_ReturnsKicked_Postgres(t *testing.T) {
	for _, tc := range []struct {
		name         string
		staleRole    model.ParticipantRole // vai trong bản chụp cũ; khác vai suy ra (student) thì Join đi qua nhánh đổi vai
		wantRoleKept model.ParticipantRole
	}{
		{"khong doi vai", model.ParticipantRoleStudent, model.ParticipantRoleStudent},
		{"doi vai", model.ParticipantRoleViewer, model.ParticipantRoleStudent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLiveRoomFixture(t)
			ctx := context.Background()
			s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
			stale := joinThenLeave(t, f, s) // bản chụp: đã rời, chưa kick
			stale.Role = tc.staleRole
			if err := f.svc.KickParticipant(ctx, f.host, false, s.ID, f.student); err != nil {
				t.Fatal(err)
			}
			kicked := onlyParticipantRow(t, f, s.ID, f.student)
			tokens := f.lk.tokenCount()

			f.svc.participantRepo = &staleLookupRepo{ParticipantRepository: repository.NewParticipantRepository(f.db), snapshot: &stale}
			if _, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{}); !errors.Is(err, ErrParticipantKicked) {
				t.Fatalf("Join trên dòng vừa bị kick: err=%v, muốn ErrParticipantKicked", err)
			}
			if got := f.lk.tokenCount(); got != tokens {
				t.Fatalf("đã cấp %d token cho người bị kick", got-tokens)
			}
			after := onlyParticipantRow(t, f, s.ID, f.student)
			if !after.IsKicked || after.IsActive || after.Role != tc.wantRoleKept || !after.KickedAt.Equal(*kicked.KickedAt) {
				t.Fatalf("Join làm đổi dòng đã kick: trước %+v, sau %+v", kicked, after)
			}
		})
	}
}

// Kick người chưa từng vào: có sẵn một dòng đã kick (vai học sinh) nên Join sau đó bị chặn; kick lần hai giữ nguyên mốc.
func TestKickBeforeEverJoined_BlocksJoin_Postgres(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)

	if err := f.svc.KickParticipant(ctx, f.host, false, s.ID, f.student); err != nil {
		t.Fatal(err)
	}
	row := onlyParticipantRow(t, f, s.ID, f.student)
	if !row.IsKicked || row.IsActive || row.KickedAt == nil || row.LeftAt == nil || row.Role != model.ParticipantRoleStudent || row.JoinedAt.IsZero() {
		t.Fatalf("dòng kick sẵn: %+v", row)
	}
	if _, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{}); !errors.Is(err, ErrParticipantKicked) {
		t.Fatalf("Join sau kick sẵn: err=%v, muốn ErrParticipantKicked", err)
	}
	if f.lk.tokenCount() != 0 {
		t.Fatal("không được cấp token cho người đã bị kick sẵn")
	}
	if err := f.svc.EnsureSessionMember(ctx, s.ID, f.student); !errors.Is(err, ErrParticipantKicked) {
		t.Fatalf("EnsureSessionMember: err=%v, muốn ErrParticipantKicked", err)
	}
	if err := f.svc.Leave(ctx, s.ID, f.student); !errors.Is(err, ErrParticipantNotFound) {
		t.Fatalf("Leave của người bị kick sẵn: err=%v, muốn ErrParticipantNotFound", err)
	}
	if err := f.svc.KickParticipant(ctx, f.host, false, s.ID, f.student); err != nil {
		t.Fatal(err)
	}
	if again := onlyParticipantRow(t, f, s.ID, f.student); again.ID != row.ID || !again.KickedAt.Equal(*row.KickedAt) {
		t.Fatalf("kick lần hai đổi dòng: %+v -> %+v", row, again)
	}
	// Người khác không bị ảnh hưởng.
	if _, err := f.svc.Join(ctx, s.ID, f.teacher, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatalf("giáo viên vào phòng: %v", err)
	}
}

// Kick không thấy dòng (Join đồng thời vừa tạo nó): CreateIfAbsent thua nên đánh dấu dòng đang có, không tạo dòng thứ hai.
func TestKickLosingInsertRace_MarksExistingRow_Postgres(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	if _, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatal(err)
	}
	f.svc.participantRepo = &staleLookupRepo{ParticipantRepository: repository.NewParticipantRepository(f.db), snapshot: nil}

	if err := f.svc.KickParticipant(ctx, f.host, false, s.ID, f.student); err != nil {
		t.Fatal(err)
	}
	if row := onlyParticipantRow(t, f, s.ID, f.student); !row.IsKicked || row.IsActive || row.LeftAt == nil || row.KickedAt == nil {
		t.Fatalf("dòng đang có mặt phải được đánh dấu kick: %+v", row)
	}
}

// removeHookLivekit chạy hook ngay trước RemoveParticipant để quan sát DB tại thời điểm ngắt LiveKit.
type removeHookLivekit struct {
	*roomLivekit
	onRemove func()
}

func (l *removeHookLivekit) RemoveParticipant(ctx context.Context, room, identity string) error {
	l.onRemove()
	return l.roomLivekit.RemoveParticipant(ctx, room, identity)
}

// Dấu kick phải có trong DB trước khi LiveKit ngắt kết nối, không thì người bị đá gọi Join ngay và nhận token mới.
func TestKick_MarksDatabaseBeforeRemovingFromLivekit_Postgres(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	if _, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatal(err)
	}
	removed := false
	f.svc.livekitSvc = &removeHookLivekit{roomLivekit: f.lk, onRemove: func() {
		removed = true
		if row := onlyParticipantRow(t, f, s.ID, f.student); !row.IsKicked {
			t.Errorf("LiveKit ngắt kết nối khi DB chưa có dấu kick: %+v", row)
		}
		if _, err := f.svc.Join(ctx, s.ID, f.student, false, dto.JoinLivestreamDTO{}); !errors.Is(err, ErrParticipantKicked) {
			t.Errorf("Join đúng lúc LiveKit ngắt kết nối: err=%v, muốn ErrParticipantKicked", err)
		}
	}}

	if err := f.svc.KickParticipant(ctx, f.host, false, s.ID, f.student); err != nil {
		t.Fatal(err)
	}
	if !removed {
		t.Fatal("KickParticipant không gọi RemoveParticipant")
	}
}
