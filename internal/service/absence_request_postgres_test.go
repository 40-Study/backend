package service

// Discord #6 (xin phép vắng), Postgres thật qua schema tạm: liên kết, buổi thuộc lớp con đang học, chống trùng bằng
// unique partial index, duyệt -> điểm danh excused (cả khi đã có dòng điểm danh), quyền giảng viên, thông báo.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type notifyRecorder struct{ sent []dto.CreateNotificationDTO }

func (r *notifyRecorder) SendNotification(req dto.CreateNotificationDTO) error {
	r.sent = append(r.sent, req)
	return nil
}

type absenceFx struct {
	*parentLinkFixture
	svc     *AbsenceRequestService
	notes   *notifyRecorder
	parent  model.User
	child   model.User
	teacher model.User
	class   model.Class
	session model.ClassSession
	ctx     context.Context
}

func newAbsenceFx(t *testing.T) *absenceFx {
	t.Helper()
	pf := newParentLinkFixture(t)
	db := pf.db
	notes := &notifyRecorder{}
	f := &absenceFx{parentLinkFixture: pf, notes: notes, ctx: context.Background(),
		svc: NewAbsenceRequestService(db, repository.NewParentStudentRepository(db), repository.NewScheduleRepository(db),
			repository.NewClassRepository(db), repository.NewCourseRepository(db), nil, notes),
		parent: pf.user("p", "PARENT"), child: pf.user("c", "STUDENT"), teacher: pf.user("t", "TEACHER")}
	if err := db.Create(&model.ParentStudentRelation{ParentUserID: f.parent.ID, StudentUserID: f.child.ID, Status: model.ParentStudentStatusActive}).Error; err != nil {
		t.Fatal(err)
	}
	f.class = f.newClass(f.child, "active")
	if err := db.Create(&model.TeacherClass{TeacherID: f.teacher.ID, ClassID: f.class.ID}).Error; err != nil {
		t.Fatal(err)
	}
	f.session = f.newSession(f.class, 3)
	return f
}

func (f *absenceFx) newClass(student model.User, enrol string) model.Class {
	f.t.Helper()
	c := model.Class{Name: "Lớp Toán " + uuid.NewString()[:6], Status: "active"}
	if err := f.db.Create(&c).Error; err != nil {
		f.t.Fatal(err)
	}
	if enrol != "" {
		if err := f.db.Create(&model.StudentClass{StudentID: student.ID, ClassID: c.ID, Status: enrol}).Error; err != nil {
			f.t.Fatal(err)
		}
	}
	return c
}

func (f *absenceFx) newSession(c model.Class, number int) model.ClassSession {
	f.t.Helper()
	s := model.ClassSession{ClassID: c.ID, SessionNumber: number, Date: time.Now().AddDate(0, 0, 2).Truncate(24 * time.Hour),
		StartTime: "08:00", EndTime: "09:30", Status: model.SessionScheduled}
	if err := f.db.Create(&s).Error; err != nil {
		f.t.Fatal(err)
	}
	return s
}

// create: phụ huynh gửi đơn, đã xác nhận cảnh báo nghỉ nhiều (luồng xác nhận kiểm riêng ở absence_request_student_postgres_test.go).
func (f *absenceFx) create(sessionID uuid.UUID) (*dto.AbsenceRequestDTO, error) {
	return f.svc.Create(f.ctx, f.parent.ID, f.child.ID, dto.CreateAbsenceRequestDTO{SessionID: sessionID.String(), Reason: "Con bị sốt", ConfirmWarnings: boolPtr(true)})
}

func (f *absenceFx) attendance() *model.SessionAttendance {
	f.t.Helper()
	att, err := repository.NewScheduleRepository(f.db).GetAttendanceBySessionAndStudent(f.ctx, f.session.ID, f.child.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return att
}

func TestAbsenceRequest_CreateValidatesLinkAndSession(t *testing.T) {
	f := newAbsenceFx(t)
	stranger := f.user("x", "PARENT")
	_, err := f.svc.Create(f.ctx, stranger.ID, f.child.ID, dto.CreateAbsenceRequestDTO{SessionID: f.session.ID.String(), Reason: "x"})
	wantKnown(t, err, 403, childNotLinkedCode)

	_, err = f.create(uuid.New())
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	// Buổi của lớp con không học, và của lớp con đã rời: như không tồn tại.
	foreign := f.newSession(f.newClass(f.child, ""), 1)
	_, err = f.create(foreign.ID)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	dropped := f.newSession(f.newClass(f.child, "dropped"), 1)
	_, err = f.create(dropped.ID)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")

	cancelled := f.newSession(f.class, 9)
	f.db.Model(&cancelled).Update("status", model.SessionCancelled)
	_, err = f.create(cancelled.ID)
	wantKnown(t, err, 409, ErrSessionCancelledCode)
}

func TestAbsenceRequest_DuplicatePendingRejectedButNewAfterCancel(t *testing.T) {
	f := newAbsenceFx(t)
	first, err := f.create(f.session.ID)
	if err != nil || first.Status != model.AbsenceRequestPending || first.ClassID != f.class.ID || first.SessionNumber != 3 {
		t.Fatalf("tạo đơn: %+v, %v", first, err)
	}
	if len(f.notes.sent) != 1 || f.notes.sent[0].UserIDs[0] != f.teacher.ID || f.notes.sent[0].NotificationType != model.NotificationTypeAbsenceRequestCreated {
		t.Fatalf("thông báo đơn mới cho giảng viên: %+v", f.notes.sent)
	}
	wantAbsenceData(t, f.notes.sent[0], first)

	// Phụ huynh thứ hai của cùng con cũng không gửi trùng được (unique partial index).
	second := f.user("p2", "PARENT")
	if err := f.db.Create(&model.ParentStudentRelation{ParentUserID: second.ID, StudentUserID: f.child.ID, Status: model.ParentStudentStatusActive}).Error; err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.Create(f.ctx, second.ID, f.child.ID, dto.CreateAbsenceRequestDTO{SessionID: f.session.ID.String(), Reason: "trùng"})
	wantKnown(t, err, 409, ErrAbsenceRequestDuplicateCode)

	cancelled, err := f.svc.Cancel(f.ctx, f.parent.ID, f.child.ID, first.ID)
	if err != nil || cancelled.Status != model.AbsenceRequestCancelled {
		t.Fatalf("huỷ: %+v, %v", cancelled, err)
	}
	_, err = f.svc.Cancel(f.ctx, f.parent.ID, f.child.ID, first.ID)
	wantKnown(t, err, 409, ErrAbsenceRequestNotPendingCode)
	if _, err := f.create(f.session.ID); err != nil {
		t.Fatalf("sau khi huỷ phải gửi lại được: %v", err)
	}
	list, err := f.svc.ListForChild(f.ctx, f.parent.ID, f.child.ID, "", 1, 20)
	if err != nil || list.Total != 2 {
		t.Fatalf("ListForChild: %+v, %v", list, err)
	}
}

func TestAbsenceRequest_ApproveMarksExcused(t *testing.T) {
	f := newAbsenceFx(t)
	// Giảng viên đã điểm danh vắng (không phép) từ trước: duyệt phải đổi thành có phép, giữ ghi chú cũ.
	note := "vắng không báo"
	if err := f.db.Create(&model.SessionAttendance{SessionID: f.session.ID, StudentID: f.child.ID, Status: model.AttendanceAbsent, Note: &note}).Error; err != nil {
		t.Fatal(err)
	}
	req, err := f.create(f.session.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Người không quản lý lớp: học viên khác trong lớp -> 403; người ngoài lớp -> 404.
	member := f.user("m", "STUDENT")
	f.db.Create(&model.StudentClass{StudentID: member.ID, ClassID: f.class.ID, Status: "active"})
	_, err = f.svc.Review(f.ctx, member.ID, false, req.ID, true, "")
	wantKnown(t, err, 403, "ERR_FORBIDDEN")
	outsider := f.user("o", "TEACHER")
	_, err = f.svc.Review(f.ctx, outsider.ID, false, req.ID, true, "")
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	if f.attendance().Status != model.AttendanceAbsent {
		t.Fatal("bị từ chối quyền mà điểm danh vẫn đổi")
	}

	approved, err := f.svc.Review(f.ctx, f.teacher.ID, false, req.ID, true, "Đã nhận")
	if err != nil || approved.Status != model.AbsenceRequestApproved || approved.ReviewedBy == nil || *approved.ReviewedBy != f.teacher.ID {
		t.Fatalf("duyệt: %+v, %v", approved, err)
	}
	att := f.attendance()
	if att.Status != model.AttendanceExcused || att.Note == nil || *att.Note != note || att.VerifiedBy == nil || *att.VerifiedBy != f.teacher.ID {
		t.Fatalf("điểm danh sau duyệt: %+v", att)
	}
	// Kết quả gửi phụ huynh đang liên kết rồi tới chính học sinh.
	toParent, toChild := f.notes.sent[len(f.notes.sent)-2], f.notes.sent[len(f.notes.sent)-1]
	if toParent.NotificationType != model.NotificationTypeAbsenceRequestApproved || len(toParent.UserIDs) != 1 || toParent.UserIDs[0] != f.parent.ID {
		t.Fatalf("thông báo cho phụ huynh: %+v", toParent)
	}
	if toChild.NotificationType != model.NotificationTypeAbsenceRequestApproved || len(toChild.UserIDs) != 1 || toChild.UserIDs[0] != f.child.ID {
		t.Fatalf("thông báo cho học sinh: %+v", toChild)
	}
	wantAbsenceData(t, toParent, approved)
	wantAbsenceData(t, toChild, approved)

	_, err = f.svc.Review(f.ctx, f.teacher.ID, false, req.ID, false, "Đổi ý")
	wantKnown(t, err, 409, ErrAbsenceRequestNotPendingCode)
	_, err = f.create(f.session.ID)
	wantKnown(t, err, 409, ErrAbsenceAlreadyApprovedCode)

	pending, err := f.svc.ListForTeacher(f.ctx, f.teacher.ID, false, nil, model.AbsenceRequestApproved, 1, 20)
	if err != nil || pending.Total != 1 || pending.Items[0].ID != req.ID {
		t.Fatalf("ListForTeacher: %+v, %v", pending, err)
	}
	_, err = f.svc.ListForTeacher(f.ctx, outsider.ID, false, &f.class.ID, "", 1, 20)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
}

func TestAbsenceRequest_RejectRequiresReason(t *testing.T) {
	f := newAbsenceFx(t)
	req, err := f.create(f.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	sentBefore := len(f.notes.sent)
	for _, note := range []string{"", "   ", "\t\n"} {
		_, err = f.svc.Review(f.ctx, f.teacher.ID, false, req.ID, false, note)
		wantKnown(t, err, 400, "ERR_VALIDATION")
	}
	// Quyền kiểm trước lý do: người ngoài lớp vẫn nhận 404 (không lộ đơn), không phải 400.
	outsider := f.user("o2", "TEACHER")
	_, err = f.svc.Review(f.ctx, outsider.ID, false, req.ID, false, "")
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	var row model.AbsenceRequest
	if err := f.db.First(&row, "id = ?", req.ID).Error; err != nil || row.Status != model.AbsenceRequestPending {
		t.Fatalf("đơn bị đổi dù thiếu lý do: %+v, %v", row, err)
	}
	if len(f.notes.sent) != sentBefore {
		t.Fatal("từ chối bị 400 mà vẫn gửi thông báo")
	}
	// Lý do được cắt khoảng trắng và lưu; duyệt vẫn không cần lý do.
	rejected, err := f.svc.Review(f.ctx, f.teacher.ID, false, req.ID, false, "  Trùng giờ kiểm tra  ")
	if err != nil || rejected.Status != model.AbsenceRequestRejected || rejected.ReviewNote == nil || *rejected.ReviewNote != "Trùng giờ kiểm tra" {
		t.Fatalf("từ chối có lý do: %+v, %v", rejected, err)
	}
}

func TestAbsenceRequest_RejectCreatesNoAttendance(t *testing.T) {
	f := newAbsenceFx(t)
	req, err := f.create(f.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	rejected, err := f.svc.Review(f.ctx, f.teacher.ID, false, req.ID, false, "Không đủ lý do")
	if err != nil || rejected.Status != model.AbsenceRequestRejected || rejected.ReviewNote == nil {
		t.Fatalf("từ chối: %+v, %v", rejected, err)
	}
	if att := f.attendance(); att != nil {
		t.Fatalf("từ chối mà vẫn ghi điểm danh: %+v", att)
	}
	// Chưa có dòng điểm danh: duyệt một đơn mới tạo dòng excused.
	req2, err := f.create(f.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Review(f.ctx, f.teacher.ID, false, req2.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if att := f.attendance(); att == nil || att.Status != model.AttendanceExcused {
		t.Fatalf("duyệt khi chưa điểm danh: %+v", att)
	}
}

// Buổi bị huỷ sau khi phụ huynh gửi đơn: duyệt bị 409 ERR_SESSION_CANCELLED, không ghi điểm danh; từ chối vẫn được.
// Chống trùng nằm ở DB: index partial phủ cả đơn pending lẫn approved.
func TestAbsenceRequest_CancelledSessionCannotBeApproved(t *testing.T) {
	f := newAbsenceFx(t)
	req, err := f.create(f.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&model.ClassSession{}).Where("id = ?", f.session.ID).Update("status", model.SessionCancelled).Error; err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.Review(f.ctx, f.teacher.ID, false, req.ID, true, "")
	wantKnown(t, err, 409, ErrSessionCancelledCode)
	if att := f.attendance(); att != nil {
		t.Fatalf("buổi huỷ mà vẫn ghi điểm danh: %+v", att)
	}
	var st string
	f.db.Model(&model.AbsenceRequest{}).Where("id = ?", req.ID).Pluck("status", &st)
	if st != model.AbsenceRequestPending {
		t.Fatalf("duyệt bị chặn mà đơn đổi thành %q", st)
	}
	if out, err := f.svc.Review(f.ctx, f.teacher.ID, false, req.ID, false, "Buổi đã huỷ"); err != nil || out.Status != model.AbsenceRequestRejected {
		t.Fatalf("từ chối đơn của buổi đã huỷ: %+v, %v", out, err)
	}

	var def string
	f.db.Raw("SELECT indexdef FROM pg_indexes WHERE indexname = 'uq_absence_requests_active' AND schemaname = current_schema()").Scan(&def)
	if !strings.Contains(def, "UNIQUE") || !strings.Contains(def, "rejected") || !strings.Contains(def, "cancelled") {
		t.Fatalf("index chống trùng = %q, muốn UNIQUE partial loại rejected/cancelled", def)
	}
}
