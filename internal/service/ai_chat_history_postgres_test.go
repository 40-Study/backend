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
