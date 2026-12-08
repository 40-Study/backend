package database

// Test Postgres THẬT (schema tạm) cho gộp dòng participants trùng + unique index (participant_session_user_unique.go).
// Đỏ khi: bỏ lời gọi khỏi RunPostMigrations, gộp sai luật (kick phải thắng, left_at NULL khi còn có mặt, mốc vào sớm nhất,
// mốc rời muộn nhất), xoá cứng dòng thừa, hoặc đụng tới dòng không trùng.

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

type participantSeed struct {
	created, joined time.Time
	left, kickedAt  *time.Time
	active, kicked  bool
	role            string
}

func seedParticipant(t *testing.T, db *gorm.DB, sessionID, userID uuid.UUID, p participantSeed) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if p.role == "" {
		p.role = "student"
	}
	err := db.Exec(`INSERT INTO participants (id, created_at, updated_at, session_id, user_id, role, joined_at, left_at, is_active, is_kicked, kicked_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, p.created, p.created, sessionID, userID, p.role, p.joined, p.left, p.active, p.kicked, p.kickedAt).Error
	if err != nil {
		t.Fatalf("seed participant: %v", err)
	}
	return id
}

func liveParticipantRows(t *testing.T, db *gorm.DB, sessionID, userID uuid.UUID) []model.Participant {
	t.Helper()
	var rows []model.Participant // GORM tự bỏ dòng xoá mềm
	if err := db.Where("session_id = ? AND user_id = ?", sessionID, userID).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

func sameInstant(a, b time.Time) bool { return a.Truncate(time.Microsecond).Equal(b.Truncate(time.Microsecond)) }

func TestParticipantSessionUserUnique_MergesDuplicatesThenIndexes_Idempotent(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	if err := db.Exec(`DROP INDEX IF EXISTS ` + participantSessionUserUniqueIndex).Error; err != nil {
		t.Fatal(err)
	}
	mkUser := func() uuid.UUID {
		u := model.User{Email: uuid.NewString()[:8] + "@40study.test", PasswordHash: "x", UserName: "u-" + uuid.NewString()[:8], IsActive: true}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	host := mkUser()
	class := model.Class{Name: "lop-" + uuid.NewString()[:8], Status: "active"}
	if err := db.Create(&class).Error; err != nil {
		t.Fatal(err)
	}
	session := model.LivestreamSession{Title: "Buổi", HostID: host, ClassID: class.ID, RoomName: uuid.NewString()}
	if err := db.Create(&session).Error; err != nil {
		t.Fatal(err)
	}

	base := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return base.Add(time.Duration(min) * time.Minute) }
	ptr := func(v time.Time) *time.Time { return &v }

	// Kicked: dòng đang có mặt + dòng đã rời + dòng bị kick (cả dòng kick lẫn dòng khác is_active=true do dữ liệu cũ).
	kickedUser := mkUser()
	seedParticipant(t, db, session.ID, kickedUser, participantSeed{created: at(0), joined: at(0), active: true})
	seedParticipant(t, db, session.ID, kickedUser, participantSeed{created: at(10), joined: at(10), left: ptr(at(30)), kicked: true, kickedAt: ptr(at(31))})
	seedParticipant(t, db, session.ID, kickedUser, participantSeed{created: at(20), joined: at(20), left: ptr(at(25)), active: false})

	// Rời rồi vào lại sinh dòng thứ hai (lỗi gốc): còn một dòng đang có mặt -> left_at NULL, vai của dòng mới nhất.
	rejoinUser := mkUser()
	seedParticipant(t, db, session.ID, rejoinUser, participantSeed{created: at(1), joined: at(1), left: ptr(at(5)), role: "viewer"})
	seedParticipant(t, db, session.ID, rejoinUser, participantSeed{created: at(7), joined: at(7), active: true, role: "student"})

	// Hai lần rời, không còn ai có mặt: mốc rời muộn nhất, không active.
	leftUser := mkUser()
	seedParticipant(t, db, session.ID, leftUser, participantSeed{created: at(2), joined: at(2), left: ptr(at(6))})
	seedParticipant(t, db, session.ID, leftUser, participantSeed{created: at(8), joined: at(8), left: ptr(at(40))})
	seedParticipant(t, db, session.ID, leftUser, participantSeed{created: at(9), joined: at(1), left: ptr(at(12))})

	// Không trùng: giữ nguyên. Và một người có dòng cũ đã xoá mềm + một dòng sống: không phải trùng.
	soloUser := mkUser()
	soloID := seedParticipant(t, db, session.ID, soloUser, participantSeed{created: at(3), joined: at(3), active: true})
	softUser := mkUser()
	deletedID := seedParticipant(t, db, session.ID, softUser, participantSeed{created: at(4), joined: at(4), left: ptr(at(5))})
	if err := db.Exec(`UPDATE participants SET deleted_at = now() WHERE id = ?`, deletedID).Error; err != nil {
		t.Fatal(err)
	}
	softKeptID := seedParticipant(t, db, session.ID, softUser, participantSeed{created: at(6), joined: at(6), active: true})

	for run := 1; run <= 2; run++ {
		if err := RunPostMigrations(db); err != nil {
			t.Fatalf("lần %d RunPostMigrations: %v", run, err)
		}
		for name, u := range map[string]uuid.UUID{"kicked": kickedUser, "rejoin": rejoinUser, "left": leftUser, "solo": soloUser, "soft": softUser} {
			if n := len(liveParticipantRows(t, db, session.ID, u)); n != 1 {
				t.Fatalf("lần %d, %s: còn %d dòng sống, muốn 1", run, name, n)
			}
		}

		k := liveParticipantRows(t, db, session.ID, kickedUser)[0]
		if !k.IsKicked || k.IsActive || k.KickedAt == nil || !sameInstant(*k.KickedAt, at(31)) || k.LeftAt == nil || !sameInstant(*k.LeftAt, at(31)) || !sameInstant(k.JoinedAt, at(0)) {
			t.Errorf("lần %d, kicked: kick phải thắng (is_active=false), joined sớm nhất, left_at không sớm hơn kicked_at (30 < 31 nên lấy 31): %+v", run, k)
		}
		r := liveParticipantRows(t, db, session.ID, rejoinUser)[0]
		if r.IsKicked || !r.IsActive || r.LeftAt != nil || !sameInstant(r.JoinedAt, at(1)) || r.Role != "student" {
			t.Errorf("lần %d, rejoin: muốn đang có mặt, left_at NULL, joined=%v, vai student: %+v", run, at(1), r)
		}
		l := liveParticipantRows(t, db, session.ID, leftUser)[0]
		if l.IsKicked || l.IsActive || l.LeftAt == nil || !sameInstant(*l.LeftAt, at(40)) || !sameInstant(l.JoinedAt, at(1)) {
			t.Errorf("lần %d, left: muốn không active, left muộn nhất %v, joined sớm nhất %v: %+v", run, at(40), at(1), l)
		}
		if s := liveParticipantRows(t, db, session.ID, soloUser)[0]; s.ID != soloID || !s.IsActive || s.LeftAt != nil {
			t.Errorf("lần %d, solo bị đụng tới: %+v", run, s)
		}
		if s := liveParticipantRows(t, db, session.ID, softUser)[0]; s.ID != softKeptID || !s.IsActive {
			t.Errorf("lần %d, soft: dòng sống bị đụng tới: %+v", run, s)
		}
	}

	// Dòng thừa được xoá MỀM, không mất: 3 + 2 + 3 + 0 + 0 dòng gộp -> 5 dòng xoá mềm thêm, cộng 1 dòng xoá mềm có sẵn.
	var softDeleted int64
	if err := db.Raw(`SELECT count(*) FROM participants WHERE session_id = ? AND deleted_at IS NOT NULL`, session.ID).Scan(&softDeleted).Error; err != nil || softDeleted != 6 {
		t.Fatalf("dòng xoá mềm = %d (err=%v), muốn 6", softDeleted, err)
	}

	var pgErr *pgconn.PgError
	err := db.Exec(`INSERT INTO participants (id, session_id, user_id, role) VALUES (?, ?, ?, 'student')`, uuid.New(), session.ID, soloUser).Error
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != participantSessionUserUniqueIndex {
		t.Fatalf("dòng thứ hai cho cùng (phiên, người): err=%v, muốn 23505 trên %s", err, participantSessionUserUniqueIndex)
	}
}

func participantIndexExists(t *testing.T, db *gorm.DB) bool {
	t.Helper()
	var exists bool
	if err := db.Raw(`SELECT to_regclass(current_schema() || '.' || ?) IS NOT NULL`, participantSessionUserUniqueIndex).Scan(&exists).Error; err != nil {
		t.Fatal(err)
	}
	return exists
}

// holdParticipantsLock giữ ACCESS EXCLUSIVE trên participants ở một kết nối khác tới khi test xong (hoặc gọi release).
func holdParticipantsLock(t *testing.T, db *gorm.DB) (release func()) {
	t.Helper()
	holder := db.Begin()
	if holder.Error != nil {
		t.Fatal(holder.Error)
	}
	if err := holder.Exec(`LOCK TABLE participants IN ACCESS EXCLUSIVE MODE`).Error; err != nil {
		holder.Rollback()
		t.Fatal(err)
	}
	released := false
	release = func() {
		if !released {
			released = true
			holder.Rollback()
		}
	}
	t.Cleanup(release)
	return release
}

// Index đã có thì bước này không được khoá bảng hay quét lại: có người đang giữ khoá độc quyền mà vẫn xong ngay.
func TestParticipantSessionUserUnique_NoOpOnceIndexExists(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	if !participantIndexExists(t, db) {
		t.Fatal("sau Migrate index phải có")
	}
	holdParticipantsLock(t, db)

	done := make(chan error, 1)
	go func() { done <- runParticipantSessionUserUnique(db) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("bước đã có index phải là no-op, lỗi: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("bước đã có index vẫn chờ khoá bảng participants")
	}
}

// Chưa có index mà bảng đang bị giữ khoá: chờ tối đa lock_timeout rồi báo lỗi (không treo), không để lại gì dở dang;
// hết khoá thì chạy lại là xong.
func TestParticipantSessionUserUnique_LockTimeoutThenSucceeds(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	if err := db.Exec(`DROP INDEX ` + participantSessionUserUniqueIndex).Error; err != nil {
		t.Fatal(err)
	}
	prev := participantMigrationLockTimeout
	participantMigrationLockTimeout = "300ms"
	t.Cleanup(func() { participantMigrationLockTimeout = prev })

	release := holdParticipantsLock(t, db)
	start := time.Now()
	err := runParticipantSessionUserUnique(db)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("err = %v, muốn lỗi lock_not_available (55P03)", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("chờ khoá quá lâu: %v", time.Since(start))
	}
	if participantIndexExists(t, db) {
		t.Fatal("migration lỗi mà index vẫn có")
	}

	release()
	if err := runParticipantSessionUserUnique(db); err != nil {
		t.Fatalf("chạy lại sau khi hết khoá: %v", err)
	}
	if !participantIndexExists(t, db) {
		t.Fatal("sau khi chạy lại index phải có")
	}
}
