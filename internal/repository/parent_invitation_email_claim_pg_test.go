package repository

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/database"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

func seedEmailInvitation(t *testing.T, db *gorm.DB) uuid.UUID {
	t.Helper()
	tag := strings.ReplaceAll(uuid.NewString(), "-", "")[:10]
	student := model.User{Email: "stu-" + tag + "@40study.vn", PasswordHash: "x", UserName: "stu" + tag}
	if err := db.Create(&student).Error; err != nil {
		t.Fatal(err)
	}
	inv := model.ParentInvitation{
		StudentUserID: student.ID, InviteeEmail: "p-" + tag + "@gmail.com", Relationship: "parent",
		Status: model.ParentInvitationStatusInvited, TokenHash: "h" + tag, ExpiresAt: time.Now().Add(time.Hour),
	}
	if err := db.Create(&inv).Error; err != nil {
		t.Fatal(err)
	}
	return inv.ID
}

// Claim/lease của worker gửi email lời mời trên Postgres thật (schema tạm).
func TestParentInvitationEmailClaimLease(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	repo := NewParentInvitationRepository(db)
	ctx := context.Background()
	const lease = 45 * time.Second

	setNext := func(id uuid.UUID, d time.Duration) {
		t.Helper()
		if err := db.Model(&model.ParentInvitation{}).Where("id = ?", id).Update("email_next_attempt_at", time.Now().Add(d)).Error; err != nil {
			t.Fatal(err)
		}
	}
	reload := func(id uuid.UUID) model.ParentInvitation {
		t.Helper()
		var inv model.ParentInvitation
		if err := db.First(&inv, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		return inv
	}
	claim := func(id uuid.UUID) (int, bool) {
		t.Helper()
		n, ok, err := repo.BeginEmailAttempt(ctx, id, lease)
		if err != nil {
			t.Fatal(err)
		}
		return n, ok
	}

	t.Run("claim dat hop dong thue, ban trung bi chan", func(t *testing.T) {
		id := seedEmailInvitation(t, db)
		if n, ok := claim(id); !ok || n != 1 {
			t.Fatalf("first claim = %d,%v want 1,true", n, ok)
		}
		next := reload(id).EmailNextAttemptAt
		if next == nil || time.Until(*next) < 35*time.Second || time.Until(*next) > lease {
			t.Fatalf("lease until %v, want ~%v from now", next, lease)
		}
		if n, ok := claim(id); ok {
			t.Fatalf("duplicate claim succeeded with attempts=%d", n)
		}
		if got := reload(id).EmailAttempts; got != 1 {
			t.Errorf("attempts = %d, want 1 (ban bi chan khong duoc tang)", got)
		}
	})

	t.Run("het han thue hoac sat gio thi claim lai", func(t *testing.T) {
		id := seedEmailInvitation(t, db)
		claim(id)
		setNext(id, -time.Second)
		if n, ok := claim(id); !ok || n != 2 {
			t.Fatalf("after expiry claim = %d,%v want 2,true", n, ok)
		}
		setNext(id, 3*time.Second) // ban retry toi som vai giay do lech dong ho: van duoc claim
		if n, ok := claim(id); !ok || n != 3 {
			t.Fatalf("within tolerance claim = %d,%v want 3,true", n, ok)
		}
		setNext(id, 30*time.Second)
		if _, ok := claim(id); ok {
			t.Fatal("claim succeeded while lease still 30s away")
		}
	})

	t.Run("ScheduleEmailRetry dung dong ho DB va ReleaseEmailLease nha thue", func(t *testing.T) {
		id := seedEmailInvitation(t, db)
		claim(id)
		if err := repo.ScheduleEmailRetry(ctx, id, "454 throttled", 4*time.Minute); err != nil {
			t.Fatal(err)
		}
		inv := reload(id)
		if inv.EmailNextAttemptAt == nil || time.Until(*inv.EmailNextAttemptAt) < 3*time.Minute+50*time.Second || time.Until(*inv.EmailNextAttemptAt) > 4*time.Minute+5*time.Second {
			t.Fatalf("next attempt %v, want ~4m", inv.EmailNextAttemptAt)
		}
		if inv.EmailLastError == nil || *inv.EmailLastError != "454 throttled" {
			t.Errorf("last error = %v", inv.EmailLastError)
		}
		if _, ok := claim(id); ok {
			t.Fatal("claim succeeded before scheduled time")
		}
		if err := repo.ReleaseEmailLease(ctx, id, "publish failed"); err != nil {
			t.Fatal(err)
		}
		if n, ok := claim(id); !ok || n != 2 {
			t.Fatalf("claim after release = %d,%v want 2,true", n, ok)
		}
	})

	t.Run("trang thai cuoi va loi moi khong con hieu luc khong bi claim", func(t *testing.T) {
		sent, failed, revoked, expired := seedEmailInvitation(t, db), seedEmailInvitation(t, db), seedEmailInvitation(t, db), seedEmailInvitation(t, db)
		if err := repo.MarkEmailSent(ctx, sent); err != nil {
			t.Fatal(err)
		}
		if err := repo.MarkEmailFailed(ctx, failed, "550 no such user"); err != nil {
			t.Fatal(err)
		}
		db.Model(&model.ParentInvitation{}).Where("id = ?", revoked).Update("status", model.ParentInvitationStatusRevoked)
		db.Model(&model.ParentInvitation{}).Where("id = ?", expired).Update("status", model.ParentInvitationStatusExpired)
		for name, id := range map[string]uuid.UUID{"sent": sent, "failed": failed, "revoked": revoked, "expired": expired} {
			if _, ok := claim(id); ok {
				t.Errorf("%s invitation was claimed", name)
			}
		}
		if inv := reload(failed); inv.EmailStatus != model.InvitationEmailStatusFailed || inv.EmailLastError == nil || inv.EmailNextAttemptAt != nil {
			t.Errorf("failed state = %s %v %v", inv.EmailStatus, inv.EmailLastError, inv.EmailNextAttemptAt)
		}
		// MarkEmailFailed khong ghi de trang thai da gui.
		if err := repo.MarkEmailFailed(ctx, sent, "late"); err != nil {
			t.Fatal(err)
		}
		if reload(sent).EmailStatus != model.InvitationEmailStatusSent {
			t.Error("MarkEmailFailed overwrote a sent invitation")
		}
		if _, ok := claim(uuid.New()); ok {
			t.Error("claimed a non-existent invitation")
		}
	})
}
