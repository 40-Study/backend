package database

// Cột class_sessions.taught_by (người thực sự dạy buổi): DB cũ chưa có cột vẫn migrate được, dữ liệu cũ giữ NULL, cột nullable
// không default và không kèm index/khoá ngoại (thêm vào bảng đang chạy chỉ đổi metadata, không quét hay khoá bảng), migrate
// lại không lỗi.

import (
	"testing"
	"time"

	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

func TestClassSessionTaughtBy_MigrateOnExistingDB_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	// Dựng DB "cũ": một buổi học đã có, rồi bỏ cột taught_by.
	class := model.Class{Name: "Lớp cũ", Status: "active"}
	if err := db.Create(&class).Error; err != nil {
		t.Fatal(err)
	}
	session := model.ClassSession{ClassID: class.ID, SessionNumber: 1, Date: time.Now(), StartTime: "08:00", EndTime: "09:00", Status: model.SessionCompleted}
	if err := db.Create(&session).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`ALTER TABLE class_sessions DROP COLUMN taught_by`).Error; err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := Migrate(db); err != nil {
			t.Fatalf("migrate lần %d: %v", i+1, err)
		}
	}
	var col struct {
		DataType   string
		IsNullable string
		Default    *string
	}
	if err := db.Raw(`SELECT data_type, is_nullable, column_default AS "default" FROM information_schema.columns
WHERE table_schema = current_schema() AND table_name = 'class_sessions' AND column_name = 'taught_by'`).Scan(&col).Error; err != nil {
		t.Fatal(err)
	}
	if col.DataType != "uuid" || col.IsNullable != "YES" || col.Default != nil {
		t.Fatalf("taught_by phải là uuid nullable không default: %+v", col)
	}
	var withValue int64
	if err := db.Raw(`SELECT count(*) FROM class_sessions WHERE taught_by IS NOT NULL`).Scan(&withValue).Error; err != nil || withValue != 0 {
		t.Fatalf("buổi cũ phải giữ taught_by NULL: %d %v", withValue, err)
	}
	var extra int64
	if err := db.Raw(`SELECT (SELECT count(*) FROM pg_indexes WHERE schemaname = current_schema() AND tablename = 'class_sessions' AND indexdef LIKE '%taught_by%')
 + (SELECT count(*) FROM information_schema.key_column_usage WHERE table_schema = current_schema() AND table_name = 'class_sessions' AND column_name = 'taught_by')`).
		Scan(&extra).Error; err != nil || extra != 0 {
		t.Fatalf("taught_by không được có index hay khoá ngoại: %d %v", extra, err)
	}
}
