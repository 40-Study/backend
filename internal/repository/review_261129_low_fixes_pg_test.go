package repository

// Review 261129 LOW-1 + LOW-4 (Postgres thật, schema tạm).

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/database"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

func TestReview261129_LowFixes(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	ctx := context.Background()
	token := strings.ReplaceAll(uuid.NewString(), "-", "")[:10]

	// LOW-1: thống kê điểm danh phải đếm đúng tập dòng mà GetStudentAttendanceHistory phân trang (JOIN class_sessions).
	// Dòng điểm danh mồ côi (buổi đã bị xoá cứng ở DB cũ không có FK cascade) trước đây vẫn vào stats. Bỏ JOIN trong
	// CountStudentAttendanceByStatus -> tổng stats 2 != total 1, ĐỎ.
	t.Run("CountStudentAttendanceByStatus khop tong phan trang", func(t *testing.T) {
		student := model.User{Email: "att-" + token + "@40study.test", PasswordHash: "x", UserName: "att" + token}
		if err := db.Create(&student).Error; err != nil {
			t.Fatal(err)
		}
		class := model.Class{Name: "low1-" + token, Status: "active"}
		if err := db.Create(&class).Error; err != nil {
			t.Fatal(err)
		}
		sess := model.ClassSession{ClassID: class.ID, SessionNumber: 1, Date: time.Now(), StartTime: "08:00", EndTime: "09:00", Status: model.SessionScheduled}
		if err := db.Create(&sess).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.SessionAttendance{SessionID: sess.ID, StudentID: student.ID, Status: model.AttendancePresent}).Error; err != nil {
			t.Fatal(err)
		}
		// Mô phỏng DB cũ: bỏ FK để chèn được điểm danh trỏ tới buổi không còn tồn tại.
		if err := db.Exec(`DO $$ DECLARE c text; BEGIN
			FOR c IN SELECT conname FROM pg_constraint WHERE conrelid = 'session_attendances'::regclass AND contype = 'f'
				AND confrelid = 'class_sessions'::regclass LOOP
				EXECUTE format('ALTER TABLE session_attendances DROP CONSTRAINT %I', c);
			END LOOP; END $$`).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.SessionAttendance{SessionID: uuid.New(), StudentID: student.ID, Status: model.AttendanceAbsent}).Error; err != nil {
			t.Fatal(err)
		}

		repo := NewScheduleRepository(db)
		_, total, err := repo.GetStudentAttendanceHistory(ctx, student.ID, 1, 20)
		if err != nil {
			t.Fatal(err)
		}
		stats, err := repo.CountStudentAttendanceByStatus(ctx, student.ID)
		if err != nil {
			t.Fatal(err)
		}
		sum := 0
		for _, n := range stats {
			sum += n
		}
		if int64(sum) != total || total != 1 || stats[model.AttendancePresent] != 1 || stats[model.AttendanceAbsent] != 0 {
			t.Errorf("stats=%v (tong %d), total phan trang=%d; muon khop nhau va = 1", stats, sum, total)
		}
	})

	// LOW-4: lời mời tạo trước khi chuẩn hoá email còn lưu chữ hoa; tra bằng email đã chuẩn hoá vẫn phải thấy. Đổi lại
	// `invitee_email = ?` -> không tìm thấy, ĐỎ.
	t.Run("FindInvitedByEmail khong phan biet hoa thuong", func(t *testing.T) {
		student := model.User{Email: "inv-" + token + "@40study.test", PasswordHash: "x", UserName: "inv" + token}
		if err := db.Create(&student).Error; err != nil {
			t.Fatal(err)
		}
		inv := model.ParentInvitation{StudentUserID: student.ID, InviteeEmail: "Parent-" + token + "@Demo.COM",
			Relationship: "parent", Status: model.ParentInvitationStatusInvited, TokenHash: "low4-" + token,
			ExpiresAt: time.Now().Add(24 * time.Hour)}
		if err := db.Create(&inv).Error; err != nil {
			t.Fatal(err)
		}
		got, err := NewParentInvitationRepository(db).FindInvitedByEmail(ctx, "parent-"+token+"@demo.com")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].ID != inv.ID {
			t.Errorf("FindInvitedByEmail = %d loi moi, muon dung loi moi luu chu hoa %s", len(got), inv.ID)
		}
	})
}
