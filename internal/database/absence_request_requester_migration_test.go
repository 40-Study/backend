package database

// Test Postgres THẬT cho người gửi đơn xin phép vắng (absence_request_requester_migration.go) qua Migrate đầy đủ như lúc API
// khởi động: DB cũ (parent_user_id NOT NULL, chưa có requester_*) được nới + điền requester_user_id = parent_user_id,
// requester_role = 'PARENT'; chạy Migrate lần nữa không đổi gì; dòng học sinh tự gửi (parent NULL) ghi được; dòng không có
// người gửi nào bị CHECK chặn; dòng backend bản cũ ghi (không có requester) vẫn INSERT được.

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

// insertLegacyAbsence: INSERT kiểu backend bản cũ (không có cột requester_*), trả id.
func insertLegacyAbsence(t *testing.T, db *gorm.DB, parent, student, session uuid.UUID, status string) uuid.UUID {
	t.Helper()
	var id string
	if err := db.Raw(`INSERT INTO absence_requests (parent_user_id, student_user_id, session_id, reason, status)
		VALUES (?, ?, ?, 'Con ốm', ?) RETURNING id::text`, parent, student, session, status).Scan(&id).Error; err != nil {
		t.Fatalf("INSERT kiểu backend cũ: %v", err)
	}
	return uuid.MustParse(id)
}

func absenceCheckOID(db *gorm.DB) int64 {
	var oid int64
	db.Raw(`SELECT c.oid FROM pg_constraint c JOIN pg_class t ON t.oid = c.conrelid
		WHERE c.conname = 'chk_absence_requests_has_requester' AND t.relnamespace = current_schema()::regnamespace`).Scan(&oid)
	return oid
}

func absenceParentNullable(db *gorm.DB) string {
	var v string
	db.Raw(`SELECT is_nullable FROM information_schema.columns WHERE table_schema = current_schema()
		AND table_name = 'absence_requests' AND column_name = 'parent_user_id'`).Scan(&v)
	return v
}

func TestAbsenceRequestRequesterMigration_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	parent := backfillUser(t, db, "abs-parent")
	student := backfillUser(t, db, "abs-student")
	class := model.Class{Name: "QA lớp " + uuid.NewString()[:6], Status: "active"}
	if err := db.Create(&class).Error; err != nil {
		t.Fatal(err)
	}
	var sessions []uuid.UUID
	for i := 1; i <= 3; i++ {
		s := model.ClassSession{ClassID: class.ID, SessionNumber: i, Date: time.Date(2027, 3, i, 0, 0, 0, 0, time.UTC),
			StartTime: "08:00", EndTime: "09:00", Status: model.SessionScheduled}
		if err := db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, s.ID)
	}

	// DB "cũ": bỏ CHECK + hai cột người gửi, parent_user_id NOT NULL như schema trước, rồi chèn một đơn kiểu cũ.
	if err := db.Exec(`ALTER TABLE absence_requests DROP CONSTRAINT chk_absence_requests_has_requester;
		ALTER TABLE absence_requests DROP CONSTRAINT IF EXISTS chk_absence_requests_requester_role;
		ALTER TABLE absence_requests DROP COLUMN requester_user_id, DROP COLUMN requester_role;
		ALTER TABLE absence_requests ALTER COLUMN parent_user_id SET NOT NULL`).Error; err != nil {
		t.Fatal(err)
	}
	oldID := insertLegacyAbsence(t, db, parent, student, sessions[0], "approved")

	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate trên DB cũ: %v", err)
	}
	var got model.AbsenceRequest
	if err := db.First(&got, "id = ?", oldID).Error; err != nil {
		t.Fatal(err)
	}
	if got.RequesterUserID == nil || *got.RequesterUserID != parent || got.RequesterRole != model.AbsenceRequesterParent ||
		got.ParentUserID == nil || *got.ParentUserID != parent || got.Status != "approved" || got.Reason != "Con ốm" {
		t.Fatalf("đơn cũ sau migrate: %+v", got)
	}
	if v := absenceParentNullable(db); v != "YES" {
		t.Fatalf("parent_user_id is_nullable = %q, muốn YES", v)
	}
	oid := absenceCheckOID(db)
	if oid == 0 {
		t.Fatal("thiếu CHECK chk_absence_requests_has_requester")
	}

	// Chạy lại (lần khởi động sau): không tạo lại CHECK, không đổi dữ liệu.
	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate lần hai: %v", err)
	}
	if again := absenceCheckOID(db); again != oid {
		t.Fatalf("CHECK bị tạo lại (oid %d -> %d)", oid, again)
	}

	// Học sinh tự gửi: không có phụ huynh.
	if err := db.Create(&model.AbsenceRequest{StudentUserID: student, SessionID: sessions[1], Reason: "Em ốm", Status: "pending",
		RequesterUserID: &student, RequesterRole: model.AbsenceRequesterStudent}).Error; err != nil {
		t.Fatalf("đơn học sinh tự gửi: %v", err)
	}
	// Backend bản cũ: INSERT không có cột requester -> role mặc định PARENT, lần khởi động sau điền requester_user_id.
	legacyID := insertLegacyAbsence(t, db, parent, student, sessions[2], "pending")
	if err := runAbsenceRequestRequesterBackfill(db); err != nil {
		t.Fatal(err)
	}
	var legacy model.AbsenceRequest
	db.First(&legacy, "id = ?", legacyID)
	if legacy.RequesterRole != model.AbsenceRequesterParent || legacy.RequesterUserID == nil || *legacy.RequesterUserID != parent {
		t.Fatalf("dòng backend cũ sau backfill: %+v", legacy)
	}
	// Không có người gửi nào: CHECK chặn. requester_role ngoài danh sách: CHECK chặn.
	if err := db.Exec(`INSERT INTO absence_requests (student_user_id, session_id, reason, status, requester_role)
		VALUES (?, ?, 'x', 'rejected', 'STUDENT')`, student, sessions[2]).Error; err == nil {
		t.Fatal("CHECK không chặn đơn không có người gửi")
	}
	if err := db.Exec(`INSERT INTO absence_requests (student_user_id, session_id, reason, status, requester_user_id, requester_role)
		VALUES (?, ?, 'x', 'rejected', ?, 'TEACHER')`, student, sessions[2], student).Error; err == nil {
		t.Fatal("CHECK không chặn requester_role lạ")
	}
}
