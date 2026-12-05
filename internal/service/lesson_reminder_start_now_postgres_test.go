package service

// Buổi "Dạy ngay" có giờ bắt đầu = phút hiện tại nên mốc "Đến giờ vào học" tới hạn ngay khi buổi vừa tạo, trong lúc giảng
// viên đã ở trong lớp. Nhắc đó không có nghĩa: buổi tạo ngay sau giờ bắt đầu của nó không được nhắc "đến giờ". Buổi đặt
// lịch từ trước vẫn nhắc như thường. Postgres thật (lịch đọc bằng SQL).

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

func TestLessonReminder_NoDueNowReminderForSessionCreatedAtItsStart_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	teacher, student := f.user("sn-teacher"), f.user("sn-student")
	class := model.Class{Name: "Dạy ngay nhắc giờ", Status: "active"}
	must(f.db.Create(&class).Error)
	must(f.db.Create(&model.TeacherClass{TeacherID: teacher.ID, ClassID: class.ID}).Error)
	must(f.db.Create(&model.StudentClass{StudentID: student.ID, ClassID: class.ID, Status: "active"}).Error)

	// Hai buổi cùng giờ 10:00 VN (03:00 UTC) ở hai ngày khác nhau cho khỏi trùng: Sweep chạy ở 10:00:30 ngày tương ứng.
	// Buổi "Dạy ngay": tạo lúc 10:00:20 (sau giờ bắt đầu 10:00). Buổi đặt lịch: tạo từ hôm trước.
	startNow, scheduled := uuid.New(), uuid.New()
	dayNow, dayScheduled := time.Date(2026, 10, 15, 3, 0, 0, 0, time.UTC), time.Date(2026, 10, 16, 3, 0, 0, 0, time.UTC)
	must(f.db.Exec(`INSERT INTO class_sessions (id,class_id,session_number,date,start_time,end_time,status,created_at)
  VALUES (?, ?, 1, '2026-10-15', '10:00', '11:00', 'scheduled', ?)`, startNow, class.ID, dayNow.Add(20*time.Second)).Error)
	must(f.db.Exec(`INSERT INTO class_sessions (id,class_id,session_number,date,start_time,end_time,status,created_at)
  VALUES (?, ?, 2, '2026-10-16', '10:00', '11:00', 'scheduled', ?)`, scheduled, class.ID, dayScheduled.Add(-24*time.Hour)).Error)

	svc := NewLessonReminderService(f.db, nil)
	count := func(user uuid.UUID, ref uuid.UUID) int64 {
		var n int64
		must(f.db.Model(&model.Notification{}).Where("user_id = ? AND notification_type = ? AND reference_id = ?", user, "lesson_reminder", ref).Count(&n).Error)
		return n
	}
	must(svc.Sweep(ctx, dayNow.Add(30*time.Second)))
	must(svc.Sweep(ctx, dayScheduled.Add(30*time.Second)))

	for _, who := range []uuid.UUID{teacher.ID, student.ID} {
		if n := count(who, startNow); n != 0 {
			t.Errorf("buổi tạo ngay sau giờ bắt đầu: %s vẫn nhận %d nhắc \"đến giờ\"", who, n)
		}
		if n := count(who, scheduled); n != 1 {
			t.Errorf("buổi đặt lịch từ trước: %s nhận %d nhắc \"đến giờ\", muốn 1", who, n)
		}
	}
}
