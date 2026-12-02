package service

// Postgres thật: đề xuất lịch theo khung chương trình, xác nhận lịch (một transaction), huỷ buổi dồn bài + buổi bù.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type recordedNotice struct {
	refType string
	users   []uuid.UUID
	content string
}

type fakeSessionNotifier struct{ sent []recordedNotice }

func (f *fakeSessionNotifier) SendNotification(req dto.CreateNotificationDTO) error {
	f.sent = append(f.sent, recordedNotice{refType: *req.ReferenceType, users: req.UserIDs, content: req.Content})
	return nil
}

type planEnv struct {
	*teacherScheduleEnv
	lessons []model.Lesson // theo thứ tự học
	notes   *fakeSessionNotifier
}

// newPlanEnv: khoá của lớp có 2 chương (chương có display_order 2 tạo TRƯỚC) và n bài mỗi chương.
func newPlanEnv(t *testing.T, perSection int) *planEnv {
	t.Helper()
	e := &planEnv{teacherScheduleEnv: newTeacherScheduleEnv(t), notes: &fakeSessionNotifier{}}
	e.svc.WithSessionNotifier(e.notes)
	second := model.Section{CourseID: e.course.ID, Title: "Chương 2", DisplayOrder: 2}
	first := model.Section{CourseID: e.course.ID, Title: "Chương 1", DisplayOrder: 1}
	mustCreate(t, e.f.db, &second)
	mustCreate(t, e.f.db, &first)
	byOrder := map[uuid.UUID][]model.Lesson{}
	for _, sec := range []model.Section{second, first} {
		for i := perSection; i >= 1; i-- { // tạo ngược để thứ tự phải đến từ display_order
			l := model.Lesson{SectionID: sec.ID, Title: fmt.Sprintf("%s - Bài %d", sec.Title, i), DisplayOrder: i}
			mustCreate(t, e.f.db, &l)
			byOrder[sec.ID] = append([]model.Lesson{l}, byOrder[sec.ID]...)
		}
	}
	e.lessons = append(append([]model.Lesson{}, byOrder[first.ID]...), byOrder[second.ID]...)
	return e
}

// futureMonday: thứ hai ít nhất một tuần sau hôm nay.
func futureMonday() time.Time { return nextWeekday(time.Monday).AddDate(0, 0, 7) }

func ymd(d time.Time) string { return d.Format("2006-01-02") }

func (e *planEnv) count(t *testing.T, table string) int64 {
	t.Helper()
	var n int64
	e.f.db.Table(table).Where("class_id = ? AND deleted_at IS NULL", e.class.ID).Count(&n)
	return n
}

// confirmFromProposal: đề xuất rồi xác nhận nguyên bản đề xuất (Thứ 2 08:00-10:00, Thứ 5 18:00-20:00).
func (e *planEnv) confirmFromProposal(t *testing.T, start time.Time) *dto.ConfirmSchedulePlanResultDTO {
	t.Helper()
	ctx := context.Background()
	slots := []dto.WeeklySlotDTO{{DayOfWeek: 1, StartTime: "08:00", EndTime: "10:00"}, {DayOfWeek: 4, StartTime: "18:00", EndTime: "20:00"}}
	p, err := e.svc.ProposeSchedule(ctx, e.coTeacher.ID, false, dto.ScheduleProposalRequestDTO{ClassID: &e.class.ID, StartDate: ymd(start), Slots: slots})
	if err != nil {
		t.Fatalf("đề xuất: %v", err)
	}
	req := dto.ConfirmSchedulePlanDTO{StartDate: ymd(start), Slots: slots}
	for _, s := range p.Sessions {
		req.Sessions = append(req.Sessions, dto.ConfirmSessionDTO{Date: s.Date, StartTime: s.StartTime, EndTime: s.EndTime, LessonID: s.LessonID})
	}
	res, err := e.svc.ConfirmSchedulePlan(ctx, e.class.ID, e.coTeacher.ID, false, req)
	if err != nil {
		t.Fatalf("xác nhận: %v", err)
	}
	return res
}

func TestProposeSchedule_LessonOrderWeekdaysAndEndDate(t *testing.T) {
	e := newPlanEnv(t, 3) // 6 bài
	ctx := context.Background()
	tuesday := futureMonday().AddDate(0, 0, 1)
	// Hai khung cùng thứ hai (gửi lệch thứ tự) và một khung thứ năm; bắt đầu thứ ba nên buổi đầu là thứ năm.
	slots := []dto.WeeklySlotDTO{{DayOfWeek: 1, StartTime: "14:00", EndTime: "15:00"}, {DayOfWeek: 4, StartTime: "18:00", EndTime: "20:00"},
		{DayOfWeek: 1, StartTime: "08:00", EndTime: "10:00"}}
	p, err := e.svc.ProposeSchedule(ctx, e.coTeacher.ID, false, dto.ScheduleProposalRequestDTO{ClassID: &e.class.ID, StartDate: ymd(tuesday), Slots: slots})
	if err != nil {
		t.Fatal(err)
	}
	thu, nextMon := tuesday.AddDate(0, 0, 2), tuesday.AddDate(0, 0, 6)
	want := []struct{ date, start string }{{ymd(thu), "18:00"}, {ymd(nextMon), "08:00"}, {ymd(nextMon), "14:00"},
		{ymd(thu.AddDate(0, 0, 7)), "18:00"}, {ymd(nextMon.AddDate(0, 0, 7)), "08:00"}, {ymd(nextMon.AddDate(0, 0, 7)), "14:00"}}
	if p.SessionCount != 6 || p.LessonCount != 6 || len(p.Sessions) != 6 || p.EndDate != want[5].date {
		t.Fatalf("đề xuất = count %d lessons %d end %s, muốn 6/6/%s", p.SessionCount, p.LessonCount, p.EndDate, want[5].date)
	}
	for i, s := range p.Sessions {
		if s.SessionNumber != i+1 || s.Date != want[i].date || s.StartTime != want[i].start || s.LessonID == nil || *s.LessonID != e.lessons[i].ID {
			t.Errorf("buổi %d = %s %s bài %v, muốn %s %s bài %q", i+1, s.Date, s.StartTime, s.LessonTitle, want[i].date, want[i].start, e.lessons[i].Title)
		}
	}
	// Nhiều bài một buổi chưa hỗ trợ (mỗi buổi lưu một bài): từ chối thay vì chỉ lưu bài đầu.
	if _, err := e.svc.ProposeSchedule(ctx, e.owner.ID, false, dto.ScheduleProposalRequestDTO{CourseID: &e.course.ID, StartDate: ymd(tuesday), Slots: slots, LessonsPerSession: 2}); !errors.Is(err, ErrLessonsPerSessionUnsupported) {
		t.Fatalf("2 bài/buổi: err=%v", err)
	}
	if e.count(t, "class_sessions") != 0 || e.count(t, "class_schedules") != 0 {
		t.Fatal("đề xuất không được lưu gì")
	}
}

func TestProposeSchedule_RejectsAndFlagsConflicts(t *testing.T) {
	e := newPlanEnv(t, 1)
	ctx := context.Background()
	mon := futureMonday()
	slots := []dto.WeeklySlotDTO{{DayOfWeek: 1, StartTime: "08:00", EndTime: "10:00"}}
	req := func(mut func(*dto.ScheduleProposalRequestDTO)) dto.ScheduleProposalRequestDTO {
		r := dto.ScheduleProposalRequestDTO{ClassID: &e.class.ID, StartDate: ymd(mon), Slots: slots}
		mut(&r)
		return r
	}
	selfPaced := e.f.course(e.owner)
	cases := []struct {
		name  string
		actor uuid.UUID
		req   dto.ScheduleProposalRequestDTO
		want  error
	}{
		{"cả hai id", e.coTeacher.ID, req(func(r *dto.ScheduleProposalRequestDTO) { r.CourseID = &e.course.ID }), ErrProposalTarget},
		{"khoá tự học", e.owner.ID, req(func(r *dto.ScheduleProposalRequestDTO) { r.ClassID, r.CourseID = nil, &selfPaced.ID }), ErrCourseNotCohort},
		{"không phải chủ khoá", e.coTeacher.ID, req(func(r *dto.ScheduleProposalRequestDTO) { r.ClassID, r.CourseID = nil, &e.course.ID }), ErrNotCourseInstructor},
		{"học viên", e.student.ID, req(func(*dto.ScheduleProposalRequestDTO) {}), ErrNotClassTeacher},
		{"người ngoài", e.stranger.ID, req(func(*dto.ScheduleProposalRequestDTO) {}), ErrClassNotFound},
		{"ngày đã qua", e.coTeacher.ID, req(func(r *dto.ScheduleProposalRequestDTO) { r.StartDate = ymd(ictDateOffset(-1)) }), ErrScheduleStartInPast},
		{"khung trùng nhau", e.coTeacher.ID, req(func(r *dto.ScheduleProposalRequestDTO) {
			r.Slots = append(r.Slots, dto.WeeklySlotDTO{DayOfWeek: 1, StartTime: "09:00", EndTime: "11:00"})
		}), ErrWeeklySlotsOverlap},
	}
	for _, c := range cases {
		if _, err := e.svc.ProposeSchedule(ctx, c.actor, false, c.req); !errors.Is(err, c.want) {
			t.Errorf("%s: err=%v, muốn %v", c.name, err, c.want)
		}
	}
	empty := markCohort(t, e.f.db, e.f.course(e.owner))
	if _, err := e.svc.ProposeSchedule(ctx, e.owner.ID, false, dto.ScheduleProposalRequestDTO{CourseID: &empty.ID, StartDate: ymd(mon), Slots: slots}); !errors.Is(err, ErrCourseHasNoLessons) {
		t.Errorf("khoá không có bài: err=%v", err)
	}
	// Giảng viên của lớp đang có buổi ở lớp khác đúng giờ thứ hai tuần sau: buổi 2 của đề xuất bị đánh dấu trùng.
	other := model.Class{Name: "lớp khác", CourseID: &e.course.ID, Status: "active"}
	mustCreate(t, e.f.db, &other)
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.coTeacher.ID, ClassID: other.ID, Role: "primary"})
	mustCreate(t, e.f.db, &model.ClassSession{ClassID: other.ID, SessionNumber: 1, Date: mon.AddDate(0, 0, 7), StartTime: "09:00", EndTime: "09:30", Status: model.SessionScheduled})
	p, err := e.svc.ProposeSchedule(ctx, e.coTeacher.ID, false, req(func(*dto.ScheduleProposalRequestDTO) {}))
	if err != nil {
		t.Fatal(err)
	}
	if p.Sessions[0].Conflict || !p.Sessions[1].Conflict {
		t.Fatalf("conflict = %v/%v, muốn false/true", p.Sessions[0].Conflict, p.Sessions[1].Conflict)
	}
	// Lớp chưa tạo (đề xuất theo course_id): kiểm buổi của chính người đề xuất, ở đây chủ khoá cũng dạy lớp khác.
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.owner.ID, ClassID: other.ID, Role: "assistant"})
	pc, err := e.svc.ProposeSchedule(ctx, e.owner.ID, false, dto.ScheduleProposalRequestDTO{CourseID: &e.course.ID, StartDate: ymd(mon), Slots: slots})
	if err != nil {
		t.Fatal(err)
	}
	if pc.Sessions[0].Conflict || !pc.Sessions[1].Conflict {
		t.Fatalf("course_id: conflict = %v/%v, muốn false/true", pc.Sessions[0].Conflict, pc.Sessions[1].Conflict)
	}
}

func TestConfirmSchedulePlan_SavesEditedPlanInOneGo(t *testing.T) {
	e := newPlanEnv(t, 2) // 4 bài
	ctx := context.Background()
	mon := futureMonday()
	slots := []dto.WeeklySlotDTO{{DayOfWeek: 1, StartTime: "08:00", EndTime: "10:00", Room: "P101"}, {DayOfWeek: 4, StartTime: "18:00", EndTime: "20:00"}}
	// Giảng viên sửa: buổi 2 dời sang thứ sáu 19:00 (ngoài lịch tuần), đổi bài buổi 3 và 4 cho nhau.
	req := dto.ConfirmSchedulePlanDTO{StartDate: ymd(mon), Slots: slots, Sessions: []dto.ConfirmSessionDTO{
		{Date: ymd(mon.AddDate(0, 0, 7)), StartTime: "08:00", EndTime: "10:00", LessonID: &e.lessons[3].ID},
		{Date: ymd(mon), StartTime: "08:00", EndTime: "10:00", LessonID: &e.lessons[0].ID},
		{Date: ymd(mon.AddDate(0, 0, 4)), StartTime: "19:00", EndTime: "20:30", LessonID: &e.lessons[1].ID},
		{Date: ymd(mon.AddDate(0, 0, 10)), StartTime: "18:00", EndTime: "20:00", LessonID: &e.lessons[2].ID},
	}}
	res, err := e.svc.ConfirmSchedulePlan(ctx, e.class.ID, e.owner.ID, false, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionCount != 4 || len(res.Schedules) != 2 || res.StartDate != ymd(mon) || res.EndDate != ymd(mon.AddDate(0, 0, 10)) {
		t.Fatalf("kết quả = %+v", res)
	}
	wantLesson := []int{0, 1, 3, 2}
	for i, s := range res.Sessions {
		if s.SessionNumber != i+1 || s.LessonID == nil || *s.LessonID != e.lessons[wantLesson[i]].ID || s.LessonTitle == nil || *s.LessonTitle != e.lessons[wantLesson[i]].Title {
			t.Errorf("buổi %d = số %d bài %v", i, s.SessionNumber, s.LessonTitle)
		}
	}
	if res.Sessions[1].ScheduleID != nil || res.Sessions[0].ScheduleID == nil || res.Sessions[3].ScheduleID == nil {
		t.Errorf("schedule_id: buổi dời ngoài lịch phải nil, buổi đúng khung phải có")
	}
	var class model.Class
	e.f.db.First(&class, "id = ?", e.class.ID)
	if class.StartDate == nil || ymd(*class.StartDate) != ymd(mon) || class.EndDate == nil || ymd(*class.EndDate) != res.EndDate {
		t.Errorf("ngày lớp = %v..%v", class.StartDate, class.EndDate)
	}
	list, err := e.svc.GetSessionsByClass(ctx, e.class.ID, e.student.ID, false, 1, 20, repository.SessionListOptions{})
	if err != nil || len(list.Data) != 4 || list.Data[2].LessonTitle == nil || *list.Data[2].LessonTitle != e.lessons[3].Title {
		t.Fatalf("danh sách buổi của học viên: err=%v data=%+v", err, list)
	}
	// Xác nhận lần nữa: lớp đã có lịch.
	if _, err := e.svc.ConfirmSchedulePlan(ctx, e.class.ID, e.owner.ID, false, req); !errors.Is(err, ErrClassScheduleExists) {
		t.Fatalf("xác nhận lần 2: err=%v", err)
	}
}

func TestConfirmSchedulePlan_AllOrNothingAndPermissions(t *testing.T) {
	e := newPlanEnv(t, 2)
	ctx := context.Background()
	mon := futureMonday()
	slots := []dto.WeeklySlotDTO{{DayOfWeek: 1, StartTime: "08:00", EndTime: "10:00"}}
	sessions := func() []dto.ConfirmSessionDTO {
		out := []dto.ConfirmSessionDTO{}
		for i := range e.lessons {
			out = append(out, dto.ConfirmSessionDTO{Date: ymd(mon.AddDate(0, 0, 7*i)), StartTime: "08:00", EndTime: "10:00", LessonID: &e.lessons[i].ID})
		}
		return out
	}
	// Buổi thứ 3 trùng giờ một buổi của lớp khác cùng giảng viên: không lưu gì, kể cả 2 buổi đầu và lịch tuần.
	other := model.Class{Name: "lớp khác", CourseID: &e.course.ID, Status: "active"}
	mustCreate(t, e.f.db, &other)
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.coTeacher.ID, ClassID: other.ID, Role: "primary"})
	mustCreate(t, e.f.db, &model.ClassSession{ClassID: other.ID, SessionNumber: 1, Date: mon.AddDate(0, 0, 14), StartTime: "09:00", EndTime: "11:00", Status: model.SessionScheduled})
	_, err := e.svc.ConfirmSchedulePlan(ctx, e.class.ID, e.coTeacher.ID, false, dto.ConfirmSchedulePlanDTO{StartDate: ymd(mon), Slots: slots, Sessions: sessions()})
	if !errors.Is(err, ErrSessionOverlap) {
		t.Fatalf("trùng giờ: err=%v", err)
	}
	foreign := e.f.lessonOf(e.foreignCourse)
	bad := sessions()
	bad[1].LessonID = &foreign.ID
	if _, err := e.svc.ConfirmSchedulePlan(ctx, e.class.ID, e.coTeacher.ID, false, dto.ConfirmSchedulePlanDTO{StartDate: ymd(mon), Slots: slots, Sessions: bad}); !errors.Is(err, ErrSessionLessonNotInCourse) {
		t.Fatalf("bài khoá khác: err=%v", err)
	}
	if e.count(t, "class_sessions") != 0 || e.count(t, "class_schedules") != 0 {
		t.Fatal("lỗi giữa chừng phải không lưu gì")
	}
	var class model.Class
	e.f.db.First(&class, "id = ?", e.class.ID)
	if class.StartDate != nil || class.EndDate != nil {
		t.Fatalf("ngày lớp bị ghi dù lỗi: %v %v", class.StartDate, class.EndDate)
	}
	for _, a := range []struct {
		name string
		id   uuid.UUID
		want error
	}{{"học viên", e.student.ID, ErrNotClassTeacher}, {"người ngoài", e.stranger.ID, ErrClassNotFound}} {
		if _, err := e.svc.ConfirmSchedulePlan(ctx, e.class.ID, a.id, false, dto.ConfirmSchedulePlanDTO{StartDate: ymd(mon), Slots: slots, Sessions: sessions()[:1]}); !errors.Is(err, a.want) {
			t.Errorf("%s: err=%v, muốn %v", a.name, err, a.want)
		}
	}
	// Lớp của khoá tự học (dữ liệu cũ): từ chối theo luật khoá theo lớp.
	e.f.db.Model(&model.Course{}).Where("id = ?", e.course.ID).Update("delivery_mode", model.CourseDeliveryModeSelfPaced)
	if _, err := e.svc.ConfirmSchedulePlan(ctx, e.class.ID, e.owner.ID, false, dto.ConfirmSchedulePlanDTO{StartDate: ymd(mon), Slots: slots, Sessions: sessions()[:1]}); !errors.Is(err, ErrCourseNotCohort) {
		t.Fatalf("khoá tự học: err=%v", err)
	}
}

func (e *planEnv) sessionsByNumber(t *testing.T) map[int]model.ClassSession {
	t.Helper()
	var all []model.ClassSession
	e.f.db.Where("class_id = ?", e.class.ID).Find(&all)
	out := map[int]model.ClassSession{}
	for _, s := range all {
		out[s.SessionNumber] = s
	}
	return out
}

func TestCancelSession_ShiftsLessonsAppendsMakeupAndNotifies(t *testing.T) {
	e := newPlanEnv(t, 2) // 4 bài: thứ 2 (M), thứ 5 (M+3), thứ 2 (M+7), thứ 5 (M+10)
	ctx := context.Background()
	mon := futureMonday()
	res := e.confirmFromProposal(t, mon)
	// Thứ 2 tuần sau buổi cuối đã có buổi của lớp khác cùng giảng viên: buổi bù phải sang thứ 5 sau đó.
	other := model.Class{Name: "lớp khác", CourseID: &e.course.ID, Status: "active"}
	mustCreate(t, e.f.db, &other)
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.coTeacher.ID, ClassID: other.ID, Role: "primary"})
	mustCreate(t, e.f.db, &model.ClassSession{ClassID: other.ID, SessionNumber: 1, Date: mon.AddDate(0, 0, 14), StartTime: "08:30", EndTime: "09:00", Status: model.SessionScheduled})

	synced := map[uuid.UUID]int{}
	e.svc.SetLiveRoomSync(func(_ context.Context, cs *model.ClassSession, _ time.Time, reactivated bool) error {
		if !reactivated {
			synced[cs.ID]++
		}
		return nil
	})
	out, err := e.svc.CancelSessionWithResult(ctx, res.Sessions[1].ID, e.owner.ID, false, "Giảng viên ốm")
	if err != nil {
		t.Fatal(err)
	}
	// Phòng live: buổi huỷ, hai buổi nhận bài mới và buổi bù, mỗi buổi đúng một lần.
	if len(synced) != 4 || synced[res.Sessions[1].ID] != 1 || synced[res.Sessions[2].ID] != 1 || synced[res.Sessions[3].ID] != 1 || out.MakeupSession == nil || synced[out.MakeupSession.ID] != 1 {
		t.Errorf("đồng bộ phòng live = %v", synced)
	}
	makeupDate := mon.AddDate(0, 0, 17)
	if out.ShiftedSessions != 2 || out.MakeupSession == nil || out.MakeupSession.Date != ymd(makeupDate) || out.MakeupSession.StartTime != "18:00" ||
		out.ClassEndDate == nil || *out.ClassEndDate != ymd(makeupDate) {
		t.Fatalf("kết quả huỷ = %+v (makeup %+v)", out, out.MakeupSession)
	}
	got := e.sessionsByNumber(t)
	if got := e.sessionsByNumber(t)[2]; got.LessonID != nil || got.SectionID != nil {
		t.Errorf("buổi huỷ vẫn giữ bài %v", got.LessonID)
	}
	want := map[int]int{1: 0, 3: 1, 4: 2, 5: 3} // buổi -> chỉ số bài; buổi 2 đã huỷ không còn bài
	for n, li := range want {
		s := got[n]
		if s.LessonID == nil || *s.LessonID != e.lessons[li].ID {
			t.Errorf("buổi %d: bài %v, muốn %q", n, s.LessonID, e.lessons[li].Title)
		}
	}
	if got[2].Status != model.SessionCancelled || got[5].Status != model.SessionScheduled || got[5].ScheduleID == nil || got[5].Notes == nil ||
		got[5].MakeupForSessionID == nil || *got[5].MakeupForSessionID != got[2].ID {
		t.Errorf("buổi 2 = %s, buổi bù = %+v", got[2].Status, got[5])
	}
	var class model.Class
	e.f.db.First(&class, "id = ?", e.class.ID)
	if class.EndDate == nil || ymd(*class.EndDate) != ymd(makeupDate) {
		t.Errorf("ngày kết thúc lớp = %v", class.EndDate)
	}
	var lateSchedules int64
	e.f.db.Model(&model.ClassSchedule{}).Where("class_id = ? AND effective_until < ?", e.class.ID, ymd(makeupDate)).Count(&lateSchedules)
	if lateSchedules != 0 {
		t.Errorf("còn %d lịch tuần hết hạn trước buổi bù", lateSchedules)
	}
	// Thông báo: giảng viên lớp (không gồm người huỷ) và học viên, nội dung có ngày buổi bù.
	if len(e.notes.sent) != 2 || e.notes.sent[0].refType != "teacher_schedule" || e.notes.sent[1].refType != "student_schedule" ||
		len(e.notes.sent[1].users) != 1 || e.notes.sent[1].users[0] != e.student.ID {
		t.Fatalf("thông báo = %+v", e.notes.sent)
	}
	for _, u := range e.notes.sent[0].users {
		if u == e.owner.ID {
			t.Error("người huỷ không nhận thông báo của chính mình")
		}
	}
	if want := makeupDate.Format("02/01/2006"); !strings.Contains(e.notes.sent[1].content, want) {
		t.Errorf("nội dung %q thiếu ngày buổi bù %s", e.notes.sent[1].content, want)
	}
	// Huỷ lại buổi đã huỷ: không dồn bài lần nữa.
	again, err := e.svc.CancelSessionWithResult(ctx, res.Sessions[1].ID, e.owner.ID, false, "")
	if err != nil || again.MakeupSession != nil || e.count(t, "class_sessions") != 5 {
		t.Fatalf("huỷ lại: %+v err=%v", again, err)
	}
}

func TestCancelSession_ViaUpdateAndWithoutLesson(t *testing.T) {
	e := newPlanEnv(t, 1) // 2 bài: M, M+3
	ctx := context.Background()
	mon := futureMonday()
	res := e.confirmFromProposal(t, mon)
	// Buổi tạo tay không gắn bài: huỷ thì không dồn, không thêm buổi bù.
	manual, err := e.svc.CreateSession(ctx, e.class.ID, e.coTeacher.ID, false, dto.CreateClassSessionDTO{Date: ymd(mon.AddDate(0, 0, 1)), StartTime: "08:00", EndTime: "09:00"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.svc.CancelSessionWithResult(ctx, manual.ID, e.coTeacher.ID, false, "")
	if err != nil || out.MakeupSession != nil || out.ShiftedSessions != 0 || e.count(t, "class_sessions") != 3 {
		t.Fatalf("huỷ buổi không có bài: %+v err=%v", out, err)
	}
	// Huỷ qua PUT status=cancelled cũng dồn bài: buổi 1 huỷ -> buổi 2 học bài 1, buổi bù thứ hai tuần sau học bài 2.
	status := string(model.SessionCancelled)
	if _, err := e.svc.UpdateSession(ctx, res.Sessions[0].ID, e.coTeacher.ID, false, dto.UpdateClassSessionDTO{Status: &status}); err != nil {
		t.Fatal(err)
	}
	got := e.sessionsByNumber(t)
	if *got[2].LessonID != e.lessons[0].ID || got[4].LessonID == nil || *got[4].LessonID != e.lessons[1].ID || ymd(got[4].Date) != ymd(mon.AddDate(0, 0, 7)) {
		t.Fatalf("sau khi huỷ qua PUT: buổi 2 bài %v, buổi bù %+v", got[2].LessonID, got[4])
	}
}
