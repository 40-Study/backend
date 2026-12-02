package service

// Postgres thật: tạo buổi thật từ đúng một ngày của lịch lặp (schedule_session_from_schedule.go). Idempotent theo (lịch, ngày), kể cả
// khi nhiều request chạy đồng thời. Bỏ advisory lock ở CreateScheduleOccurrence thì ca đồng thời ĐỎ; bỏ kiểm lớp của lịch thì ca lịch
// lớp khác ĐỎ.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// nextWeekday: ngày (cột date) đầu tiên sau hôm nay rơi vào thứ weekday.
func nextWeekday(weekday time.Weekday) time.Time {
	d := ictDateOffset(1)
	for d.Weekday() != weekday {
		d = d.AddDate(0, 0, 1)
	}
	return d
}

func (e *teacherScheduleEnv) schedule(t *testing.T, classID uuid.UUID, weekday time.Weekday, start, end string) model.ClassSchedule {
	t.Helper()
	sch := model.ClassSchedule{ClassID: classID, DayOfWeek: int(weekday), StartTime: model.TimeOfDay(start), EndTime: model.TimeOfDay(end),
		IsActive: true, EffectiveFrom: ictDateOffset(-30)}
	mustCreate(t, e.f.db, &sch)
	return sch
}

func (e *teacherScheduleEnv) sessionCount(classID uuid.UUID) int64 {
	var n int64
	e.f.db.Model(&model.ClassSession{}).Where("class_id = ?", classID).Count(&n)
	return n
}

func TestCreateSessionFromSchedule_CreatesOnceAndReturnsExisting(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	ctx := context.Background()
	sch := e.schedule(t, e.class.ID, time.Monday, "08:00", "09:00")
	day := nextWeekday(time.Monday)
	req := dto.CreateSessionFromScheduleDTO{ScheduleID: sch.ID.String(), Date: day.Format("2006-01-02")}

	first, created, err := e.svc.CreateSessionFromSchedule(ctx, e.class.ID, e.coTeacher.ID, false, req)
	if err != nil || !created {
		t.Fatalf("lần đầu: created=%v err=%v", created, err)
	}
	if first.ScheduleID == nil || *first.ScheduleID != sch.ID || first.Date != req.Date || first.StartTime != "08:00" || first.EndTime != "09:00" || first.Status != "scheduled" {
		t.Fatalf("buổi tạo ra = %+v", first)
	}
	again, created, err := e.svc.CreateSessionFromSchedule(ctx, e.class.ID, e.coTeacher.ID, false, req)
	if err != nil || created || again.ID != first.ID {
		t.Fatalf("gọi lại: id=%v created=%v err=%v, muốn lại đúng buổi %v với created=false", again, created, err, first.ID)
	}
	if n := e.sessionCount(e.class.ID); n != 1 {
		t.Fatalf("có %d buổi, muốn 1", n)
	}

	// Đổi giờ bằng sửa buổi, rồi gọi lại vẫn ra đúng buổi đó (không sinh buổi mới ở giờ gốc).
	start := "10:00"
	end := "11:00"
	if _, err := e.svc.UpdateSession(ctx, first.ID, e.coTeacher.ID, false, dto.UpdateClassSessionDTO{StartTime: &start, EndTime: &end}); err != nil {
		t.Fatal(err)
	}
	again, created, err = e.svc.CreateSessionFromSchedule(ctx, e.class.ID, e.coTeacher.ID, false, req)
	if err != nil || created || again.ID != first.ID || again.StartTime != "10:00" {
		t.Fatalf("sau khi đổi giờ: %+v created=%v err=%v", again, created, err)
	}
	if n := e.sessionCount(e.class.ID); n != 1 {
		t.Fatalf("sau khi đổi giờ có %d buổi, muốn 1", n)
	}
	// Ngày kế tiếp của cùng lịch là một buổi khác, số thứ tự nối tiếp.
	next, created, err := e.svc.CreateSessionFromSchedule(ctx, e.class.ID, e.coTeacher.ID, false,
		dto.CreateSessionFromScheduleDTO{ScheduleID: sch.ID.String(), Date: day.AddDate(0, 0, 7).Format("2006-01-02")})
	if err != nil || !created || next.ID == first.ID || next.SessionNumber != first.SessionNumber+1 {
		t.Fatalf("ngày kế tiếp: %+v created=%v err=%v", next, created, err)
	}
}

func TestCreateSessionFromSchedule_ConcurrentRequestsCreateOneSession(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	sch := e.schedule(t, e.class.ID, time.Tuesday, "08:00", "09:00")
	req := dto.CreateSessionFromScheduleDTO{ScheduleID: sch.ID.String(), Date: nextWeekday(time.Tuesday).Format("2006-01-02")}

	type result struct {
		id      uuid.UUID
		created bool
		err     error
	}
	results := make(chan result, 8)
	var wg sync.WaitGroup
	for i := 0; i < cap(results); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, created, err := e.svc.CreateSessionFromSchedule(context.Background(), e.class.ID, e.coTeacher.ID, false, req)
			r := result{created: created, err: err}
			if out != nil {
				r.id = out.ID
			}
			results <- r
		}()
	}
	wg.Wait()
	close(results)
	createdCount, ids := 0, map[uuid.UUID]bool{}
	for r := range results {
		if r.err != nil {
			t.Fatalf("yêu cầu đồng thời: %v", r.err)
		}
		ids[r.id] = true
		if r.created {
			createdCount++
		}
	}
	if createdCount != 1 || len(ids) != 1 || e.sessionCount(e.class.ID) != 1 {
		t.Fatalf("tạo=%d lần, %d id khác nhau, %d buổi; muốn 1/1/1", createdCount, len(ids), e.sessionCount(e.class.ID))
	}
}

func TestCreateSessionFromSchedule_RejectsBadDatesForeignSchedulesAndOutsiders(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	ctx := context.Background()
	sch := e.schedule(t, e.class.ID, time.Wednesday, "08:00", "09:00")
	monday := nextWeekday(time.Monday)
	wednesday := nextWeekday(time.Wednesday)
	call := func(actor model.User, classID uuid.UUID, scheduleID uuid.UUID, date time.Time) error {
		_, _, err := e.svc.CreateSessionFromSchedule(ctx, classID, actor.ID, false,
			dto.CreateSessionFromScheduleDTO{ScheduleID: scheduleID.String(), Date: date.Format("2006-01-02")})
		return err
	}

	if err := call(e.coTeacher, e.class.ID, sch.ID, monday); !errors.Is(err, ErrScheduleDateMismatch) {
		t.Errorf("sai thứ: err=%v, muốn ErrScheduleDateMismatch", err)
	}
	if err := call(e.coTeacher, e.class.ID, sch.ID, wednesday.AddDate(0, 0, -7*10)); !errors.Is(err, ErrScheduleDateMismatch) {
		t.Errorf("trước ngày hiệu lực: err=%v, muốn ErrScheduleDateMismatch", err)
	}
	until := ictDateOffset(2)
	e.f.db.Model(&model.ClassSchedule{}).Where("id = ?", sch.ID).Update("effective_until", until)
	if err := call(e.coTeacher, e.class.ID, sch.ID, wednesday.AddDate(0, 0, 7*4)); !errors.Is(err, ErrScheduleDateMismatch) {
		t.Errorf("sau ngày hết hiệu lực: err=%v, muốn ErrScheduleDateMismatch", err)
	}
	e.f.db.Model(&model.ClassSchedule{}).Where("id = ?", sch.ID).Updates(map[string]any{"effective_until": nil, "is_active": false})
	if err := call(e.coTeacher, e.class.ID, sch.ID, wednesday); !errors.Is(err, ErrScheduleDateMismatch) {
		t.Errorf("lịch đã tắt: err=%v, muốn ErrScheduleDateMismatch", err)
	}
	e.f.db.Model(&model.ClassSchedule{}).Where("id = ?", sch.ID).Update("is_active", true)

	otherClass := model.Class{Name: "other", Status: "active"}
	mustCreate(t, e.f.db, &otherClass)
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.coTeacher.ID, ClassID: otherClass.ID, Role: "primary"})
	otherSch := e.schedule(t, otherClass.ID, time.Wednesday, "13:00", "14:00")
	if err := call(e.coTeacher, e.class.ID, otherSch.ID, wednesday); !errors.Is(err, ErrScheduleNotFound) {
		t.Errorf("lịch của lớp khác: err=%v, muốn ErrScheduleNotFound", err)
	}
	if err := call(e.student, e.class.ID, sch.ID, wednesday); !errors.Is(err, ErrNotClassTeacher) {
		t.Errorf("học viên: err=%v, muốn ErrNotClassTeacher", err)
	}
	if err := call(e.stranger, e.class.ID, sch.ID, wednesday); !errors.Is(err, ErrClassNotFound) {
		t.Errorf("giảng viên lạ: err=%v, muốn ErrClassNotFound", err)
	}
	if n := e.sessionCount(e.class.ID); n != 0 {
		t.Errorf("các yêu cầu bị từ chối vẫn tạo %d buổi", n)
	}

	// Trùng giờ với buổi khác của giảng viên: 409, không tạo.
	clash := model.ClassSession{ClassID: otherClass.ID, SessionNumber: 1, Date: wednesday, StartTime: "08:30", EndTime: "09:30", Status: model.SessionScheduled}
	mustCreate(t, e.f.db, &clash)
	if err := call(e.coTeacher, e.class.ID, sch.ID, wednesday); !errors.Is(err, ErrSessionOverlap) {
		t.Errorf("trùng giờ: err=%v, muốn ErrSessionOverlap", err)
	}
	if n := e.sessionCount(e.class.ID); n != 0 {
		t.Errorf("buổi trùng giờ vẫn được tạo (%d)", n)
	}
}

// Buổi lẻ đã tạo tay đúng khung giờ của lịch được gắn vào lịch (không sinh trùng); buổi đã huỷ không tạo lại.
func TestCreateSessionFromSchedule_AdoptsManualSessionAndRespectsCancelled(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	ctx := context.Background()
	sch := e.schedule(t, e.class.ID, time.Thursday, "08:00", "09:00")
	day := nextWeekday(time.Thursday)
	manual := e.session(t, day, "08:00", "09:00", nil) // không có schedule_id
	req := dto.CreateSessionFromScheduleDTO{ScheduleID: sch.ID.String(), Date: day.Format("2006-01-02")}

	got, created, err := e.svc.CreateSessionFromSchedule(ctx, e.class.ID, e.coTeacher.ID, false, req)
	if err != nil || created || got.ID != manual.ID || got.ScheduleID == nil || *got.ScheduleID != sch.ID {
		t.Fatalf("nhận buổi lẻ: %+v created=%v err=%v", got, created, err)
	}
	if n := e.sessionCount(e.class.ID); n != 1 {
		t.Fatalf("có %d buổi, muốn 1", n)
	}

	e.f.db.Model(&model.ClassSession{}).Where("id = ?", manual.ID).Update("status", model.SessionCancelled)
	if _, _, err := e.svc.CreateSessionFromSchedule(ctx, e.class.ID, e.coTeacher.ID, false, req); !errors.Is(err, ErrScheduleOccurrenceCancelled) {
		t.Fatalf("buổi đã huỷ: err=%v, muốn ErrScheduleOccurrenceCancelled", err)
	}
	if n := e.sessionCount(e.class.ID); n != 1 {
		t.Fatalf("buổi đã huỷ bị tạo lại: %d buổi", n)
	}
}

// Sinh hàng loạt, tạo lẻ và tạo từ lịch lặp dùng chung khoá tạo buổi của lớp: chạy đồng thời không sinh hai buổi cho cùng
// (lịch, ngày) hay cùng khung giờ, và số thứ tự buổi không trùng, không lỗ hổng. Thay lockClassSessionCreation bằng hàm rỗng
// thì ca này ĐỎ (trùng buổi hoặc trùng số thứ tự).
func TestSessionCreation_GenerateManualAndFromScheduleShareOneLock(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	ctx := context.Background()
	sch := e.schedule(t, e.class.ID, time.Monday, "08:00", "09:00")
	mondays := []time.Time{nextWeekday(time.Monday), nextWeekday(time.Monday).AddDate(0, 0, 7), nextWeekday(time.Monday).AddDate(0, 0, 14)}
	first, last := mondays[0], mondays[len(mondays)-1]
	// Tạo lẻ ở các ngày khác thứ Hai, mỗi ngày một khung giờ riêng nên đều phải thành công.
	manual := []time.Time{first.AddDate(0, 0, 1), first.AddDate(0, 0, 2), first.AddDate(0, 0, 3), first.AddDate(0, 0, 4)}

	var wg sync.WaitGroup
	errs := make(chan error, 32)
	run := func(fn func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := fn(); err != nil {
				errs <- err
			}
		}()
	}
	for _, d := range mondays {
		req := dto.CreateSessionFromScheduleDTO{ScheduleID: sch.ID.String(), Date: d.Format("2006-01-02")}
		for i := 0; i < 3; i++ {
			run(func() error {
				_, _, err := e.svc.CreateSessionFromSchedule(ctx, e.class.ID, e.coTeacher.ID, false, req)
				return err
			})
		}
	}
	for i := 0; i < 3; i++ {
		run(func() error {
			_, _, err := e.svc.GenerateSessions(ctx, e.class.ID, e.coTeacher.ID, false,
				dto.GenerateSessionsDTO{StartDate: first.Format("2006-01-02"), EndDate: last.Format("2006-01-02")})
			// Lần sinh đến sau khi mọi ngày đã có buổi trả 409 trùng giờ: đúng, không phải lỗi của test.
			if errors.Is(err, ErrSessionOverlap) {
				return nil
			}
			return err
		})
	}
	for _, d := range manual {
		run(func() error {
			_, err := e.svc.CreateSession(ctx, e.class.ID, e.coTeacher.ID, false,
				dto.CreateClassSessionDTO{Date: d.Format("2006-01-02"), StartTime: "10:00", EndTime: "11:00"})
			return err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("yêu cầu đồng thời: %v", err)
	}

	var sessions []model.ClassSession
	e.f.db.Where("class_id = ?", e.class.ID).Find(&sessions)
	want := len(mondays) + len(manual)
	if len(sessions) != want {
		t.Fatalf("có %d buổi, muốn %d (mỗi thứ Hai đúng một buổi + %d buổi lẻ)", len(sessions), want, len(manual))
	}
	perSlot, numbers, maxNum := map[string]int{}, map[int]int{}, 0
	for _, s := range sessions {
		perSlot[sessionSlotKey(s)]++
		numbers[s.SessionNumber]++
		if s.SessionNumber > maxNum {
			maxNum = s.SessionNumber
		}
	}
	for slot, n := range perSlot {
		if n != 1 {
			t.Errorf("khung giờ %s có %d buổi, muốn 1", slot, n)
		}
	}
	for num, n := range numbers {
		if n != 1 {
			t.Errorf("số thứ tự %d được gán cho %d buổi, muốn 1", num, n)
		}
	}
	if maxNum != want || len(numbers) != want {
		t.Errorf("số thứ tự lớn nhất=%d với %d số khác nhau, muốn đúng 1..%d liền nhau", maxNum, len(numbers), want)
	}
	for _, d := range mondays {
		var linked int64
		e.f.db.Model(&model.ClassSession{}).Where("class_id = ? AND schedule_id = ? AND date = ?::date", e.class.ID, sch.ID, d.Format("2006-01-02")).Count(&linked)
		if linked != 1 {
			t.Errorf("ngày %s có %d buổi thuộc lịch, muốn 1", d.Format("2006-01-02"), linked)
		}
	}
}
