package repository

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/testutil/pgtest"
)

// aiHintMiniMigrate: chỉ ba bảng repo đọc, dựng bằng SQL tay cho nhanh (AutoMigrate cả schema mất nhiều phút).
// Cột trùng tên/kiểu với model thật; deleted_at của submissions là soft delete của BaseModel.
func aiHintMiniMigrate(db *gorm.DB) error {
	return db.Exec(`
CREATE TABLE submissions (id uuid PRIMARY KEY, assignment_id uuid NOT NULL, user_id uuid NOT NULL, verdict varchar(30),
  created_at timestamptz NOT NULL, updated_at timestamptz, deleted_at timestamptz);
CREATE TABLE exercise_submissions (id uuid PRIMARY KEY, exercise_id uuid NOT NULL, user_id uuid NOT NULL, verdict varchar(20),
  created_at timestamptz NOT NULL, updated_at timestamptz);
CREATE TABLE lesson_contents (id uuid PRIMARY KEY, lesson_id uuid NOT NULL, type varchar(20) NOT NULL, exercise_id uuid);
`).Error
}

func TestAICodeHintRepository_PG_ScopesSubmissionsToCaller(t *testing.T) {
	db := pgtest.IsolatedSchema(t, aiHintMiniMigrate)
	repo := NewAICodeHintRepository(db)
	ctx := context.Background()
	assignment, me, other := uuid.New(), uuid.New(), uuid.New()
	oldSub, newSub, pendingSub, deletedSub, otherSub := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec := func(sql string, args ...interface{}) {
		t.Helper()
		if err := db.Exec(sql, args...).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	ins := `INSERT INTO submissions (id, assignment_id, user_id, verdict, created_at, deleted_at) VALUES (?, ?, ?, ?, now() - (? || ' minutes')::interval, ?)`
	exec(ins, oldSub, assignment, me, "compilation_error", "30", nil)
	exec(ins, newSub, assignment, me, "wrong_answer", "20", nil)
	exec(ins, pendingSub, assignment, me, "pending", "10", nil) // chưa chấm: không được chọn làm "gần nhất"
	exec(ins, deletedSub, assignment, me, "runtime_error", "1", "2026-01-01")
	exec(ins, otherSub, assignment, other, "time_limit_exceeded", "0", nil)

	if v, found, err := repo.AssignmentVerdict(ctx, assignment, me, nil); err != nil || !found || v != "wrong_answer" {
		t.Fatalf("gần nhất = %q found=%v err=%v, muốn wrong_answer", v, found, err)
	}
	if v, found, _ := repo.AssignmentVerdict(ctx, assignment, me, &oldSub); !found || v != "compilation_error" {
		t.Fatalf("theo id = %q found=%v", v, found)
	}
	for name, id := range map[string]uuid.UUID{"của người khác": otherSub, "đã xoá": deletedSub, "không tồn tại": uuid.New()} {
		if _, found, err := repo.AssignmentVerdict(ctx, assignment, me, &id); err != nil || found {
			t.Fatalf("bài nộp %s: found=%v err=%v, muốn không thấy", name, found, err)
		}
	}
	if v, found, _ := repo.AssignmentVerdict(ctx, uuid.New(), me, nil); !found || v != "" {
		t.Fatalf("chưa nộp bài: %q found=%v, muốn \"\" found=true", v, found)
	}

	exercise, content := uuid.New(), uuid.New()
	exec(`INSERT INTO exercise_submissions (id, exercise_id, user_id, verdict, created_at) VALUES (?, ?, ?, 'time_limit', now())`, uuid.New(), exercise, me)
	exec(`INSERT INTO exercise_submissions (id, exercise_id, user_id, verdict, created_at) VALUES (?, ?, ?, 'system_error', now() + interval '1 minute')`, uuid.New(), exercise, me)
	if v, _, _ := repo.ExerciseVerdict(ctx, exercise, me, nil); v != "time_limit" {
		t.Fatalf("exercise gần nhất = %q, muốn time_limit (bỏ system_error)", v)
	}
	exec(`INSERT INTO lesson_contents (id, lesson_id, type, exercise_id) VALUES (?, ?, 'exercise', ?)`, content, uuid.New(), exercise)
	got, err := repo.LessonContent(ctx, content)
	if err != nil || got == nil || got.Type != "exercise" || got.ExerciseID == nil || *got.ExerciseID != exercise {
		t.Fatalf("LessonContent = %+v err=%v", got, err)
	}
	if got, err := repo.LessonContent(ctx, uuid.New()); err != nil || got != nil {
		t.Fatalf("nội dung không tồn tại = %+v err=%v", got, err)
	}
}
