package service

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// lockedClassGate: chỉ một lớp bị khoá phí sàn.
type lockedClassGate struct{ class uuid.UUID }

func (g lockedClassGate) CourseLocked(context.Context, uuid.UUID) bool { return false }
func (g lockedClassGate) ClassLocked(_ context.Context, id uuid.UUID) bool {
	return id == g.class
}
func (g lockedClassGate) AssignmentLocked(context.Context, uuid.UUID) bool { return false }
func (g lockedClassGate) SessionLocked(context.Context, uuid.UUID) bool    { return false }
func (g lockedClassGate) TeacherLocked(context.Context, uuid.UUID) bool    { return false }
func (g lockedClassGate) LearnerCourseLocked(context.Context, uuid.UUID, uuid.UUID) bool {
	return false
}

// Lớp của đối tác hết hạn phí sàn: lượt quét T-15 không tạo phiên, không mở phòng, không gửi thông báo nào (kể cả
// nhắc giờ học). Gia hạn
// xong (lớp hết khoá), lượt quét sau mở phòng như thường.
func TestClassSessionLiveRoomSkipsPartnerLockedClass_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	cs := classSessionAt(f, 1, "10:15", "11:15", nil)
	var notesBefore int64
	f.db.Model(&model.Notification{}).Count(&notesBefore)

	locked := WithPartnerGate(context.Background(), lockedClassGate{class: f.classID})
	if err := rooms.Sweep(locked, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	if err := NewLessonReminderService(f.db, nil).Sweep(locked, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	if got := reloadClassSession(t, f, cs.ID); got.LivestreamSessionID != nil {
		t.Fatalf("lớp bị khoá phí sàn không được gắn / mở phòng: %+v", got.LivestreamSession)
	}
	var lives, notes int64
	f.db.Model(&model.LivestreamSession{}).Where("class_id = ?", f.classID).Count(&lives)
	f.db.Model(&model.Notification{}).Count(&notes)
	if lives != 0 || notes != notesBefore {
		t.Fatalf("lớp bị khoá: %d phiên live, %d thông báo mới; muốn 0 và 0", lives, notes-notesBefore)
	}

	unlocked := WithPartnerGate(context.Background(), lockedClassGate{})
	if err := rooms.Sweep(unlocked, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	if got := reloadClassSession(t, f, cs.ID); got.LivestreamSessionID == nil || got.LivestreamSession.Status != model.LivestreamStatusLive {
		t.Fatalf("hết khoá: lượt quét sau phải mở phòng: %+v", got.LivestreamSession)
	}
}

// Nhắc giờ học (không có phòng live) cho lớp của đối tác hết hạn: không ai trong lớp nhận nhắc; hết khoá thì nhắc như
// thường.
func TestLessonReminderSkipsPartnerLockedClass_Postgres(t *testing.T) {
	f, _ := newClassSessionLiveRoomFixture(t)
	classSessionAt(f, 1, "10:15", "11:15", nil)
	reminders := NewLessonReminderService(f.db, nil)
	count := func() int64 {
		var n int64
		f.db.Model(&model.Notification{}).Where("notification_type = ? AND user_id IN ?", "lesson_reminder",
			[]uuid.UUID{f.teacher, f.student}).Count(&n)
		return n
	}

	if err := reminders.Sweep(WithPartnerGate(context.Background(), lockedClassGate{class: f.classID}), liveRoomNow); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 0 {
		t.Fatalf("lớp bị khoá phí sàn: %d nhắc giờ học, muốn 0", n)
	}
	if err := reminders.Sweep(WithPartnerGate(context.Background(), lockedClassGate{}), liveRoomNow); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 2 {
		t.Fatalf("hết khoá: giảng viên và học viên phải được nhắc, có %d", n)
	}
}
