package database

// Test Postgres THẬT cho courses.delivery_mode: DB cũ (bảng courses chưa có cột) được AutoMigrate thêm cột NOT NULL DEFAULT
// 'self_paced' nên mọi khoá cũ thành self_paced; CHECK chk_courses_delivery_mode có mặt, từ chối giá trị lạ, và Migrate +
// RunPostMigrations chạy lại không lỗi (idempotent). Bảng course_intake_subscriptions có unique (course_id, user_id) + FK CASCADE.

import (
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

func TestCourseDeliveryMode_MigrationBackfillsSelfPacedAndChecks(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	instructor := backfillUser(t, db, "delivery")

	// Mô phỏng DB cũ: bỏ cột (kéo theo CHECK của nó) rồi chèn khoá như bản cũ vẫn làm.
	if err := db.Exec("ALTER TABLE courses DROP COLUMN delivery_mode").Error; err != nil {
		t.Fatal(err)
	}
	legacy := uuid.New()
	if err := db.Exec(`INSERT INTO courses (id, instructor_id, title, slug, created_at, updated_at) VALUES (?, ?, 'Khoá cũ', ?, now(), now())`,
		legacy, instructor, "qa-delivery-"+uuid.NewString()).Error; err != nil {
		t.Fatalf("chèn khoá cũ: %v", err)
	}

	for run := 1; run <= 2; run++ {
		if err := Migrate(db); err != nil {
			t.Fatalf("lần %d Migrate: %v", run, err)
		}
		if err := RunPostMigrations(db); err != nil {
			t.Fatalf("lần %d RunPostMigrations: %v", run, err)
		}
	}

	var mode string
	if err := db.Model(&model.Course{}).Select("delivery_mode").Where("id = ?", legacy).Scan(&mode).Error; err != nil || mode != model.CourseDeliveryModeSelfPaced {
		t.Fatalf("khoá cũ: delivery_mode = %q (%v), muốn self_paced", mode, err)
	}
	var nullable string
	db.Raw(`SELECT is_nullable FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'courses' AND column_name = 'delivery_mode'`).Scan(&nullable)
	if nullable != "NO" {
		t.Errorf("delivery_mode is_nullable = %q, muốn NO", nullable)
	}
	var def string
	db.Raw(`SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname = 'chk_courses_delivery_mode' AND conrelid = 'courses'::regclass AND convalidated`).Scan(&def)
	if def == "" {
		t.Fatal("thiếu CHECK chk_courses_delivery_mode (validated)")
	}
	if err := db.Exec("UPDATE courses SET delivery_mode = 'hybrid' WHERE id = ?", legacy).Error; err == nil {
		t.Error("CHECK phải từ chối delivery_mode lạ")
	}
	if err := db.Exec("UPDATE courses SET delivery_mode = 'cohort' WHERE id = ?", legacy).Error; err != nil {
		t.Errorf("cohort phải được nhận: %v", err)
	}
}

func TestCourseIntakeSubscriptions_UniqueAndCascade(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	instructor, student := backfillUser(t, db, "intake-i"), backfillUser(t, db, "intake-s")
	course := model.Course{InstructorID: instructor, Title: "QA-intake", Slug: "qa-intake-" + uuid.NewString(), DeliveryMode: model.CourseDeliveryModeCohort}
	if err := db.Create(&course).Error; err != nil {
		t.Fatal(err)
	}
	sub := func() error {
		return db.Exec(`INSERT INTO course_intake_subscriptions (course_id, user_id, created_at) VALUES (?, ?, now())`, course.ID, student).Error
	}
	if err := sub(); err != nil {
		t.Fatalf("chèn đăng ký: %v", err)
	}
	if err := sub(); err == nil {
		t.Error("unique (course_id, user_id) phải chặn dòng thứ hai")
	}
	if err := db.Exec("DELETE FROM courses WHERE id = ?", course.ID).Error; err != nil {
		t.Fatal(err)
	}
	var n int64
	db.Model(&model.CourseIntakeSubscription{}).Where("course_id = ?", course.ID).Count(&n)
	if n != 0 {
		t.Errorf("xoá khoá phải CASCADE xoá đăng ký, còn %d", n)
	}
}
