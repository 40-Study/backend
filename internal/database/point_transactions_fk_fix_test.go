package database

// Test Postgres THẬT (schema tạm) cho point_transactions_fk_fix.go, gọi qua RunPostMigrations như lúc API khởi động.
// Đỏ khi: bỏ lời gọi khỏi RunPostMigrations, sửa sai cột tham chiếu, hoặc không idempotent.

import (
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

func pointTxFKDef(t *testing.T, db *gorm.DB) string {
	t.Helper()
	var def string
	if err := db.Raw(`SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname = ? AND conrelid = to_regclass('point_transactions')`,
		pointTransactionsFKName).Scan(&def).Error; err != nil {
		t.Fatal(err)
	}
	return def
}

func TestPointTransactionsFKFix_RepairsLegacyConstraint_Idempotent(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	// Mô phỏng DB cũ: ràng buộc cùng tên trỏ user_points(id).
	if err := db.Exec(`ALTER TABLE point_transactions DROP CONSTRAINT ` + pointTransactionsFKName + `;
		ALTER TABLE point_transactions ADD CONSTRAINT ` + pointTransactionsFKName + ` FOREIGN KEY (user_id) REFERENCES user_points(id)`).Error; err != nil {
		t.Fatal(err)
	}

	user := model.User{Email: uuid.NewString()[:8] + "@40study.test", PasswordHash: "x", UserName: "u-" + uuid.NewString()[:8], IsActive: true}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.UserPoint{UserID: user.ID, TotalPoints: 20, CurrentPoints: 20, LifetimePoints: 20}).Error; err != nil {
		t.Fatal(err)
	}
	tx := model.PointTransaction{UserID: user.ID, Points: 20, Type: "first_login", Description: "Đăng nhập lần đầu", Balance: 20}
	if err := db.Create(&tx).Error; err == nil {
		t.Fatal("ràng buộc cũ phải chặn point_transactions.user_id = users.id (điều kiện tái hiện lỗi)")
	}

	for run := 1; run <= 2; run++ {
		if err := RunPostMigrations(db); err != nil {
			t.Fatalf("lần %d RunPostMigrations: %v", run, err)
		}
		if got := pointTxFKDef(t, db); got != pointTransactionsFKDef {
			t.Fatalf("lần %d: %s = %q, muốn %q", run, pointTransactionsFKName, got, pointTransactionsFKDef)
		}
	}

	tx.ID = uuid.Nil
	if err := db.Create(&tx).Error; err != nil {
		t.Fatalf("sau khi sửa, ghi lịch sử điểm cho user có user_points phải được: %v", err)
	}
	orphan := model.PointTransaction{UserID: uuid.New(), Points: 5, Type: "daily_checkin", Balance: 5}
	if err := db.Create(&orphan).Error; err == nil {
		t.Fatal("user chưa có user_points vẫn phải bị chặn")
	}
}

func TestPointTransactionsFKFix_FreshSchemaUntouched(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	var before uint32
	db.Raw(`SELECT oid FROM pg_constraint WHERE conname = ? AND conrelid = to_regclass('point_transactions')`, pointTransactionsFKName).Scan(&before)
	if err := RunPostMigrations(db); err != nil {
		t.Fatal(err)
	}
	var after uint32
	db.Raw(`SELECT oid FROM pg_constraint WHERE conname = ? AND conrelid = to_regclass('point_transactions')`, pointTransactionsFKName).Scan(&after)
	if before == 0 || before != after {
		t.Fatalf("schema mới đã đúng thì không được dựng lại ràng buộc (oid %d -> %d)", before, after)
	}
}
