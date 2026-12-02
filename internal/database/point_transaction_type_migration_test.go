package database

// DB cũ có CHECK point_transactions.type chưa biết 'assignment_pass': RunPostMigrations phải nới nó (idempotent) để điểm
// thưởng bài tập ghi được, và vẫn từ chối loại lạ. Postgres thật, schema tạm.

import (
	"testing"

	"study.com/v1/internal/testutil/pgtest"
)

func TestPointTransactionType_MigrationAcceptsAssignmentPass(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	user := backfillUser(t, db, "points")
	if err := db.Exec(`INSERT INTO user_points (user_id, created_at, updated_at) VALUES (?, now(), now())`, user).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.Exec(`ALTER TABLE point_transactions DROP CONSTRAINT chk_point_transactions_type`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`ALTER TABLE point_transactions ADD CONSTRAINT chk_point_transactions_type CHECK (type IN ('lesson_complete', 'quiz_pass', 'course_complete', 'daily_checkin', 'streak_bonus', 'first_login', 'review_write', 'referral', 'redemption', 'admin_adjust'))`).Error; err != nil {
		t.Fatal(err)
	}
	insert := func(typ string) error {
		return db.Exec(`INSERT INTO point_transactions (user_id, points, type, balance, created_at) VALUES (?, 1, ?, 1, now())`, user, typ).Error
	}
	if err := insert("assignment_pass"); err == nil {
		t.Fatal("trước khi nới, CHECK cũ phải từ chối assignment_pass")
	}

	for run := 1; run <= 2; run++ {
		if err := RunPostMigrations(db); err != nil {
			t.Fatalf("lần %d RunPostMigrations: %v", run, err)
		}
	}
	if err := insert("assignment_pass"); err != nil {
		t.Fatalf("assignment_pass phải được nhận sau khi nới: %v", err)
	}
	if err := insert("quiz_pass"); err != nil {
		t.Fatalf("loại cũ vẫn phải được nhận: %v", err)
	}
	if err := insert("not_a_type"); err == nil {
		t.Fatal("CHECK phải từ chối loại lạ")
	}
}
