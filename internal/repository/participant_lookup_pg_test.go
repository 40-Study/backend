package repository

// GetBySessionAndUser trên Postgres THẬT: thấy dòng của người đã rời và người bị kick (is_active=false), và khi dữ liệu cũ
// còn dòng trùng thì kết quả xác định (ưu tiên dòng đã kick, rồi dòng mới nhất). Đỏ khi lọc lại is_active=true.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/database"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

func TestParticipantRepository_GetBySessionAndUser_SeesInactiveAndPicksDeterministically(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	ctx := context.Background()
	repo := NewParticipantRepository(db)

	mkUser := func() uuid.UUID {
		u := model.User{Email: uuid.NewString()[:8] + "@40study.test", PasswordHash: "x", UserName: "u-" + uuid.NewString()[:8], IsActive: true}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	host, left, kicked, dup, other := mkUser(), mkUser(), mkUser(), mkUser(), mkUser()
	class := model.Class{Name: "lop-" + uuid.NewString()[:8], Status: "active"}
	if err := db.Create(&class).Error; err != nil {
		t.Fatal(err)
	}
	session := model.LivestreamSession{Title: "Buổi", HostID: host, ClassID: class.ID, RoomName: uuid.NewString()}
	if err := db.Create(&session).Error; err != nil {
		t.Fatal(err)
	}
	add := func(userID uuid.UUID) *model.Participant {
		p := &model.Participant{SessionID: session.ID, UserID: userID, Role: model.ParticipantRoleStudent, IsActive: true}
		if err := repo.Create(ctx, p); err != nil {
			t.Fatal(err)
		}
		return p
	}

	pLeft := add(left)
	if err := repo.SetLeft(ctx, pLeft.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.GetBySessionAndUser(ctx, session.ID, left); err != nil || got == nil || got.ID != pLeft.ID || got.IsActive {
		t.Fatalf("người đã rời: got=%+v err=%v, muốn dòng %s với is_active=false", got, err, pLeft.ID)
	}
	pKicked := add(kicked)
	if err := repo.MarkKicked(ctx, pKicked.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.GetBySessionAndUser(ctx, session.ID, kicked); err != nil || got == nil || !got.IsKicked {
		t.Fatalf("người bị kick: got=%+v err=%v, muốn dòng is_kicked=true", got, err)
	}
	if got, err := repo.GetBySessionAndUser(ctx, session.ID, other); err != nil || got != nil {
		t.Fatalf("người chưa vào: got=%+v err=%v, muốn nil", got, err)
	}

	// Dữ liệu cũ còn dòng trùng (index chưa có): dòng kick thắng, không thì dòng mới nhất.
	if err := db.Exec(`DROP INDEX IF EXISTS uq_participants_session_user`).Error; err != nil {
		t.Fatal(err)
	}
	old := add(dup)
	if err := db.Model(&model.Participant{}).Where("id = ?", old.ID).Updates(map[string]any{"created_at": time.Now().Add(-time.Hour), "is_active": false}).Error; err != nil {
		t.Fatal(err)
	}
	newest := add(dup)
	for i := 0; i < 5; i++ {
		if got, _ := repo.GetBySessionAndUser(ctx, session.ID, dup); got == nil || got.ID != newest.ID {
			t.Fatalf("lần %d: muốn dòng mới nhất %s, nhận %+v", i, newest.ID, got)
		}
	}
	if err := repo.MarkKicked(ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if got, _ := repo.GetBySessionAndUser(ctx, session.ID, dup); got == nil || got.ID != old.ID || !got.IsKicked {
			t.Fatalf("lần %d: muốn dòng đã kick %s thắng dòng mới hơn, nhận %+v", i, old.ID, got)
		}
	}
}
