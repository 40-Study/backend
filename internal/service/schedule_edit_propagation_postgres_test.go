package service

// Postgres thật: sửa/xoá lịch tuần lan sang các buổi sắp tới đã sinh từ lịch (schedule_edit_propagation.go), và chặn trùng lịch giảng viên.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

type propagationEnv struct {
	*teacherScheduleEnv
	notes    *fakeSessionNotifier
	schedule model.ClassSchedule
	sessions []model.ClassSession // 3 buổi thứ hai 08:00-09:00 liên tiếp, đều sau hôm nay
}

func newPropagationEnv(t *testing.T) *propagationEnv {
	t.Helper()
	e := &propagationEnv{teacherScheduleEnv: newTeacherScheduleEnv(t), notes: &fakeSessionNotifier{}}
	e.svc.WithSessionNotifier(e.notes)
	e.schedule = e.teacherScheduleEnv.schedule(t, e.class.ID, time.Monday, "08:00", "09:00")
	first := futureMonday()
	for i := 0; i < 3; i++ {
		e.sessions = append(e.sessions, e.fromSchedule(t, first.AddDate(0, 0, 7*i), "08:00", "09:00", i+1))
	}
	return e
}

func (e *propagationEnv) fromSchedule(t *testing.T, day time.Time, start, end string, number int) model.ClassSession {
	t.Helper()
	s := model.ClassSession{ClassID: e.class.ID, ScheduleID: &e.schedule.ID, SessionNumber: number, Date: day,
		StartTime: model.TimeOfDay(start), EndTime: model.TimeOfDay(end), Status: model.SessionScheduled}
	mustCreate(t, e.f.db, &s)
	return s
}

func (e *propagationEnv) reload(t *testing.T, id uuid.UUID) model.ClassSession {
	t.Helper()
	var s model.ClassSession
	if err := e.f.db.Where("id = ?", id).First(&s).Error; err != nil {
		t.Fatalf("đọc lại buổi %s: %v", id, err)
	}
	return s
}

func (e *propagationEnv) exists(id uuid.UUID) bool {
	var n int64
	e.f.db.Model(&model.ClassSession{}).Where("id = ?", id).Count(&n)
	return n == 1
}

func (e *propagationEnv) update(req dto.UpdateClassScheduleDTO) (*dto.ClassScheduleResponseDTO, error) {
	return e.svc.UpdateSchedule(context.Background(), e.schedule.ID, e.coTeacher.ID, false, req)
}

func wantSlot(t *testing.T, got model.ClassSession, day time.Time, start, end string) {
	t.Helper()
	if ymd(dateOnly(got.Date)) != ymd(day) || string(got.StartTime) != start || string(got.EndTime) != end {
		t.Fatalf("buổi %d = %s %s-%s, muốn %s %s-%s", got.SessionNumber, ymd(dateOnly(got.Date)), got.StartTime, got.EndTime, ymd(day), start, end)
	}
}

func knownError(t *testing.T, err error, status int, code string) *apperr.KnownError {
	t.Helper()
	var known *apperr.KnownError
	if !errors.As(err, &known) || known.Status != status || known.Code != code {
		t.Fatalf("err = %v, muốn KnownError %d %s", err, status, code)
	}
	return known
}

func TestUpdateSchedule_MovesFutureUnattendedSessionsAndKeepsSubstitute(t *testing.T) {
	e := newPropagationEnv(t)
	if err := e.f.db.Model(&model.ClassSession{}).Where("id = ?", e.sessions[1].ID).Update("substitute_teacher_id", e.substitute.ID).Error; err != nil {
		t.Fatal(err)
	}
	day, start, end := 3, "10:00", "11:30"
	if _, err := e.update(dto.UpdateClassScheduleDTO{DayOfWeek: &day, StartTime: &start, EndTime: &end}); err != nil {
		t.Fatal(err)
	}
	for i, s := range e.sessions {
		got := e.reload(t, s.ID)
		wantSlot(t, got, futureMonday().AddDate(0, 0, 7*i+2), "10:00", "11:30") // thứ tư cùng tuần
		if got.SessionNumber != s.SessionNumber || got.ScheduleID == nil || *got.ScheduleID != e.schedule.ID {
			t.Fatalf("buổi dời phải giữ số buổi và lịch: %+v", got)
		}
	}
	if got := e.reload(t, e.sessions[1].ID); got.SubstituteTeacherID == nil || *got.SubstituteTeacherID != e.substitute.ID {
		t.Fatalf("buổi dời phải giữ giảng viên dạy thay: %+v", got.SubstituteTeacherID)
	}
	if n := e.sessionCount(e.class.ID); n != 3 {
		t.Fatalf("có %d buổi, muốn 3 (không sinh trùng)", n)
	}
	var toStudent *recordedNotice
	for i := range e.notes.sent {
		if e.notes.sent[i].refType == "student_schedule" {
			toStudent = &e.notes.sent[i]
		}
	}
	if toStudent == nil || !strings.Contains(toStudent.content, "Thứ tư 10:00-11:30") || !strings.Contains(toStudent.content, "dời 3 buổi") {
		t.Fatalf("học viên phải được báo lịch mới: %+v", e.notes.sent)
	}
}

func TestUpdateSchedule_LeavesPastAttendedMakeupEditedAndCancelledSessions(t *testing.T) {
	e := newPropagationEnv(t)
	past := e.fromSchedule(t, futureMonday().AddDate(0, 0, -28), "08:00", "09:00", 10)
	attended := e.fromSchedule(t, futureMonday().AddDate(0, 0, 21), "08:00", "09:00", 11)
	student := e.enrolled(t)
	mustCreate(t, e.f.db, &model.SessionAttendance{SessionID: attended.ID, StudentID: student.ID, Status: model.AttendancePresent})
	makeup := e.fromSchedule(t, futureMonday().AddDate(0, 0, 28), "08:00", "09:00", 12)
	if err := e.f.db.Model(&model.ClassSession{}).Where("id = ?", makeup.ID).Update("makeup_for_session_id", past.ID).Error; err != nil {
		t.Fatal(err)
	}
	edited := e.fromSchedule(t, futureMonday().AddDate(0, 0, 35), "14:00", "15:00", 13) // đã sửa giờ riêng
	cancelled := e.fromSchedule(t, futureMonday().AddDate(0, 0, 42), "08:00", "09:00", 14)
	if err := e.f.db.Model(&model.ClassSession{}).Where("id = ?", cancelled.ID).Update("status", model.SessionCancelled).Error; err != nil {
		t.Fatal(err)
	}

	start, end := "10:00", "11:00"
	if _, err := e.update(dto.UpdateClassScheduleDTO{StartTime: &start, EndTime: &end}); err != nil {
		t.Fatal(err)
	}
	wantSlot(t, e.reload(t, past.ID), futureMonday().AddDate(0, 0, -28), "08:00", "09:00")
	wantSlot(t, e.reload(t, attended.ID), futureMonday().AddDate(0, 0, 21), "08:00", "09:00")
	wantSlot(t, e.reload(t, makeup.ID), futureMonday().AddDate(0, 0, 28), "08:00", "09:00")
	wantSlot(t, e.reload(t, edited.ID), futureMonday().AddDate(0, 0, 35), "14:00", "15:00")
	if got := e.reload(t, cancelled.ID); got.Status != model.SessionCancelled {
		t.Fatalf("buổi đã huỷ phải giữ nguyên: %+v", got)
	}
	wantSlot(t, e.reload(t, e.sessions[0].ID), futureMonday(), "10:00", "11:00") // buổi còn nguyên thì vẫn dời
	if n := e.sessionCount(e.class.ID); n != 8 {
		t.Fatalf("có %d buổi, muốn 8: không sinh thêm ở tuần đã huỷ/đã có buổi", n)
	}
}

func TestUpdateSchedule_ShrinkingEffectiveUntilDeletesFutureSessionsOutsideRange(t *testing.T) {
	e := newPropagationEnv(t)
	until := ymd(futureMonday().AddDate(0, 0, 7))
	if _, err := e.update(dto.UpdateClassScheduleDTO{EffectiveUntil: &until}); err != nil {
		t.Fatal(err)
	}
	if !e.exists(e.sessions[0].ID) || !e.exists(e.sessions[1].ID) || e.exists(e.sessions[2].ID) {
		t.Fatalf("chỉ buổi sau effective_until bị xoá: %v %v %v", e.exists(e.sessions[0].ID), e.exists(e.sessions[1].ID), e.exists(e.sessions[2].ID))
	}
}

func TestUpdateSchedule_ConflictReturns409AndChangesNothing(t *testing.T) {
	e := newPropagationEnv(t)
	// Buổi lẻ của lớp chiếm đúng chỗ buổi thứ hai sẽ được dời tới (thứ tư tuần 2, 10:00-11:00).
	clashDay := futureMonday().AddDate(0, 0, 7+2)
	e.session(t, clashDay, "10:30", "11:30", nil)
	day, start, end := 3, "10:00", "11:00"
	_, err := e.update(dto.UpdateClassScheduleDTO{DayOfWeek: &day, StartTime: &start, EndTime: &end})
	known := knownError(t, err, 409, "SCHEDULE_CHANGE_CONFLICT")
	if !strings.Contains(known.Message, clashDay.Format("02/01/2006")) {
		t.Fatalf("thông báo phải nêu ngày trùng %s: %s", clashDay.Format("02/01/2006"), known.Message)
	}
	for i, s := range e.sessions {
		wantSlot(t, e.reload(t, s.ID), futureMonday().AddDate(0, 0, 7*i), "08:00", "09:00")
	}
	var sch model.ClassSchedule
	if err := e.f.db.First(&sch, "id = ?", e.schedule.ID).Error; err != nil {
		t.Fatal(err)
	}
	if sch.DayOfWeek != 1 || sch.StartTime != "08:00" {
		t.Fatalf("lịch phải giữ nguyên khi có xung đột: %+v", sch)
	}
}

func TestUpdateSchedule_RoomOnlyEditLeavesSessionsAndSendsNoNotice(t *testing.T) {
	e := newPropagationEnv(t)
	room := "P.301"
	if _, err := e.update(dto.UpdateClassScheduleDTO{Room: &room}); err != nil {
		t.Fatal(err)
	}
	for i, s := range e.sessions {
		wantSlot(t, e.reload(t, s.ID), futureMonday().AddDate(0, 0, 7*i), "08:00", "09:00")
	}
	if len(e.notes.sent) != 0 {
		t.Fatalf("chỉ đổi phòng không được báo đổi lịch: %+v", e.notes.sent)
	}
}

func TestUpdateSchedule_ExtendingEffectiveFromFillsOnlyNewlyCoveredWeeks(t *testing.T) {
	e := newPropagationEnv(t)
	// Lịch cũ chỉ phủ từ tuần 3; tuần 1 và 3 có buổi (dữ liệu cũ), tuần 2 trống vì luật cũ chưa phủ tới.
	if err := e.f.db.Model(&model.ClassSchedule{}).Where("id = ?", e.schedule.ID).
		Update("effective_from", futureMonday().AddDate(0, 0, 14)).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.f.db.Delete(&model.ClassSession{}, "id = ?", e.sessions[1].ID).Error; err != nil {
		t.Fatal(err)
	}
	from := ymd(futureMonday())
	if _, err := e.update(dto.UpdateClassScheduleDTO{EffectiveFrom: &from}); err != nil {
		t.Fatal(err)
	}
	var got []model.ClassSession
	e.f.db.Where("class_id = ?", e.class.ID).Order("date").Find(&got)
	if len(got) != 3 {
		t.Fatalf("có %d buổi, muốn 3 (tuần 2 được sinh bù)", len(got))
	}
	wantSlot(t, got[1], futureMonday().AddDate(0, 0, 7), "08:00", "09:00")
	if got[1].ScheduleID == nil || *got[1].ScheduleID != e.schedule.ID {
		t.Fatalf("buổi sinh thêm phải thuộc lịch: %+v", got[1])
	}
}

func TestDeleteSchedule_RemovesFutureUnattendedSessionsOnly(t *testing.T) {
	e := newPropagationEnv(t)
	past := e.fromSchedule(t, futureMonday().AddDate(0, 0, -28), "08:00", "09:00", 10)
	attended := e.sessions[2]
	student := e.enrolled(t)
	mustCreate(t, e.f.db, &model.SessionAttendance{SessionID: attended.ID, StudentID: student.ID, Status: model.AttendancePresent})
	if err := e.svc.DeleteSchedule(context.Background(), e.schedule.ID, e.coTeacher.ID, false); err != nil {
		t.Fatal(err)
	}
	if e.exists(e.sessions[0].ID) || e.exists(e.sessions[1].ID) {
		t.Fatal("buổi sắp tới chưa điểm danh phải bị xoá cùng lịch")
	}
	if !e.exists(past.ID) || !e.exists(attended.ID) {
		t.Fatal("buổi đã qua và buổi đã điểm danh phải giữ lại")
	}
}

func TestCreateSchedule_BlocksOverlapWithTeacherOtherClassWith409(t *testing.T) {
	e := newPropagationEnv(t)
	other := model.Class{Name: "Lớp cùng giảng viên", Status: "active"}
	mustCreate(t, e.f.db, &other)
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.coTeacher.ID, ClassID: other.ID, Role: "primary"})
	mustCreate(t, e.f.db, &model.ClassSchedule{ClassID: other.ID, DayOfWeek: 2, StartTime: "18:30", EndTime: "19:30", IsActive: true, EffectiveFrom: ictDateOffset(-30)})

	ctx := context.Background()
	req := dto.CreateClassScheduleDTO{DayOfWeek: intPtr(2), StartTime: "18:00", EndTime: "19:00", EffectiveFrom: ymd(ictDateOffset(0))}
	_, err := e.svc.CreateSchedule(ctx, e.class.ID, e.coTeacher.ID, false, req)
	known := knownError(t, err, 409, "SCHEDULE_TEACHER_OVERLAP")
	if !strings.Contains(known.Message, other.Name) || !strings.Contains(known.Message, "Thứ ba 18:30-19:30") {
		t.Fatalf("thông báo phải nêu lớp và giờ trùng: %s", known.Message)
	}
	var n int64
	e.f.db.Model(&model.ClassSchedule{}).Where("class_id = ?", e.class.ID).Count(&n)
	if n != 1 { // chỉ lịch của fixture
		t.Fatalf("lịch trùng không được lưu: có %d lịch", n)
	}

	// Liền kề (19:30 bắt đầu đúng lúc lịch kia kết thúc) thì qua, warnings vẫn là mảng rỗng cho web.
	req.StartTime, req.EndTime = "19:30", "20:30"
	created, err := e.svc.CreateSchedule(ctx, e.class.ID, e.coTeacher.ID, false, req)
	if err != nil || created.Warnings == nil || len(created.Warnings) != 0 {
		t.Fatalf("lịch liền kề: %+v err=%v", created, err)
	}
	// Sửa sang giờ trùng thì cũng bị chặn và lịch giữ nguyên.
	start := "19:00"
	_, err = e.svc.UpdateSchedule(ctx, created.ID, e.coTeacher.ID, false, dto.UpdateClassScheduleDTO{StartTime: &start})
	knownError(t, err, 409, "SCHEDULE_TEACHER_OVERLAP")
	var sch model.ClassSchedule
	e.f.db.First(&sch, "id = ?", created.ID)
	if sch.StartTime != "19:30" {
		t.Fatalf("lịch phải giữ giờ cũ: %s", sch.StartTime)
	}
}

// Hai lần sửa đồng thời: luật cũ được đọc lại dưới khoá nên lần sau lan truyền từ luật mà lần trước vừa ghi; kết quả cuối cùng mọi
// buổi vẫn khớp đúng luật cuối của lịch (đọc luật cũ trước khoá thì buổi đã dời của lần trước không còn khớp và bị bỏ lại).
func TestUpdateSchedule_ConcurrentEditsLeaveSessionsMatchingFinalRule(t *testing.T) {
	e := newPropagationEnv(t)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, d := range []int{3, 4} {
		wg.Add(1)
		go func(day int) {
			defer wg.Done()
			<-start
			if _, err := e.update(dto.UpdateClassScheduleDTO{DayOfWeek: &day}); err != nil {
				t.Errorf("sửa sang thứ %d: %v", day, err)
			}
		}(d)
	}
	close(start)
	wg.Wait()

	var sch model.ClassSchedule
	if err := e.f.db.First(&sch, "id = ?", e.schedule.ID).Error; err != nil {
		t.Fatal(err)
	}
	for _, s := range e.sessions {
		if got := e.reload(t, s.ID); int(dateOnly(got.Date).Weekday()) != sch.DayOfWeek {
			t.Fatalf("buổi %d rơi vào thứ %d, lịch cuối là thứ %d", got.SessionNumber, int(dateOnly(got.Date).Weekday()), sch.DayOfWeek)
		}
	}
}
