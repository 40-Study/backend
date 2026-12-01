package service

import (
	"context"
	"testing"

	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Lịch sắp tới của phụ huynh bỏ buổi hôm nay đã qua giờ kết thúc; buổi đang diễn ra vẫn hiện. Buổi nằm trong lớp học
// của con thì trạng thái cũng tính từ giờ, cùng một hàm với giảng viên.
func TestParentViews_UseDerivedSessionStatus(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	parent, student := f.user("derived-parent"), f.user("derived-student")
	class := model.Class{Name: "Lớp phụ huynh", Status: "active"}
	mustCreate(t, f.db, &class)
	mustCreate(t, f.db, &model.StudentClass{StudentID: student.ID, ClassID: class.ID, Status: "active"})
	mustCreate(t, f.db, &model.ParentStudentRelation{ParentUserID: parent.ID, StudentUserID: student.ID, Status: "active", CanViewAttendance: true})

	today := ictDateOffset(0)
	ended := model.ClassSession{ClassID: class.ID, SessionNumber: 1, Date: today, StartTime: "00:00", EndTime: "00:01", Status: model.SessionScheduled}
	running := model.ClassSession{ClassID: class.ID, SessionNumber: 2, Date: today, StartTime: "00:00", EndTime: "23:59", Status: model.SessionScheduled}
	mustCreate(t, f.db, &ended)
	mustCreate(t, f.db, &running)

	svc := &ParentDashboardService{parentStudentRepo: repository.NewParentStudentRepository(f.db), scheduleRepo: repository.NewScheduleRepository(f.db)}
	schedule, err := svc.GetChildSchedule(ctx, parent.ID, student.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(schedule.UpcomingSessions) != 1 || schedule.UpcomingSessions[0].ID != running.ID.String() {
		t.Errorf("upcoming = %+v, muốn chỉ buổi đang diễn ra", schedule.UpcomingSessions)
	}

	row := func(sess model.ClassSession) repository.ChildClassSession {
		return repository.ChildClassSession{ID: sess.ID, SessionNumber: sess.SessionNumber, Date: sess.Date,
			StartTime: sess.StartTime, EndTime: sess.EndTime, Status: string(sess.Status)}
	}
	if got := childClassSessionDto(row(ended), false); got.Status != string(model.SessionCompleted) {
		t.Errorf("buổi đã qua giờ kết thúc: status=%q, muốn completed", got.Status)
	}
	if got := childClassSessionDto(row(running), false); got.Status != string(model.SessionInProgress) {
		t.Errorf("buổi đang diễn ra: status=%q, muốn in_progress", got.Status)
	}
	cancelled := row(ended)
	cancelled.Status = string(model.SessionCancelled)
	if got := childClassSessionDto(cancelled, false); got.Status != string(model.SessionCancelled) {
		t.Errorf("buổi huỷ phải giữ nguyên: %q", got.Status)
	}
}
