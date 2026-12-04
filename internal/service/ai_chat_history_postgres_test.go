package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Lịch sử chat chỉ đọc đúng (user, phiên), theo thứ tự cũ -> mới, và mỗi phiên bị cắt còn AIChatTurnKeep lượt.
func TestAIChatHistory_RepositoryScopesByUserAndSessionAndTrims(t *testing.T) {
	w := newParentChildWorld(t)
	w.must(w.db.AutoMigrate(&model.AIChatTurn{}))
	repo := repository.NewAIChatTurnRepository(w.db)
	ctx := context.Background()
	alice, bob := uuid.New(), uuid.New()

	for i := 0; i < 3; i++ {
		w.must(repo.AppendExchange(ctx, alice, "s1", fmt.Sprintf("q%d", i), fmt.Sprintf("a%d", i)))
	}
	w.must(repo.AppendExchange(ctx, alice, "s2", "khác phiên", "x"))
	w.must(repo.AppendExchange(ctx, bob, "s1", "người khác cùng id phiên", "y"))

	rows, err := repo.Recent(ctx, alice, "s1", 4)
	w.must(err)
	var got []string
	for _, r := range rows {
		got = append(got, r.Role+":"+r.Content)
	}
	want := []string{"user:q1", "assistant:a1", "user:q2", "assistant:a2"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("expected the latest 4 oldest-first %v, got %v", want, got)
	}
	if other, _ := repo.Recent(ctx, bob, "s1", 12); len(other) != 2 || other[0].Content != "người khác cùng id phiên" {
		t.Fatalf("a user must only read their own turns, got %+v", other)
	}
	if none, _ := repo.Recent(ctx, alice, "chưa có", 12); len(none) != 0 {
		t.Fatalf("unknown session must be empty, got %+v", none)
	}

	for i := 0; i < repository.AIChatTurnKeep; i++ {
		w.must(repo.AppendExchange(ctx, alice, "dài", fmt.Sprintf("q%d", i), fmt.Sprintf("a%d", i)))
	}
	all, err := repo.Recent(ctx, alice, "dài", 1000)
	w.must(err)
	if len(all) != repository.AIChatTurnKeep || all[len(all)-1].Content != fmt.Sprintf("a%d", repository.AIChatTurnKeep-1) {
		t.Fatalf("session must be trimmed to the newest %d turns, got %d (last %q)", repository.AIChatTurnKeep, len(all), all[len(all)-1].Content)
	}
	if kept, _ := repo.Recent(ctx, alice, "s2", 12); len(kept) != 2 {
		t.Fatalf("trimming one session must not touch another, got %d", len(kept))
	}
}

// Xoá tài khoản xoá hết lượt của user đó (không đụng user khác); số phiên mỗi user bị chặn ở AIChatSessionKeep, phiên mới nhất còn lại.
func TestAIChatHistory_PurgeByUserAndSessionCap(t *testing.T) {
	w := newParentChildWorld(t)
	w.must(w.db.AutoMigrate(&model.AIChatTurn{}))
	repo := repository.NewAIChatTurnRepository(w.db)
	ctx := context.Background()
	alice, bob := uuid.New(), uuid.New()

	for i := 0; i < repository.AIChatSessionKeep+5; i++ {
		w.must(repo.AppendExchange(ctx, alice, fmt.Sprintf("s%02d", i), "q", "a"))
	}
	w.must(repo.AppendExchange(ctx, bob, "s00", "q-bob", "a-bob"))
	var sessions int64
	w.must(w.db.Model(&model.AIChatTurn{}).Where("user_id = ?", alice).Distinct("session_id").Count(&sessions).Error)
	if sessions != repository.AIChatSessionKeep {
		t.Fatalf("sessions per user must be capped at %d, got %d", repository.AIChatSessionKeep, sessions)
	}
	if old, _ := repo.Recent(ctx, alice, "s00", 10); len(old) != 0 {
		t.Fatalf("the oldest session must be gone, got %d turns", len(old))
	}
	if newest, _ := repo.Recent(ctx, alice, fmt.Sprintf("s%02d", repository.AIChatSessionKeep+4), 10); len(newest) != 2 {
		t.Fatalf("the newest session must be kept, got %d turns", len(newest))
	}
	if bobs, _ := repo.Recent(ctx, bob, "s00", 10); len(bobs) != 2 {
		t.Fatalf("another user's sessions are not affected by alice's cap, got %d", len(bobs))
	}

	w.must(repo.DeleteByUser(ctx, alice))
	var left int64
	w.must(w.db.Model(&model.AIChatTurn{}).Where("user_id = ?", alice).Count(&left).Error)
	if left != 0 {
		t.Fatalf("account deletion must remove every turn, %d left", left)
	}
	if bobs, _ := repo.Recent(ctx, bob, "s00", 10); len(bobs) != 2 {
		t.Fatalf("deleting alice must not touch bob, got %d", len(bobs))
	}
}
