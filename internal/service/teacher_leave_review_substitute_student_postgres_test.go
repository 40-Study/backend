package service

// Postgres thật: duyệt đơn xin nghỉ có người dạy thay thì lịch học viên hiện tên người dạy thay (không phải giảng viên chính)
// và học viên + phụ huynh đang liên kết của lớp nhận thông báo đổi người dạy.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestTeacherLeaveReview_DayThayHienTrenLichHocVienVaBaoHocVienPhuHuynh(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	student := e.enrolled(t)
	// Lịch học viên chỉ hiện lớp của khoá mà họ còn ghi danh.
	enrollInCourse(t, e.f.db, student.ID, *e.class.CourseID)
	parent, strangerParent := e.f.user("parent"), e.f.user("stranger-parent")
	mustCreate(t, e.f.db, &model.ParentStudentRelation{ParentUserID: parent.ID, StudentUserID: student.ID, Status: model.ParentStudentStatusActive})
	// Liên kết đã thu hồi không nhận thông báo.
	mustCreate(t, e.f.db, &model.ParentStudentRelation{ParentUserID: strangerParent.ID, StudentUserID: student.ID, Status: "revoked"})

	day := ictDateOffset(2)
	sess := e.session(t, day, "08:00", "09:00", nil)
	other := e.session(t, ictDateOffset(3), "08:00", "09:00", nil)
	created := e.request(t, e.coTeacher, sess, &e.substitute)

	timetable := func() map[string]dto.TimetableEntryDTO {
		out, err := e.svc.GetMyTimetableWithSessions(ctx, student.ID, "STUDENT", day.AddDate(0, 0, -1), day.AddDate(0, 0, 3), dto.TimetableOrgFilter{})
		if err != nil {
			t.Fatal(err)
		}
		byDate := map[string]dto.TimetableEntryDTO{}
		for _, en := range out.Entries {
			if en.SessionID != nil {
				byDate[*en.Date] = en
			}
		}
		return byDate
	}
	before := timetable()[day.Format("2006-01-02")]
	mainName := e.coTeacher.UserName
	if before.TeacherName != mainName {
		t.Fatalf("trước khi duyệt phải hiện giảng viên chính %q: %+v", mainName, before)
	}

	if _, err := e.review.Approve(ctx, e.creator.ID, false, created.ID, dto.ReviewTeacherLeaveRequestDTO{}); err != nil {
		t.Fatal(err)
	}

	after := timetable()
	got := after[day.Format("2006-01-02")]
	if got.SubstituteTeacherID == nil || *got.SubstituteTeacherID != e.substitute.ID {
		t.Fatalf("buổi đổi người dạy phải mang substitute_teacher_id: %+v", got)
	}
	if got.TeacherName == mainName || got.TeacherName == "" {
		t.Fatalf("lịch học viên vẫn hiện giảng viên cũ %q (tên giảng viên chính %q)", got.TeacherName, mainName)
	}
	if want := e.substitute.UserName; got.TeacherName != want {
		t.Fatalf("teacher_name = %q, muốn tên người dạy thay %q", got.TeacherName, want)
	}
	if o := after[ictDateOffset(3).Format("2006-01-02")]; o.TeacherName != mainName || o.SessionID == nil || *o.SessionID != other.ID {
		t.Fatalf("buổi khác không đổi người dạy phải giữ giảng viên chính: %+v", o)
	}

	var forStudent, forParent *dto.CreateNotificationDTO
	for i, n := range e.notifier.sent {
		switch n.NotificationType {
		case model.NotificationTypeSessionSubstituteChanged:
			forStudent = &e.notifier.sent[i]
		case model.NotificationTypeChildSubstituteChanged:
			forParent = &e.notifier.sent[i]
		}
	}
	// Mọi học viên đang học lớp đều nhận (gồm học viên có sẵn của fixture), giảng viên thì không.
	if forStudent == nil || len(forStudent.UserIDs) != 2 || !containsUUID(forStudent.UserIDs, student.ID) || !containsUUID(forStudent.UserIDs, e.student.ID) {
		t.Fatalf("thông báo cho học viên = %+v", forStudent)
	}
	if forParent == nil || len(forParent.UserIDs) != 1 || forParent.UserIDs[0] != parent.ID {
		t.Fatalf("thông báo cho phụ huynh = %+v", forParent)
	}
	if forStudent.ReferenceID == nil || *forStudent.ReferenceID != sess.ID {
		t.Fatalf("reference buổi = %v", forStudent.ReferenceID)
	}
}

func containsUUID(ids []uuid.UUID, id uuid.UUID) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}
