package service

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"study.com/v1/internal/model"
)

// Một buổi học (có phòng live) chỉ được nhắc MỘT lần cho mỗi người nhận ở mỗi mốc, dù phòng đã gắn buổi hay còn là
// phiên live tạo tay chưa gắn.
func TestLessonReminder_BuoiCoPhongLive_MoiNguoiMotNhacMoiMoc_Postgres(t *testing.T) {
	for _, linked := range []bool{true, false} {
		name := "phong_chua_gan_buoi"
		if linked {
			name = "phong_da_gan_buoi"
		}
		t.Run(name, func(t *testing.T) {
			f := newS2Fixture(t)
			teacher, student, parent := f.user("teacher"), f.user("student"), f.user("parent")
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			class := model.Class{Name: "Python", Status: "active"}
			must(f.db.Create(&class).Error)
			must(f.db.Create(&model.TeacherClass{TeacherID: teacher.ID, ClassID: class.ID}).Error)
			must(f.db.Create(&model.StudentClass{StudentID: student.ID, ClassID: class.ID, Status: "active"}).Error)
			must(f.db.Create(&model.ParentStudentRelation{ParentUserID: parent.ID, StudentUserID: student.ID, Status: "active", CanViewAttendance: true}).Error)

			start := time.Date(2026, 10, 15, 12, 30, 0, 0, time.UTC) // 19:30 giờ Việt Nam
			end := start.Add(time.Hour)
			topic := "Buổi 23: groupby và bảng tổng hợp"
			session := model.ClassSession{ClassID: class.ID, SessionNumber: 23, Topic: &topic, Status: model.SessionScheduled,
				Date: time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC), StartTime: "19:30", EndTime: "20:30"}
			session.CreatedAt = start.AddDate(0, 0, -10)
			must(f.db.Create(&session).Error)
			live := model.LivestreamSession{HostID: teacher.ID, ClassID: class.ID, Title: classSessionRoomTitle(&session), RoomName: uuid.NewString(),
				Status: model.LivestreamStatusScheduled, ScheduledAt: &start, ScheduledEndAt: &end, MaxViewers: 30}
			must(f.db.Create(&live).Error)
			if linked {
				must(f.db.Model(&session).Update("livestream_session_id", live.ID).Error)
			}

			svc := NewLessonReminderService(f.db, nil)
			for _, at := range []time.Time{start.Add(-15 * time.Minute), start.Add(-15*time.Minute + 30*time.Second), start, start.Add(30 * time.Second)} {
				must(svc.Sweep(context.Background(), at))
			}
			var notices []model.Notification
			must(f.db.Where("notification_type = ?", "lesson_reminder").Find(&notices).Error)
			per := map[string]int{}
			for _, n := range notices {
				per[n.UserID.String()+"|"+n.Title]++
			}
			for key, c := range per {
				if c != 1 {
					t.Errorf("%s nhận %d nhắc, muốn 1", key, c)
				}
			}
			if len(per) != 6 { // 3 người nhận x 2 mốc (T-15, đến giờ)
				t.Errorf("số cặp người-mốc=%d muốn 6: %v", len(per), per)
			}
		})
	}
}

// Tiêu đề phòng của buổi không lặp tiền tố "Buổi N" khi chủ đề đã có sẵn.
func TestClassSessionRoomTitle_KhongLapTienToBuoi(t *testing.T) {
	topic := func(s string) *string { return &s }
	cases := []struct {
		name  string
		topic *string
		want  string
	}{
		{"chu de da co tien to", topic("Buổi 23: groupby và bảng tổng hợp"), "Buổi 23: groupby và bảng tổng hợp"},
		{"tien to viet thuong, co khoang trang", topic("  buổi 5 - Pandas "), "buổi 5 - Pandas"},
		{"chu de thuong", topic("groupby"), "Buổi 23: groupby"},
		{"chu de bat dau bang chu Buổi nhung khong co so", topic("Buổi học thử"), "Buổi 23: Buổi học thử"},
		{"khong co chu de", nil, "Buổi 23 · Python"},
		{"chu de rong", topic("  "), "Buổi 23 · Python"},
	}
	for _, c := range cases {
		cs := &model.ClassSession{SessionNumber: 23, Topic: c.topic, Class: model.Class{Name: "Python"}}
		if got := classSessionRoomTitle(cs); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

// Phụ huynh tắt nhắc lịch học (reminder_settings loại class) thì không nhận nhắc của con; phụ huynh khác vẫn nhận.
func TestLessonReminder_PhuHuynhTatNhacLichHoc_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	teacher, student, mute, keep := f.user("teacher"), f.user("student"), f.user("parent-off"), f.user("parent-on")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	class := model.Class{Name: "Python", Status: "active"}
	must(f.db.Create(&class).Error)
	must(f.db.Create(&model.TeacherClass{TeacherID: teacher.ID, ClassID: class.ID}).Error)
	must(f.db.Create(&model.StudentClass{StudentID: student.ID, ClassID: class.ID, Status: "active"}).Error)
	for _, p := range []model.User{mute, keep} {
		must(f.db.Create(&model.ParentStudentRelation{ParentUserID: p.ID, StudentUserID: student.ID, Status: "active", CanViewAttendance: true}).Error)
	}
	must(f.db.Create(&model.ReminderSetting{UserID: mute.ID, EventType: "class", RemindBeforeMinutes: pq.Int32Array{15}, Channels: pq.StringArray{"in_app"}}).Error)
	must(f.db.Model(&model.ReminderSetting{}).Where("user_id = ?", mute.ID).Update("is_enabled", false).Error)
	must(f.db.Exec(`INSERT INTO class_sessions (id,class_id,session_number,date,start_time,end_time,status)
  VALUES (?, ?, 1, '2026-10-15', '10:00', '11:00', 'scheduled')`, uuid.New(), class.ID).Error)

	start := time.Date(2026, 10, 15, 3, 0, 0, 0, time.UTC)
	svc := NewLessonReminderService(f.db, nil)
	must(svc.Sweep(context.Background(), start.Add(-15*time.Minute)))
	must(svc.Sweep(context.Background(), start))
	count := func(u model.User) (n int64) {
		must(f.db.Model(&model.Notification{}).Where("user_id = ? AND notification_type = ?", u.ID, "lesson_reminder").Count(&n).Error)
		return n
	}
	if n := count(mute); n != 0 {
		t.Errorf("phụ huynh đã tắt nhắc vẫn nhận %d", n)
	}
	if n := count(keep); n != 2 {
		t.Errorf("phụ huynh còn bật nhận %d nhắc, muốn 2", n)
	}
}
