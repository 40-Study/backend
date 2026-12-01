package database

// Test Postgres THẬT (schema tạm) cho unique index một giảng viên chính mỗi lớp (teacher_primary_unique.go), gọi qua
// RunPostMigrations như lúc API khởi động. Đỏ khi: bỏ lời gọi khỏi RunPostMigrations (ca index), đổi sang tự xoá/đổi vai dòng
// trùng (ca bỏ qua, kiểm số dòng và vai còn nguyên), hoặc tạo index mà không dò trước (ca dữ liệu trùng không được lỗi).

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

func teacherPrimaryIndexExists(t *testing.T, db *gorm.DB) bool {
	t.Helper()
	var n int64
	if err := db.Raw(`SELECT count(*) FROM pg_indexes WHERE schemaname = current_schema() AND indexname = ?`, teacherPrimaryUniqueIndex).Scan(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n > 0
}

func newClassWithTeachers(t *testing.T, db *gorm.DB, teachers int) (model.Class, []model.User) {
	t.Helper()
	class := model.Class{Name: "lop-" + uuid.NewString()[:8], Status: "active"}
	if err := db.Create(&class).Error; err != nil {
		t.Fatal(err)
	}
	users := make([]model.User, teachers)
	for i := range users {
		users[i] = model.User{Email: uuid.NewString()[:8] + "@40study.test", PasswordHash: "x", UserName: "gv-" + uuid.NewString()[:8], IsActive: true}
		if err := db.Create(&users[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	return class, users
}

func assign(t *testing.T, db *gorm.DB, class model.Class, user model.User, role string) error {
	t.Helper()
	return db.Create(&model.TeacherClass{TeacherID: user.ID, ClassID: class.ID, Role: role}).Error
}

func TestTeacherPrimaryUnique_BlocksSecondPrimaryButNotAssistants_Idempotent(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	for run := 1; run <= 2; run++ {
		if err := RunPostMigrations(db); err != nil {
			t.Fatalf("lần %d RunPostMigrations: %v", run, err)
		}
	}
	if !teacherPrimaryIndexExists(t, db) {
		t.Fatalf("thiếu index %s sau RunPostMigrations", teacherPrimaryUniqueIndex)
	}
	class, users := newClassWithTeachers(t, db, 4)
	if err := assign(t, db, class, users[0], "primary"); err != nil {
		t.Fatal(err)
	}
	var pgErr *pgconn.PgError
	err := assign(t, db, class, users[1], "primary")
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != teacherPrimaryUniqueIndex {
		t.Fatalf("giảng viên chính thứ hai: err=%v, muốn 23505 trên %s", err, teacherPrimaryUniqueIndex)
	}
	for _, u := range users[2:] { // nhiều trợ giảng vẫn được
		if err := assign(t, db, class, u, "assistant"); err != nil {
			t.Fatalf("thêm trợ giảng: %v", err)
		}
	}
	other, otherUsers := newClassWithTeachers(t, db, 1)
	if err := assign(t, db, other, otherUsers[0], "primary"); err != nil {
		t.Fatalf("lớp khác có giảng viên chính riêng: %v", err)
	}
}

func TestTeacherPrimaryUnique_ExistingViolationsSkipIndexAndChangeNothing_ThenCleanRunSucceeds(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	if err := db.Exec(`DROP INDEX IF EXISTS ` + teacherPrimaryUniqueIndex).Error; err != nil {
		t.Fatal(err)
	}
	class, users := newClassWithTeachers(t, db, 2)
	for _, u := range users {
		if err := assign(t, db, class, u, "primary"); err != nil {
			t.Fatal(err)
		}
	}
	if err := RunPostMigrations(db); err != nil {
		t.Fatalf("dữ liệu trùng không được làm hỏng khởi động: %v", err)
	}
	if teacherPrimaryIndexExists(t, db) {
		t.Fatal("còn lớp có hai giảng viên chính nhưng index vẫn được tạo")
	}
	var primaries int64
	db.Model(&model.TeacherClass{}).Where("class_id = ? AND role = 'primary'", class.ID).Count(&primaries)
	if primaries != 2 {
		t.Fatalf("migration tự đổi/xoá vai: còn %d giảng viên chính, muốn 2", primaries)
	}

	if err := db.Model(&model.TeacherClass{}).Where("class_id = ? AND teacher_id = ?", class.ID, users[1].ID).Update("role", "assistant").Error; err != nil {
		t.Fatal(err)
	}
	if err := RunPostMigrations(db); err != nil {
		t.Fatalf("lần chạy sau khi dọn: %v", err)
	}
	if !teacherPrimaryIndexExists(t, db) {
		t.Fatalf("thiếu index %s sau khi dữ liệu đã sạch", teacherPrimaryUniqueIndex)
	}
}
