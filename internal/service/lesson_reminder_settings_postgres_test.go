package service

// LessonReminderService.Sweep phải nhắc theo reminder_settings của TỪNG người nhận (bug: luôn nhắc T−15, tắt nhắc
// hay đổi phút đều không có tác dụng). Chạy Postgres thật: lịch đọc bằng SQL nên không giả lập được bằng fake.

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"study.com/v1/internal/model"
)

func TestLessonReminder_NhacTheoCaiDatTungNguoi_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	teacher, off, early, both := f.user("rem-teacher"), f.user("rem-off"), f.user("rem-60"), f.user("rem-both")
	class := model.Class{Name: "Nhắc theo cài đặt", Status: "active"}
	must(f.db.Create(&class).Error)
	must(f.db.Create(&model.TeacherClass{TeacherID: teacher.ID, ClassID: class.ID}).Error)
	for _, u := range []model.User{off, early, both} {
		must(f.db.Create(&model.StudentClass{StudentID: u.ID, ClassID: class.ID, Status: "active"}).Error)
	}
	// teacher: chưa lưu (mặc định 15 phút); off: tắt loại class; early: chỉ 60 phút; both: 15 và 60 phút.
	for _, rs := range []model.ReminderSetting{
		{UserID: off.ID, EventType: "class", RemindBeforeMinutes: pq.Int32Array{15}, Channels: pq.StringArray{"in_app"}},
		{UserID: early.ID, EventType: "class", RemindBeforeMinutes: pq.Int32Array{60}, Channels: pq.StringArray{"in_app"}, IsEnabled: true},
		{UserID: both.ID, EventType: "class", RemindBeforeMinutes: pq.Int32Array{15, 60}, Channels: pq.StringArray{"in_app"}, IsEnabled: true},
		// Cấu hình livestream không được áp cho buổi học của lớp.
		{UserID: early.ID, EventType: "livestream", RemindBeforeMinutes: pq.Int32Array{30}, Channels: pq.StringArray{"in_app"}, IsEnabled: true},
	} {
		must(f.db.Create(&rs).Error)
	}
	// is_enabled có default:true nên GORM bỏ qua false khi Create: tắt bằng UPDATE.
	must(f.db.Model(&model.ReminderSetting{}).Where("user_id = ? AND event_type = 'class'", off.ID).Update("is_enabled", false).Error)

	// Buổi 10:00 giờ Việt Nam = 03:00 UTC.
	start := time.Date(2026, 10, 15, 3, 0, 0, 0, time.UTC)
	sessionID := uuid.New()
	must(f.db.Exec(`INSERT INTO class_sessions (id,class_id,session_number,date,start_time,end_time,status)
  VALUES (?, ?, 1, '2026-10-15', '10:00', '11:00', 'scheduled')`, sessionID, class.ID).Error)

	svc := NewLessonReminderService(f.db, nil)
	titles := func(u model.User) map[string]int {
		t.Helper()
		var list []model.Notification
		must(f.db.Where("user_id = ? AND notification_type = ?", u.ID, "lesson_reminder").Find(&list).Error)
		got := map[string]int{}
		for _, n := range list {
			got[n.Title]++
		}
		return got
	}
	expect := func(step string, u model.User, want map[string]int) {
		t.Helper()
		got := titles(u)
		if len(got) != len(want) {
			t.Errorf("%s: %s nhận %v, muốn %v", step, u.UserName, got, want)
			return
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s: %s nhận %v, muốn %v", step, u.UserName, got, want)
				return
			}
		}
	}

	// T−60: chỉ người chọn 60 phút nhận; quét lặp lại (worker song song/thử lại) không tạo bản trùng.
	must(svc.Sweep(ctx, start.Add(-60*time.Minute)))
	must(svc.Sweep(ctx, start.Add(-59*time.Minute)))
	h1 := "Lớp học bắt đầu sau 1 giờ"
	expect("T-60", teacher, map[string]int{})
	expect("T-60", off, map[string]int{})
	expect("T-60", early, map[string]int{h1: 1})
	expect("T-60", both, map[string]int{h1: 1})

	// T−30: mốc livestream 30 phút của early không áp cho buổi học.
	must(svc.Sweep(ctx, start.Add(-30*time.Minute)))
	expect("T-30", early, map[string]int{h1: 1})

	// T−15: người chưa lưu (mặc định) và người chọn 15 nhận; người tắt và người chỉ chọn 60 không nhận.
	must(svc.Sweep(ctx, start.Add(-15*time.Minute)))
	m15 := "Lớp học bắt đầu sau 15 phút"
	expect("T-15", teacher, map[string]int{m15: 1})
	expect("T-15", off, map[string]int{})
	expect("T-15", early, map[string]int{h1: 1})
	expect("T-15", both, map[string]int{h1: 1, m15: 1})

	// Giờ bắt đầu: mọi người đang bật nhận "Đến giờ vào học"; người đã tắt không nhận gì.
	must(svc.Sweep(ctx, start))
	s0 := "Đến giờ vào học"
	expect("T0", teacher, map[string]int{m15: 1, s0: 1})
	expect("T0", off, map[string]int{})
	expect("T0", early, map[string]int{h1: 1, s0: 1})
	expect("T0", both, map[string]int{h1: 1, m15: 1, s0: 1})
}

// Buổi live lẻ (không gắn buổi học) theo cấu hình "livestream": tắt livestream thì không nhận, dù loại class đang bật.
func TestLessonReminder_LiveLeTheoCaiDatLivestream_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	host, student, muted := f.user("live-host"), f.user("live-student"), f.user("live-muted")
	class := model.Class{Name: "Live lẻ", Status: "active"}
	must(f.db.Create(&class).Error)
	must(f.db.Create(&model.TeacherClass{TeacherID: host.ID, ClassID: class.ID}).Error)
	for _, u := range []model.User{student, muted} {
		must(f.db.Create(&model.StudentClass{StudentID: u.ID, ClassID: class.ID, Status: "active"}).Error)
	}
	must(f.db.Create(&model.ReminderSetting{UserID: muted.ID, EventType: "class", RemindBeforeMinutes: pq.Int32Array{15}, Channels: pq.StringArray{"in_app"}, IsEnabled: true}).Error)
	must(f.db.Create(&model.ReminderSetting{UserID: muted.ID, EventType: "livestream", RemindBeforeMinutes: pq.Int32Array{15}, Channels: pq.StringArray{"in_app"}}).Error)
	must(f.db.Model(&model.ReminderSetting{}).Where("user_id = ? AND event_type = 'livestream'", muted.ID).Update("is_enabled", false).Error)

	now := time.Date(2026, 10, 15, 3, 0, 0, 0, time.UTC)
	start, end := now.Add(15*time.Minute), now.Add(75*time.Minute)
	live := model.LivestreamSession{HostID: host.ID, ClassID: class.ID, Title: "Live lẻ", RoomName: uuid.NewString(), Status: model.LivestreamStatusScheduled, ScheduledAt: &start, ScheduledEndAt: &end, MaxViewers: 30}
	must(f.db.Create(&live).Error)
	must(NewLessonReminderService(f.db, nil).Sweep(ctx, now))

	count := func(u model.User) int64 {
		t.Helper()
		var n int64
		must(f.db.Model(&model.Notification{}).Where("user_id = ? AND notification_type = ?", u.ID, "lesson_reminder").Count(&n).Error)
		return n
	}
	if n := count(student); n != 1 {
		t.Errorf("học viên chưa lưu cấu hình nhận %d nhắc live, muốn 1", n)
	}
	if n := count(host); n != 1 {
		t.Errorf("host nhận %d nhắc live, muốn 1", n)
	}
	if n := count(muted); n != 0 {
		t.Errorf("đã tắt nhắc livestream mà vẫn nhận %d", n)
	}
}

// Câu SQL của bộ quét qua GORM + pgx thật: tập mốc truyền dạng pq.Int64Array vào CAST(@offsets AS int[]), tham số có
// tên @from/@to/@now dùng nhiều lần, và DISTINCT unnest(remind_before_minutes) đọc vào []int32. Lỗi binding ở đây chỉ
// lộ ra trên Postgres thật nên tách test riêng.
func TestLessonReminder_SQLBindingMocNhac_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	a, b := f.user("bind-a"), f.user("bind-b")
	// configuredReminderOffsets: mặc định 15 + mốc của dòng ĐANG BẬT loại class/livestream, bỏ mốc ngoài 1..1440,
	// bỏ loại assignment/quiz và dòng đã tắt.
	for _, rs := range []model.ReminderSetting{
		{UserID: a.ID, EventType: "class", RemindBeforeMinutes: pq.Int32Array{60, 15, 0, 5000}, Channels: pq.StringArray{"in_app"}, IsEnabled: true},
		{UserID: a.ID, EventType: "livestream", RemindBeforeMinutes: pq.Int32Array{30}, Channels: pq.StringArray{"in_app"}, IsEnabled: true},
		{UserID: a.ID, EventType: "quiz", RemindBeforeMinutes: pq.Int32Array{45}, Channels: pq.StringArray{"in_app"}, IsEnabled: true},
		{UserID: b.ID, EventType: "class", RemindBeforeMinutes: pq.Int32Array{120}, Channels: pq.StringArray{"in_app"}},
	} {
		must(f.db.Create(&rs).Error)
	}
	must(f.db.Model(&model.ReminderSetting{}).Where("user_id = ? AND event_type = 'class'", b.ID).Update("is_enabled", false).Error)
	svc := NewLessonReminderService(f.db, nil)
	offsets, err := svc.configuredReminderOffsets(ctx)
	must(err)
	if want := []int{15, 30, 60}; !reflect.DeepEqual(offsets, want) {
		t.Fatalf("configuredReminderOffsets = %v, muốn %v", offsets, want)
	}

	class := model.Class{Name: "Binding", Status: "active"}
	must(f.db.Create(&class).Error)
	start := time.Date(2026, 10, 15, 3, 0, 0, 0, time.UTC) // 10:00 giờ Việt Nam
	sessionID := uuid.New()
	must(f.db.Exec(`INSERT INTO class_sessions (id,class_id,session_number,date,start_time,end_time,status)
  VALUES (?, ?, 1, '2026-10-15', '10:00', '11:00', 'scheduled')`, sessionID, class.ID).Error)
	found := func(now time.Time, offsets []int) bool {
		t.Helper()
		list, err := svc.dueOccurrences(ctx, now, offsets)
		must(err)
		for _, o := range list {
			if o.ID == sessionID {
				if !o.StartsAt.Equal(start) {
					t.Fatalf("starts_at = %v, muốn %v", o.StartsAt, start)
				}
				return true
			}
		}
		return false
	}
	if !found(start.Add(-60*time.Minute), []int{15, 60}) {
		t.Error("T−60 với mốc [15 60] phải trả buổi học")
	}
	if found(start.Add(-60*time.Minute), []int{15}) {
		t.Error("T−60 mà không ai cấu hình 60 thì không được trả buổi học")
	}
	if found(start.Add(-40*time.Minute), []int{15, 60}) {
		t.Error("giữa hai mốc thì không được trả buổi học")
	}
	if !found(start.Add(time.Minute), []int{15}) {
		t.Error("vừa tới giờ bắt đầu phải trả buổi học (nhắc Đến giờ vào học)")
	}
}
