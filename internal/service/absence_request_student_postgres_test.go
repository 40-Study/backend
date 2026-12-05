package service

// Học sinh tự xin phép vắng + cảnh báo nghỉ nhiều, Postgres thật qua schema tạm: chỉ trước giờ bắt đầu buổi, buổi huỷ, không
// học lớp, trùng đơn, ngưỡng cảnh báo (tháng, 20% tối thiểu 2, 3 buổi liên tiếp, mỗi buổi đếm một lần), bắt buộc xác nhận,
// huỷ, duyệt không ghi đè có mặt/đi muộn, thông báo, phụ huynh không xin được buổi đã bắt đầu.

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// futureDay: ngày (UTC 0h) cách tháng hiện tại `months` tháng, ngày `day` — đủ xa để buổi luôn "chưa bắt đầu".
func futureDay(months, day int) time.Time {
	now := time.Now()
	return time.Date(now.Year(), now.Month()+time.Month(months), day, 0, 0, 0, 0, time.UTC)
}

func (f *absenceFx) sessionOn(c model.Class, number int, day time.Time, start string) model.ClassSession {
	f.t.Helper()
	s := model.ClassSession{ClassID: c.ID, SessionNumber: number, Date: day, StartTime: model.TimeOfDay(start), EndTime: "23:30",
		Status: model.SessionScheduled}
	if err := f.db.Create(&s).Error; err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *absenceFx) markAttendance(sessionID uuid.UUID, status model.AttendanceStatus) {
	f.t.Helper()
	if err := f.db.Create(&model.SessionAttendance{SessionID: sessionID, StudentID: f.child.ID, Status: status}).Error; err != nil {
		f.t.Fatal(err)
	}
}

func (f *absenceFx) studentCreate(sessionID uuid.UUID, confirm bool) (*dto.AbsenceRequestDTO, error) {
	return f.svc.CreateForStudent(f.ctx, f.child.ID, dto.CreateAbsenceRequestDTO{SessionID: sessionID.String(), Reason: "Em đi khám răng", ConfirmWarnings: boolPtr(confirm)})
}

func (f *absenceFx) studentPreview(sessionID uuid.UUID) *dto.AbsenceStatsDTO {
	f.t.Helper()
	p, err := f.svc.PreviewForStudent(f.ctx, f.child.ID, sessionID.String())
	if err != nil {
		f.t.Fatalf("preview: %v", err)
	}
	return &p.Stats
}

func warningCodes(s *dto.AbsenceStatsDTO) map[string]bool {
	out := map[string]bool{}
	for _, w := range s.Warnings {
		out[w.Code] = true
	}
	return out
}

// withAbsenceNow cố định đồng hồ của service trong một test.
func withAbsenceNow(t *testing.T, now time.Time) {
	t.Helper()
	prev := absenceNow
	absenceNow = func() time.Time { return now }
	t.Cleanup(func() { absenceNow = prev })
}

func TestStudentAbsence_CreateBeforeStartNotifiesParentAndTeacher(t *testing.T) {
	f := newAbsenceFx(t)
	req, err := f.studentCreate(f.session.ID, false)
	if err != nil {
		t.Fatalf("học sinh gửi đơn: %v", err)
	}
	if req.Status != model.AbsenceRequestPending || req.RequesterRole != model.AbsenceRequesterStudent || req.RequesterID != f.child.ID ||
		req.ParentID != nil || req.ParentName != "" || req.RequesterName == "" || req.AbsenceStats == nil {
		t.Fatalf("đơn học sinh tự gửi: %+v", req)
	}
	var row model.AbsenceRequest
	f.db.First(&row, "id = ?", req.ID)
	if row.ParentUserID != nil || row.RequesterUserID == nil || *row.RequesterUserID != f.child.ID || row.RequesterRole != "STUDENT" {
		t.Fatalf("dòng DB: %+v", row)
	}
	if len(f.notes.sent) != 2 {
		t.Fatalf("muốn 2 thông báo (giảng viên + phụ huynh), nhận %+v", f.notes.sent)
	}
	toTeacher, toParent := f.notes.sent[0], f.notes.sent[1]
	if toTeacher.NotificationType != model.NotificationTypeAbsenceRequestCreated || toTeacher.UserIDs[0] != f.teacher.ID {
		t.Fatalf("thông báo giảng viên: %+v", toTeacher)
	}
	if toParent.NotificationType != model.NotificationTypeChildAbsenceRequested || len(toParent.UserIDs) != 1 || toParent.UserIDs[0] != f.parent.ID {
		t.Fatalf("thông báo phụ huynh: %+v", toParent)
	}
	wantAbsenceData(t, toParent, req)

	// Phụ huynh thấy đơn con tự gửi trong danh sách của con, có nhãn người gửi.
	list, err := f.svc.ListForChild(f.ctx, f.parent.ID, f.child.ID, "", 1, 20)
	if err != nil || list.Total != 1 || list.Items[0].RequesterRole != model.AbsenceRequesterStudent {
		t.Fatalf("ListForChild: %+v, %v", list, err)
	}
	mine, err := f.svc.ListForStudent(f.ctx, f.child.ID, "", 1, 20)
	if err != nil || mine.Total != 1 || mine.Items[0].ID != req.ID {
		t.Fatalf("ListForStudent: %+v, %v", mine, err)
	}
}

func TestStudentAbsence_NoParentGoesStraightToTeacher(t *testing.T) {
	f := newAbsenceFx(t)
	if err := f.db.Where("student_user_id = ?", f.child.ID).Delete(&model.ParentStudentRelation{}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.studentCreate(f.session.ID, false); err != nil {
		t.Fatal(err)
	}
	if len(f.notes.sent) != 1 || f.notes.sent[0].NotificationType != model.NotificationTypeAbsenceRequestCreated {
		t.Fatalf("không có phụ huynh: chỉ giảng viên nhận, nhận %+v", f.notes.sent)
	}
}

func TestStudentAbsence_OnlyBeforeSessionStart(t *testing.T) {
	f := newAbsenceFx(t)
	day := futureDay(1, 10)
	s := f.sessionOn(f.class, 20, day, "08:00")
	start := time.Date(day.Year(), day.Month(), day.Day(), 8, 0, 0, 0, sessionDayZone)

	withAbsenceNow(t, start)
	_, err := f.studentCreate(s.ID, true)
	wantKnown(t, err, 422, ErrSessionAlreadyStartedCode)
	_, err = f.svc.PreviewForStudent(f.ctx, f.child.ID, s.ID.String())
	wantKnown(t, err, 422, ErrSessionAlreadyStartedCode)
	// Phụ huynh cũng không còn xin được buổi đã bắt đầu (trước đây được).
	_, err = f.create(s.ID)
	wantKnown(t, err, 422, ErrSessionAlreadyStartedCode)
	_, err = f.svc.PreviewForChild(f.ctx, f.parent.ID, f.child.ID, s.ID.String())
	wantKnown(t, err, 422, ErrSessionAlreadyStartedCode)

	withAbsenceNow(t, start.Add(-time.Minute))
	if _, err := f.studentCreate(s.ID, true); err != nil {
		t.Fatalf("một phút trước giờ bắt đầu phải gửi được: %v", err)
	}

	// Buổi đã chuyển sang đang học thì coi như đã bắt đầu dù chưa tới giờ.
	running := f.sessionOn(f.class, 21, day, "10:00")
	f.db.Model(&running).Update("status", model.SessionInProgress)
	_, err = f.studentCreate(running.ID, true)
	wantKnown(t, err, 422, ErrSessionAlreadyStartedCode)
}

func TestStudentAbsence_RejectsCancelledForeignAndDuplicate(t *testing.T) {
	f := newAbsenceFx(t)
	cancelled := f.newSession(f.class, 9)
	f.db.Model(&cancelled).Update("status", model.SessionCancelled)
	_, err := f.studentCreate(cancelled.ID, true)
	wantKnown(t, err, 409, ErrSessionCancelledCode)

	foreign := f.newSession(f.newClass(f.child, ""), 1)
	_, err = f.studentCreate(foreign.ID, true)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	dropped := f.newSession(f.newClass(f.child, "dropped"), 1)
	_, err = f.studentCreate(dropped.ID, true)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	_, err = f.svc.CreateForStudent(f.ctx, f.child.ID, dto.CreateAbsenceRequestDTO{SessionID: "x", Reason: "a"})
	wantKnown(t, err, 400, "ERR_INVALID_ID")

	if _, err := f.studentCreate(f.session.ID, true); err != nil {
		t.Fatal(err)
	}
	_, err = f.studentCreate(f.session.ID, true)
	wantKnown(t, err, 409, ErrAbsenceRequestDuplicateCode)
	_, err = f.create(f.session.ID) // phụ huynh gửi trùng buổi con đã tự xin
	wantKnown(t, err, 409, ErrAbsenceRequestDuplicateCode)
	_, err = f.svc.PreviewForStudent(f.ctx, f.child.ID, f.session.ID.String())
	wantKnown(t, err, 409, ErrAbsenceRequestDuplicateCode)

	// Chặn trùng thật nằm ở DB: chèn thẳng dòng thứ hai còn hiệu lực bị unique index từ chối.
	dup := model.AbsenceRequest{StudentUserID: f.child.ID, SessionID: f.session.ID, Reason: "x", Status: "pending",
		RequesterUserID: &f.child.ID, RequesterRole: "STUDENT"}
	if err := f.db.Create(&dup).Error; err == nil {
		t.Fatal("unique partial index không chặn đơn trùng")
	}
}

func TestStudentAbsence_MonthlyWarningCountsEachSessionOnce(t *testing.T) {
	f := newAbsenceFx(t)
	// Lớp lớn (20 buổi) để tỉ lệ không vượt 20%, buổi rải xa nhau để không liên tiếp.
	big := f.newClass(f.child, "active")
	var sessions []model.ClassSession
	for i := 0; i < 20; i++ {
		sessions = append(sessions, f.sessionOn(big, i+1, futureDay(2+i/4, 1+(i%4)*7), "08:00"))
	}
	// Tháng của sessions[0..3]: buổi 1 vắng có điểm danh absent VÀ có đơn approved (đếm một lần).
	f.markAttendance(sessions[0].ID, model.AttendanceAbsent)
	f.db.Create(&model.AbsenceRequest{StudentUserID: f.child.ID, SessionID: sessions[0].ID, Reason: "x", Status: "approved",
		RequesterUserID: &f.child.ID, RequesterRole: "STUDENT"})
	st := f.studentPreview(sessions[2].ID)
	if st.MonthAbsences != 2 || warningCodes(st)[dto.AbsenceWarningMonthly] {
		t.Fatalf("2 buổi trong tháng (một buổi có 2 dấu hiệu): %+v", st)
	}
	// Buổi vắng ở LỚP KHÁC cùng tháng cũng tính (excused vẫn là vắng); buổi đã huỷ không tính.
	other := f.newClass(f.child, "active")
	o1 := f.sessionOn(other, 1, futureDay(2, 3), "08:00")
	f.markAttendance(o1.ID, model.AttendanceExcused)
	o2 := f.sessionOn(other, 2, futureDay(2, 4), "08:00")
	f.markAttendance(o2.ID, model.AttendanceAbsent)
	f.db.Model(&o2).Update("status", model.SessionCancelled)
	// Đơn đã từ chối/huỷ không tính.
	f.db.Create(&model.AbsenceRequest{StudentUserID: f.child.ID, SessionID: sessions[1].ID, Reason: "x", Status: "rejected",
		RequesterUserID: &f.child.ID, RequesterRole: "STUDENT"})
	st = f.studentPreview(sessions[2].ID)
	if st.MonthAbsences != 3 || !warningCodes(st)[dto.AbsenceWarningMonthly] || warningCodes(st)[dto.AbsenceWarningClassRate] ||
		warningCodes(st)[dto.AbsenceWarningConsecutive] || st.Month != futureDay(2, 1).Format("2006-01") {
		t.Fatalf("3 buổi trong tháng: %+v", st)
	}
	// Tháng sau: chỉ có buổi đang xin.
	if st := f.studentPreview(sessions[5].ID); st.MonthAbsences != 1 || len(st.Warnings) != 0 {
		t.Fatalf("tháng khác: %+v", st)
	}
}

func TestStudentAbsence_ClassRateNeedsTwentyPercentAndTwoAbsences(t *testing.T) {
	f := newAbsenceFx(t)
	// 5 buổi chưa huỷ (+1 buổi huỷ không tính), mỗi buổi một tháng để cảnh báo tháng không xen vào.
	small := f.newClass(f.child, "active")
	var s []model.ClassSession
	for i := 0; i < 5; i++ {
		s = append(s, f.sessionOn(small, i+1, futureDay(2+i, 5), "08:00"))
	}
	cancelled := f.sessionOn(small, 6, futureDay(2, 6), "08:00")
	f.db.Model(&cancelled).Update("status", model.SessionCancelled)

	// 1/5 = 20% nhưng mới 1 buổi vắng: chưa cảnh báo.
	st := f.studentPreview(s[0].ID)
	if st.ClassSessions != 5 || st.ClassAbsences != 1 || st.ClassAbsenceRate != 0.2 || warningCodes(st)[dto.AbsenceWarningClassRate] {
		t.Fatalf("1/5: %+v", st)
	}
	// Thêm một buổi vắng: 2/5 = 40% -> cảnh báo.
	f.markAttendance(s[2].ID, model.AttendanceAbsent)
	st = f.studentPreview(s[0].ID)
	if st.ClassAbsences != 2 || !warningCodes(st)[dto.AbsenceWarningClassRate] || warningCodes(st)[dto.AbsenceWarningConsecutive] {
		t.Fatalf("2/5: %+v", st)
	}

	// Lớp 10 buổi: 2/10 = 20% đúng biên -> cảnh báo; 1 buổi vắng sẵn + buổi xin.
	ten := f.newClass(f.child, "active")
	var t10 []model.ClassSession
	for i := 0; i < 10; i++ {
		t10 = append(t10, f.sessionOn(ten, i+1, futureDay(2+i, 9), "08:00"))
	}
	if st := f.studentPreview(t10[0].ID); warningCodes(st)[dto.AbsenceWarningClassRate] {
		t.Fatalf("1/10: %+v", st)
	}
	f.markAttendance(t10[5].ID, model.AttendanceExcused)
	if st := f.studentPreview(t10[0].ID); st.ClassAbsences != 2 || st.ClassSessions != 10 || !warningCodes(st)[dto.AbsenceWarningClassRate] {
		t.Fatalf("2/10: %+v", st)
	}
}

func TestStudentAbsence_ConsecutiveWarning(t *testing.T) {
	f := newAbsenceFx(t)
	c := f.newClass(f.child, "active")
	var s []model.ClassSession
	for i := 0; i < 12; i++ {
		s = append(s, f.sessionOn(c, i+1, futureDay(2+i, 12), "08:00"))
	}
	// Buổi vắng 3 và 5, buổi 4 bị huỷ (không chen vào chuỗi). Xin buổi 6 -> chuỗi 3, 5, 6 = 3 buổi liên tiếp.
	f.markAttendance(s[2].ID, model.AttendanceAbsent)
	f.db.Model(&s[3]).Update("status", model.SessionCancelled)
	f.markAttendance(s[4].ID, model.AttendanceExcused)
	st := f.studentPreview(s[5].ID)
	if st.ConsecutiveAbsences != 3 || !warningCodes(st)[dto.AbsenceWarningConsecutive] || st.ClassSessions != 11 {
		t.Fatalf("3 liên tiếp qua buổi huỷ: %+v", st)
	}
	// Buổi xin ở GIỮA hai buổi đang có đơn chờ: s[8] (pending) - xin s[9] - s[10] (pending) -> 3.
	for _, i := range []int{8, 10} {
		f.db.Create(&model.AbsenceRequest{StudentUserID: f.child.ID, SessionID: s[i].ID, Reason: "x", Status: "pending",
			RequesterUserID: &f.child.ID, RequesterRole: "STUDENT"})
	}
	if st := f.studentPreview(s[9].ID); st.ConsecutiveAbsences != 3 || !warningCodes(st)[dto.AbsenceWarningConsecutive] {
		t.Fatalf("xin buổi ở giữa: %+v", st)
	}
	// Có buổi đi học chen giữa: không liên tiếp.
	if st := f.studentPreview(s[0].ID); st.ConsecutiveAbsences != 1 || warningCodes(st)[dto.AbsenceWarningConsecutive] {
		t.Fatalf("không liên tiếp: %+v", st)
	}
	// Thứ tự theo ngày + giờ bắt đầu, không theo số buổi. Theo giờ: A(#3) B(#4) C(#1, xin) D(#2); theo số buổi thì D chen
	// giữa C và A nên chuỗi chỉ còn 1.
	c2 := f.newClass(f.child, "active")
	a := f.sessionOn(c2, 3, futureDay(2, 28), "08:00")
	b := f.sessionOn(c2, 4, futureDay(3, 1), "07:00")
	cReq := f.sessionOn(c2, 1, futureDay(3, 1), "18:00")
	f.sessionOn(c2, 2, futureDay(3, 2), "08:00")
	f.markAttendance(a.ID, model.AttendanceAbsent)
	f.markAttendance(b.ID, model.AttendanceAbsent)
	if st := f.studentPreview(cReq.ID); st.ConsecutiveAbsences != 3 {
		t.Fatalf("thứ tự theo giờ bắt đầu: %+v", st)
	}
}

func TestStudentAbsence_ConfirmRequiredWhenWarned(t *testing.T) {
	f := newAbsenceFx(t)
	c := f.newClass(f.child, "active")
	var s []model.ClassSession
	for i := 0; i < 4; i++ {
		s = append(s, f.sessionOn(c, i+1, futureDay(2, 1+i), "08:00"))
	}
	f.markAttendance(s[0].ID, model.AttendanceAbsent)
	f.markAttendance(s[1].ID, model.AttendanceAbsent)

	_, err := f.studentCreate(s[2].ID, false)
	wantKnown(t, err, 409, ErrAbsenceConfirmRequiredCode)
	var known *apperr.KnownError
	errors.As(err, &known)
	stats, ok := known.Fields["absence_stats"].(*dto.AbsenceStatsDTO)
	if !ok || len(stats.Warnings) != 3 || stats.MonthAbsences != 3 || stats.ConsecutiveAbsences != 3 {
		t.Fatalf("409 phải kèm absence_stats đủ 3 cảnh báo: %+v", known.Fields)
	}
	var n int64
	f.db.Model(&model.AbsenceRequest{}).Where("student_user_id = ?", f.child.ID).Count(&n)
	if n != 0 || len(f.notes.sent) != 0 {
		t.Fatalf("chưa xác nhận mà đã lưu đơn (%d) / gửi thông báo (%d)", n, len(f.notes.sent))
	}
	// Học sinh: THIẾU trường cũng là chưa xác nhận.
	_, err = f.svc.CreateForStudent(f.ctx, f.child.ID, dto.CreateAbsenceRequestDTO{SessionID: s[2].ID.String(), Reason: "ốm"})
	wantKnown(t, err, 409, ErrAbsenceConfirmRequiredCode)
	// Phụ huynh gửi rõ confirm_warnings=false cũng phải xác nhận.
	_, err = f.svc.Create(f.ctx, f.parent.ID, f.child.ID, dto.CreateAbsenceRequestDTO{SessionID: s[2].ID.String(), Reason: "ốm", ConfirmWarnings: boolPtr(false)})
	wantKnown(t, err, 409, ErrAbsenceConfirmRequiredCode)
	pv, err := f.svc.PreviewForChild(f.ctx, f.parent.ID, f.child.ID, s[2].ID.String())
	if err != nil || len(pv.Stats.Warnings) != 3 || pv.ClassID != c.ID {
		t.Fatalf("preview phụ huynh: %+v, %v", pv, err)
	}

	req, err := f.studentCreate(s[2].ID, true)
	if err != nil || req.AbsenceStats == nil || len(req.AbsenceStats.Warnings) != 3 {
		t.Fatalf("đã xác nhận thì gửi được, kèm thống kê: %+v, %v", req, err)
	}
	// Không có cảnh báo thì không cần xác nhận.
	if _, err := f.studentCreate(f.session.ID, false); err != nil {
		t.Fatalf("không cảnh báo: %v", err)
	}
	// Giảng viên thấy thống kê trên đơn.
	list, err := f.svc.ListForTeacher(f.ctx, f.teacher.ID, false, nil, "", 1, 20)
	if err != nil || list.Total != 1 || list.Items[0].AbsenceStats == nil || list.Items[0].RequesterRole != model.AbsenceRequesterStudent {
		t.Fatalf("ListForTeacher kèm thống kê + người gửi: %+v, %v", list, err)
	}

	// App mobile phụ huynh bản cũ không gửi confirm_warnings: coi như đã xác nhận, không 409 dù có cảnh báo.
	s4 := f.sessionOn(c, 5, futureDay(2, 6), "08:00")
	old, err := f.svc.Create(f.ctx, f.parent.ID, f.child.ID, dto.CreateAbsenceRequestDTO{SessionID: s4.ID.String(), Reason: "ốm"})
	if err != nil || old.AbsenceStats == nil || len(old.AbsenceStats.Warnings) == 0 {
		t.Fatalf("phụ huynh thiếu confirm_warnings (client cũ) phải gửi được: %+v, %v", old, err)
	}
}

// absence_stats chỉ gắn cho đơn pending; đơn đã duyệt/từ chối/huỷ không có (không tính lại, không thổi phồng).
func TestStudentAbsence_StatsOnlyOnPendingItems(t *testing.T) {
	f := newAbsenceFx(t)
	var ids []uuid.UUID
	for i := 0; i < 4; i++ {
		s := f.newSession(f.class, 50+i)
		r, err := f.studentCreate(s.ID, true)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	approved, err := f.svc.Review(f.ctx, f.teacher.ID, false, ids[0], true, "")
	if err != nil || approved.AbsenceStats != nil {
		t.Fatalf("đơn vừa duyệt không kèm thống kê: %+v, %v", approved, err)
	}
	if _, err := f.svc.Review(f.ctx, f.teacher.ID, false, ids[1], false, "Không hợp lệ"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CancelForStudent(f.ctx, f.child.ID, ids[2]); err != nil {
		t.Fatal(err)
	}
	check := func(name string, list *dto.AbsenceRequestListDTO, err error) {
		t.Helper()
		if err != nil || list.Total != 4 {
			t.Fatalf("%s: %+v, %v", name, list, err)
		}
		for _, it := range list.Items {
			if (it.Status == model.AbsenceRequestPending) != (it.AbsenceStats != nil) {
				t.Fatalf("%s: đơn %s thống kê=%v", name, it.Status, it.AbsenceStats)
			}
		}
	}
	l, err := f.svc.ListForStudent(f.ctx, f.child.ID, "", 1, 20)
	check("học sinh", l, err)
	l, err = f.svc.ListForChild(f.ctx, f.parent.ID, f.child.ID, "", 1, 20)
	check("phụ huynh", l, err)
	l, err = f.svc.ListForTeacher(f.ctx, f.teacher.ID, false, nil, "", 1, 20)
	check("giảng viên", l, err)
	// Thống kê của đơn pending: đơn approved + pending đều tính, rejected/cancelled không -> 2 buổi (ids[0], ids[3]).
	for _, it := range l.Items {
		if it.Status == model.AbsenceRequestPending && (it.AbsenceStats.ClassAbsences != 2 || it.AbsenceStats.MonthAbsences != 2) {
			t.Fatalf("thống kê đơn pending: %+v", it.AbsenceStats)
		}
	}
}

func TestStudentAbsence_ArchivedClassRejected(t *testing.T) {
	f := newAbsenceFx(t)
	f.db.Model(&f.class).Update("status", "archived")
	_, err := f.studentCreate(f.session.ID, true)
	wantKnown(t, err, 409, "ERR_CLASS_ARCHIVED")
	_, err = f.create(f.session.ID)
	wantKnown(t, err, 409, "ERR_CLASS_ARCHIVED")
	_, err = f.svc.PreviewForStudent(f.ctx, f.child.ID, f.session.ID.String())
	wantKnown(t, err, 409, "ERR_CLASS_ARCHIVED")
}

func TestStudentAbsence_Cancel(t *testing.T) {
	f := newAbsenceFx(t)
	req, err := f.studentCreate(f.session.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	other := f.user("c2", "STUDENT")
	_, err = f.svc.CancelForStudent(f.ctx, other.ID, req.ID)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	out, err := f.svc.CancelForStudent(f.ctx, f.child.ID, req.ID)
	if err != nil || out.Status != model.AbsenceRequestCancelled {
		t.Fatalf("huỷ: %+v, %v", out, err)
	}
	_, err = f.svc.CancelForStudent(f.ctx, f.child.ID, req.ID)
	wantKnown(t, err, 409, ErrAbsenceRequestNotPendingCode)

	// Đơn phụ huynh gửi: học sinh không huỷ được.
	byParent, err := f.create(f.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.CancelForStudent(f.ctx, f.child.ID, byParent.ID)
	wantKnown(t, err, 403, ErrAbsenceRequestNotRequesterCode)
	if _, err := f.svc.Cancel(f.ctx, f.parent.ID, f.child.ID, byParent.ID); err != nil {
		t.Fatalf("phụ huynh huỷ đơn mình gửi: %v", err)
	}

	// Đơn con tự gửi: phụ huynh không huỷ được (chỉ được báo), đơn vẫn chờ giảng viên.
	mine, err := f.studentCreate(f.session.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.Cancel(f.ctx, f.parent.ID, f.child.ID, mine.ID)
	wantKnown(t, err, 403, ErrAbsenceRequestNotRequesterCode)
	var st string
	f.db.Model(&model.AbsenceRequest{}).Where("id = ?", mine.ID).Pluck("status", &st)
	if st != model.AbsenceRequestPending {
		t.Fatalf("phụ huynh bị chặn mà đơn đổi thành %q", st)
	}
}

func TestStudentAbsence_ApproveKeepsPresentAndLate(t *testing.T) {
	f := newAbsenceFx(t)
	cases := []struct {
		existing *model.AttendanceStatus
		want     model.AttendanceStatus
	}{
		{nil, model.AttendanceExcused},
		{ptrStatus(model.AttendanceAbsent), model.AttendanceExcused},
		{ptrStatus(model.AttendancePresent), model.AttendancePresent},
		{ptrStatus(model.AttendanceLate), model.AttendanceLate},
	}
	for i, c := range cases {
		s := f.newSession(f.class, 30+i)
		req, err := f.studentCreate(s.ID, true)
		if err != nil {
			t.Fatal(err)
		}
		if c.existing != nil { // điểm danh ghi sau khi gửi đơn (buổi đã diễn ra trước lúc duyệt)
			f.markAttendance(s.ID, *c.existing)
		}
		before := len(f.notes.sent)
		out, err := f.svc.Review(f.ctx, f.teacher.ID, false, req.ID, true, "")
		if err != nil || out.Status != model.AbsenceRequestApproved {
			t.Fatalf("duyệt %d: %+v, %v", i, out, err)
		}
		if out.AttendanceUpdated == nil || *out.AttendanceUpdated != (c.want == model.AttendanceExcused) {
			t.Fatalf("case %d: attendance_updated = %v", i, out.AttendanceUpdated)
		}
		att, err := f.attendanceOf(s.ID)
		if err != nil || att == nil || att.Status != c.want {
			t.Fatalf("case %d: điểm danh = %+v, muốn %s", i, att, c.want)
		}
		// Kết quả: phụ huynh + học sinh.
		sent := f.notes.sent[before:]
		if len(sent) != 2 || sent[0].UserIDs[0] != f.parent.ID || sent[1].UserIDs[0] != f.child.ID ||
			sent[1].NotificationType != model.NotificationTypeAbsenceRequestApproved {
			t.Fatalf("thông báo kết quả: %+v", sent)
		}
	}
	// Từ chối cũng báo cả hai.
	s := f.newSession(f.class, 40)
	req, _ := f.studentCreate(s.ID, true)
	before := len(f.notes.sent)
	if out, err := f.svc.Review(f.ctx, f.teacher.ID, false, req.ID, false, "Không hợp lệ"); err != nil || out.AttendanceUpdated != nil {
		t.Fatalf("từ chối: %+v, %v", out, err)
	}
	sent := f.notes.sent[before:]
	if len(sent) != 2 || sent[0].NotificationType != model.NotificationTypeAbsenceRequestRejected || sent[1].UserIDs[0] != f.child.ID {
		t.Fatalf("thông báo từ chối: %+v", sent)
	}
}

func ptrStatus(s model.AttendanceStatus) *model.AttendanceStatus { return &s }

func (f *absenceFx) attendanceOf(sessionID uuid.UUID) (*model.SessionAttendance, error) {
	var att model.SessionAttendance
	err := f.db.Where("session_id = ? AND student_id = ?", sessionID, f.child.ID).Limit(1).Find(&att).Error
	if att.ID == uuid.Nil {
		return nil, err
	}
	return &att, err
}

// Đơn do backend bản cũ ghi (không có requester_user_id, requester_role mặc định) vẫn đọc được người gửi = phụ huynh.
func TestStudentAbsence_LegacyRowWithoutRequester(t *testing.T) {
	f := newAbsenceFx(t)
	if err := f.db.Exec(`INSERT INTO absence_requests (parent_user_id, student_user_id, session_id, reason, status)
		VALUES (?, ?, ?, 'cũ', 'pending')`, f.parent.ID, f.child.ID, f.session.ID).Error; err != nil {
		t.Fatal(err)
	}
	list, err := f.svc.ListForTeacher(f.ctx, f.teacher.ID, false, nil, "", 1, 20)
	if err != nil || list.Total != 1 {
		t.Fatalf("%+v, %v", list, err)
	}
	it := list.Items[0]
	if it.RequesterRole != model.AbsenceRequesterParent || it.RequesterID != f.parent.ID || it.RequesterName == "" || it.ParentID == nil {
		t.Fatalf("đơn cũ: %+v", it)
	}
}
