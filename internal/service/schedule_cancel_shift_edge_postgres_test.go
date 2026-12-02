package service

// Postgres thật: huỷ buổi dồn bài khi huỷ đồng thời / bấm hai lần, mở lại buổi đã dồn, buổi bù không rơi vào khung vừa huỷ hay quá khứ,
// lỗi theo dòng của "Xác nhận lịch", lịch cũ hết hạn, thông báo dạy thay + phụ huynh, ngày lặp "ma" trên thời khoá biểu.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// activeLessons: bài của các buổi chưa huỷ, theo thời gian; số buổi bù.
func (e *planEnv) activeLessons(t *testing.T) (lessons []uuid.UUID, makeups int) {
	t.Helper()
	var all []model.ClassSession
	e.f.db.Where("class_id = ? AND status <> ?", e.class.ID, model.SessionCancelled).Order("date, start_time").Find(&all)
	for _, s := range all {
		if s.LessonID != nil {
			lessons = append(lessons, *s.LessonID)
		}
		if s.MakeupForSessionID != nil {
			makeups++
		}
	}
	return lessons, makeups
}

// everyLessonOnce: mỗi bài của khoá được dạy đúng một lần, theo đúng thứ tự.
func (e *planEnv) everyLessonOnce(t *testing.T, got []uuid.UUID) {
	t.Helper()
	if len(got) != len(e.lessons) {
		t.Fatalf("còn %d buổi có bài, muốn %d", len(got), len(e.lessons))
	}
	for i := range got {
		if got[i] != e.lessons[i].ID {
			t.Fatalf("buổi có bài thứ %d dạy %v, muốn %q", i+1, got[i], e.lessons[i].Title)
		}
	}
}

// raceAtLock: các lần huỷ cùng dừng ngay trước khoá của lớp (mọi lần đều đã qua kiểm tra ngoài khoá khi buổi còn chưa huỷ), rồi được thả
// theo thứ tự `order` (cách nhau một chút để lần trước lấy khoá trước); id không có trong order được thả cùng lúc với lượt đầu.
func raceAtLock(t *testing.T, n int, order ...uuid.UUID) {
	t.Helper()
	var arrived sync.WaitGroup
	arrived.Add(n)
	first := make(chan struct{})
	gates := map[uuid.UUID]chan struct{}{}
	for _, id := range order {
		gates[id] = make(chan struct{})
	}
	go func() {
		arrived.Wait()
		close(first)
		for _, id := range order {
			close(gates[id])
			time.Sleep(300 * time.Millisecond)
		}
	}()
	beforeCancelShiftLock = func(sessionID uuid.UUID) {
		arrived.Done()
		gate, ok := gates[sessionID]
		if !ok {
			gate = first
		}
		select {
		case <-gate:
		case <-time.After(10 * time.Second):
		}
	}
	t.Cleanup(func() { beforeCancelShiftLock = func(uuid.UUID) {} })
}

func TestCancelSession_ConcurrentCancelsKeepEveryLesson(t *testing.T) {
	e := newPlanEnv(t, 3) // 6 bài, thứ 2 + thứ 5
	res := e.confirmFromProposal(t, futureMonday())
	// Buổi 2 lấy khoá trước: buổi 4 đọc từ trước lúc đó (bài cũ) thì sẽ ghi đè bài mới vừa dồn tới nó và làm mất một bài.
	raceAtLock(t, 2, res.Sessions[1].ID, res.Sessions[3].ID)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, n := range []int{1, 3} { // huỷ buổi 2 và buổi 4 cùng lúc
		wg.Add(1)
		go func(i int, id uuid.UUID) {
			defer wg.Done()
			_, errs[i] = e.svc.CancelSessionWithResult(context.Background(), id, e.owner.ID, false, "")
		}(i, res.Sessions[n].ID)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	lessons, makeups := e.activeLessons(t)
	e.everyLessonOnce(t, lessons)
	if makeups != 2 {
		t.Fatalf("buổi bù = %d, muốn 2", makeups)
	}
}

func TestCancelSession_DoubleClickShiftsOnce(t *testing.T) {
	e := newPlanEnv(t, 2) // 4 bài
	res := e.confirmFromProposal(t, futureMonday())
	raceAtLock(t, 3)
	var wg sync.WaitGroup
	results := make([]*dto.SessionCancelResultDTO, 3)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r, err := e.svc.CancelSessionWithResult(context.Background(), res.Sessions[1].ID, e.owner.ID, false, "")
			if err != nil {
				t.Error(err)
			}
			results[i] = r
		}(i)
	}
	wg.Wait()
	lessons, makeups := e.activeLessons(t)
	e.everyLessonOnce(t, lessons)
	withMakeup := 0
	for _, r := range results {
		if r != nil && r.MakeupSession != nil {
			withMakeup++
		}
	}
	if makeups != 1 || withMakeup != 1 {
		t.Fatalf("buổi bù = %d, lần huỷ báo buổi bù = %d, muốn 1/1", makeups, withMakeup)
	}
	beforeCancelShiftLock = func(uuid.UUID) {}
	// Mở lại buổi đã dồn bài: chặn 409, không thành hai buổi cùng một bài.
	status := string(model.SessionScheduled)
	if _, err := e.svc.UpdateSession(context.Background(), res.Sessions[1].ID, e.owner.ID, false, dto.UpdateClassSessionDTO{Status: &status}); !errors.Is(err, ErrReopenShiftedSession) {
		t.Fatalf("mở lại buổi đã dồn: err=%v", err)
	}
}

func TestCancelSession_MakeupSkipsCancelledSlotAndPast(t *testing.T) {
	ctx := context.Background()
	t.Run("buổi cuối đã sửa giờ bị huỷ: buổi bù không vào khung tuần cùng ngày", func(t *testing.T) {
		e := newPlanEnv(t, 1) // 2 bài: thứ 2, thứ 5 (thứ 5 sửa sang 18:30, không mang schedule_id)
		mon := futureMonday()
		slots := []dto.WeeklySlotDTO{{DayOfWeek: 1, StartTime: "08:00", EndTime: "10:00"}, {DayOfWeek: 4, StartTime: "18:00", EndTime: "20:00"}}
		res, err := e.svc.ConfirmSchedulePlan(ctx, e.class.ID, e.owner.ID, false, dto.ConfirmSchedulePlanDTO{StartDate: ymd(mon), Slots: slots, Sessions: []dto.ConfirmSessionDTO{
			{Date: ymd(mon), StartTime: "08:00", EndTime: "10:00", LessonID: &e.lessons[0].ID},
			{Date: ymd(mon.AddDate(0, 0, 3)), StartTime: "18:30", EndTime: "20:30", LessonID: &e.lessons[1].ID},
		}})
		if err != nil {
			t.Fatal(err)
		}
		out, err := e.svc.CancelSessionWithResult(ctx, res.Sessions[1].ID, e.owner.ID, false, "")
		if err != nil {
			t.Fatal(err)
		}
		if out.MakeupSession == nil || out.MakeupSession.Date != ymd(mon.AddDate(0, 0, 7)) {
			t.Fatalf("buổi bù = %+v, muốn thứ 2 tuần sau (không vào thứ 5 vừa huỷ)", out.MakeupSession)
		}
	})
	t.Run("buổi chưa huỷ cuối cùng đã qua: buổi bù không rơi vào quá khứ", func(t *testing.T) {
		e := newPlanEnv(t, 1)
		yesterday := ictDateOffset(-1)
		sch := model.ClassSchedule{ClassID: e.class.ID, DayOfWeek: int(yesterday.Weekday()), StartTime: "08:00", EndTime: "10:00", IsActive: true,
			EffectiveFrom: yesterday.AddDate(0, 0, -30)}
		mustCreate(t, e.f.db, &sch)
		past := model.ClassSession{ClassID: e.class.ID, SessionNumber: 1, ScheduleID: &sch.ID, Date: yesterday.AddDate(0, 0, -7), StartTime: "08:00", EndTime: "10:00",
			Status: model.SessionScheduled, LessonID: &e.lessons[0].ID, SectionID: &e.lessons[0].SectionID}
		future := model.ClassSession{ClassID: e.class.ID, SessionNumber: 2, ScheduleID: &sch.ID, Date: yesterday.AddDate(0, 0, 7), StartTime: "08:00", EndTime: "10:00",
			Status: model.SessionScheduled, LessonID: &e.lessons[1].ID, SectionID: &e.lessons[1].SectionID}
		mustCreate(t, e.f.db, &past)
		mustCreate(t, e.f.db, &future)
		out, err := e.svc.CancelSessionWithResult(ctx, future.ID, e.owner.ID, false, "")
		if err != nil {
			t.Fatal(err)
		}
		if out.MakeupSession == nil || out.MakeupSession.Date != ymd(yesterday.AddDate(0, 0, 14)) {
			t.Fatalf("buổi bù = %+v, muốn %s (khung tuần sau buổi vừa huỷ, không phải hôm qua)", out.MakeupSession, ymd(yesterday.AddDate(0, 0, 14)))
		}
		// Huỷ lại buổi đã huỷ đã qua giờ: không lỗi, không dồn thêm.
		e.f.db.Model(&model.ClassSession{}).Where("id = ?", past.ID).Updates(map[string]any{"status": model.SessionCancelled})
		again, err := e.svc.CancelSessionWithResult(ctx, past.ID, e.owner.ID, false, "")
		if err != nil || again.MakeupSession != nil {
			t.Fatalf("huỷ lại buổi đã huỷ (đã qua): %+v err=%v", again, err)
		}
	})
}

func rowIndex(err error) (int, bool) {
	var known *apperr.KnownError
	if !errors.As(err, &known) {
		return 0, false
	}
	i, ok := known.Fields["index"].(int)
	return i, ok
}

func TestConfirmSchedulePlan_RowErrorsAndExpiredSchedule(t *testing.T) {
	e := newPlanEnv(t, 2)
	ctx := context.Background()
	mon := futureMonday()
	slots := []dto.WeeklySlotDTO{{DayOfWeek: 1, StartTime: "08:00", EndTime: "10:00"}}
	row := func(d time.Time, start, end string, lesson *uuid.UUID) dto.ConfirmSessionDTO {
		return dto.ConfirmSessionDTO{Date: ymd(d), StartTime: start, EndTime: end, LessonID: lesson}
	}
	today := ictDateOffset(0)
	foreign := e.f.lessonOf(e.foreignCourse)
	cases := []struct {
		name  string
		start time.Time
		rows  []dto.ConfirmSessionDTO
		want  error
		index int
	}{
		{"hôm nay đã qua giờ", today, []dto.ConfirmSessionDTO{row(mon, "08:00", "10:00", nil), row(today, "00:00", "00:01", nil)}, ErrScheduleStartInPast, 1},
		{"một bài hai buổi", mon, []dto.ConfirmSessionDTO{row(mon, "08:00", "10:00", &e.lessons[0].ID), row(mon.AddDate(0, 0, 7), "08:00", "10:00", &e.lessons[0].ID)}, ErrDuplicateSessionLesson, 1},
		{"bài khoá khác", mon, []dto.ConfirmSessionDTO{row(mon, "08:00", "10:00", &e.lessons[0].ID), row(mon.AddDate(0, 0, 7), "08:00", "10:00", &foreign.ID)}, ErrSessionLessonNotInCourse, 1},
		{"hai buổi trùng giờ", mon, []dto.ConfirmSessionDTO{row(mon, "08:00", "10:00", nil), row(mon.AddDate(0, 0, 7), "08:00", "10:00", nil), row(mon, "09:00", "11:00", nil)}, ErrSessionOverlap, 2},
	}
	for _, c := range cases {
		_, err := e.svc.ConfirmSchedulePlan(ctx, e.class.ID, e.owner.ID, false, dto.ConfirmSchedulePlanDTO{StartDate: ymd(c.start), Slots: slots, Sessions: c.rows})
		if i, ok := rowIndex(err); !errors.Is(err, c.want) || !ok || i != c.index {
			t.Errorf("%s: err=%v index=%v/%v, muốn %v ở dòng %d", c.name, err, i, ok, c.want, c.index)
		}
	}
	// Lịch tuần cũ đã hết hạn (vẫn is_active) không chặn xác nhận lịch mới.
	old := model.ClassSchedule{ClassID: e.class.ID, DayOfWeek: 3, StartTime: "08:00", EndTime: "10:00", IsActive: true,
		EffectiveFrom: today.AddDate(0, -3, 0)}
	until := today.AddDate(0, 0, -1)
	old.EffectiveUntil = &until
	mustCreate(t, e.f.db, &old)
	if _, err := e.svc.ConfirmSchedulePlan(ctx, e.class.ID, e.owner.ID, false, dto.ConfirmSchedulePlanDTO{StartDate: ymd(mon), Slots: slots,
		Sessions: []dto.ConfirmSessionDTO{row(mon, "08:00", "10:00", &e.lessons[0].ID)}}); err != nil {
		t.Fatalf("lịch cũ đã hết hạn vẫn chặn: %v", err)
	}
}

func TestCancelSession_NotifiesSubstitutesAndParents(t *testing.T) {
	e := newPlanEnv(t, 2)
	ctx := context.Background()
	res := e.confirmFromProposal(t, futureMonday())
	// Buổi 3 (sẽ nhận bài mới) có giảng viên dạy thay; học viên có phụ huynh đã liên kết và một liên kết chưa xác nhận.
	e.f.db.Model(&model.ClassSession{}).Where("id = ?", res.Sessions[2].ID).Update("substitute_teacher_id", e.substitute.ID)
	student := e.enrolled(t)
	parent, pending := e.f.user("parent"), e.f.user("parent-pending")
	mustCreate(t, e.f.db, &model.ParentStudentRelation{ParentUserID: parent.ID, StudentUserID: student.ID, Status: "active"})
	mustCreate(t, e.f.db, &model.ParentStudentRelation{ParentUserID: pending.ID, StudentUserID: student.ID, Status: "pending"})
	if _, err := e.svc.CancelSessionWithResult(ctx, res.Sessions[1].ID, e.owner.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	byType := map[string]recordedNotice{}
	for _, n := range e.notes.sent {
		byType[n.refType] = n
	}
	has := func(users []uuid.UUID, id uuid.UUID) bool {
		for _, u := range users {
			if u == id {
				return true
			}
		}
		return false
	}
	if !has(byType["teacher_schedule"].users, e.substitute.ID) {
		t.Errorf("giảng viên dạy thay không được báo: %+v", byType["teacher_schedule"])
	}
	kid := byType["child_schedule"]
	if len(kid.users) != 1 || kid.users[0] != parent.ID {
		t.Errorf("phụ huynh nhận = %+v, muốn chỉ phụ huynh đã liên kết", kid.users)
	}
}

func TestTimetable_PlanHidesGhostOccurrences(t *testing.T) {
	e := newPlanEnv(t, 2)
	ctx := context.Background()
	mon := futureMonday()
	slots := []dto.WeeklySlotDTO{{DayOfWeek: 1, StartTime: "08:00", EndTime: "10:00"}, {DayOfWeek: 4, StartTime: "18:00", EndTime: "20:00"}}
	// Buổi thứ 5 đầu tiên dời sang thứ 6: ngày thứ 5 đó không được vẽ như buổi của lịch lặp.
	res, err := e.svc.ConfirmSchedulePlan(ctx, e.class.ID, e.owner.ID, false, dto.ConfirmSchedulePlanDTO{StartDate: ymd(mon), Slots: slots, Sessions: []dto.ConfirmSessionDTO{
		{Date: ymd(mon), StartTime: "08:00", EndTime: "10:00", LessonID: &e.lessons[0].ID},
		{Date: ymd(mon.AddDate(0, 0, 4)), StartTime: "18:00", EndTime: "20:00", LessonID: &e.lessons[1].ID},
		{Date: ymd(mon.AddDate(0, 0, 7)), StartTime: "08:00", EndTime: "10:00", LessonID: &e.lessons[2].ID},
		{Date: ymd(mon.AddDate(0, 0, 10)), StartTime: "18:00", EndTime: "20:00", LessonID: &e.lessons[3].ID},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var thursday uuid.UUID
	for _, sch := range res.Schedules {
		if !sch.Materialized {
			t.Fatalf("lịch tuần của bản xác nhận phải materialized: %+v", sch)
		}
		if sch.DayOfWeek == 4 {
			thursday = sch.ID
		}
	}
	tt, err := e.svc.GetMyTimetableWithSessions(ctx, e.coTeacher.ID, "TEACHER", mon, mon.AddDate(0, 0, 13), dto.TimetableOrgFilter{})
	if err != nil {
		t.Fatal(err)
	}
	skipped := map[string]bool{}
	for _, o := range tt.CancelledOccurrences {
		if o.ScheduleID == thursday {
			skipped[o.Date] = true
		}
	}
	if !skipped[ymd(mon.AddDate(0, 0, 3))] || skipped[ymd(mon.AddDate(0, 0, 10))] {
		t.Fatalf("ngày bỏ của lịch thứ 5 = %v, muốn có %s (đã dời) và không có %s (có buổi)", skipped, ymd(mon.AddDate(0, 0, 3)), ymd(mon.AddDate(0, 0, 10)))
	}
}
