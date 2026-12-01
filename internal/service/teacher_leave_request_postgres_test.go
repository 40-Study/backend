package service

// Postgres thật: đơn xin nghỉ của giảng viên (teacher_leave_request_service.go). Mỗi giảng viên chỉ thấy/rút đơn của mình; chỉ giảng
// viên của lớp xin nghỉ được; một buổi tối đa một đơn còn hiệu lực (DB chặn, kể cả hai lần gửi đồng thời).

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type leaveTeacherSet map[uuid.UUID]bool

func (s leaveTeacherSet) Exists(_ context.Context, id uuid.UUID) (bool, error) { return s[id], nil }

func newLeaveService(e *teacherScheduleEnv) *TeacherLeaveRequestService {
	teachers := leaveTeacherSet{e.coTeacher.ID: true, e.assistant.ID: true, e.substitute.ID: true}
	return NewTeacherLeaveRequestService(repository.NewTeacherLeaveRequestRepository(e.f.db), repository.NewScheduleRepository(e.f.db),
		repository.NewClassRepository(e.f.db), teachers)
}

func wantLeaveErr(t *testing.T, what string, err error, status int, code string) {
	t.Helper()
	var known *apperr.KnownError
	if !errors.As(err, &known) || known.Status != status || (code != "" && known.Code != code) {
		t.Errorf("%s: err=%v, muốn %d %s", what, err, status, code)
	}
}

func TestTeacherLeaveRequest_CreateListDetailCancel(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	svc := newLeaveService(e)
	ctx := context.Background()
	sess := e.session(t, ictDateOffset(2), "08:00", "09:00", nil)

	if got, err := svc.List(ctx, e.coTeacher.ID, "", 1, 20); err != nil || got.Total != 0 || len(got.Items) != 0 {
		t.Fatalf("danh sách rỗng: %+v err=%v", got, err)
	}
	subID := e.substitute.ID.String()
	created, err := svc.Create(ctx, e.coTeacher.ID, dto.CreateTeacherLeaveRequestDTO{SessionID: sess.ID.String(), Reason: "  Đi công tác  ", SubstituteTeacherID: &subID})
	if err != nil {
		t.Fatal(err)
	}
	if created.Status != "pending" || created.Reason != "Đi công tác" || created.SessionID != sess.ID || created.ClassID != e.class.ID ||
		created.ClassName == "" || created.SessionDate != sess.Date.Format("2006-01-02") || created.StartTime != "08:00" ||
		created.SubstituteTeacherID == nil || *created.SubstituteTeacherID != e.substitute.ID || created.SubstituteTeacherName == nil {
		t.Fatalf("đơn vừa tạo = %+v", created)
	}

	list, err := svc.List(ctx, e.coTeacher.ID, "pending", 1, 20)
	if err != nil || list.Total != 1 || len(list.Items) != 1 || list.Items[0].ID != created.ID || list.Page != 1 || list.PageSize != 20 {
		t.Fatalf("danh sách chờ duyệt: %+v err=%v", list, err)
	}
	if other, _ := svc.List(ctx, e.coTeacher.ID, "approved", 1, 20); other.Total != 0 {
		t.Fatalf("lọc approved ra %d đơn", other.Total)
	}
	wantLeaveErr(t, "lọc trạng thái lạ", func() error { _, err := svc.List(ctx, e.coTeacher.ID, "bogus", 1, 20); return err }(), 400, ErrTeacherLeaveInvalidStatus)

	detail, err := svc.Get(ctx, e.coTeacher.ID, created.ID)
	if err != nil || detail.ID != created.ID {
		t.Fatalf("chi tiết: %+v err=%v", detail, err)
	}
	// Giảng viên khác không thấy, không rút được đơn của người khác.
	_, err = svc.Get(ctx, e.assistant.ID, created.ID)
	wantLeaveErr(t, "người khác xem đơn", err, 404, "ERR_NOT_FOUND")
	_, err = svc.Cancel(ctx, e.assistant.ID, created.ID)
	wantLeaveErr(t, "người khác rút đơn", err, 404, "ERR_NOT_FOUND")
	if l, _ := svc.List(ctx, e.assistant.ID, "", 1, 20); l.Total != 0 {
		t.Fatalf("danh sách của người khác có %d đơn", l.Total)
	}

	cancelled, err := svc.Cancel(ctx, e.coTeacher.ID, created.ID)
	if err != nil || cancelled.Status != "cancelled" {
		t.Fatalf("rút đơn: %+v err=%v", cancelled, err)
	}
	_, err = svc.Cancel(ctx, e.coTeacher.ID, created.ID)
	wantLeaveErr(t, "rút đơn đã rút", err, 409, ErrTeacherLeaveNotPendingCode)

	// Đơn đã rút không chặn đơn mới cho cùng buổi.
	if _, err := svc.Create(ctx, e.coTeacher.ID, dto.CreateTeacherLeaveRequestDTO{SessionID: sess.ID.String(), Reason: "Gửi lại"}); err != nil {
		t.Fatalf("gửi lại sau khi rút: %v", err)
	}
	// Đơn đã được duyệt không rút được.
	e.f.db.Model(&model.TeacherLeaveRequest{}).Where("teacher_id = ? AND status = 'pending'", e.coTeacher.ID).Update("status", "approved")
	var approved model.TeacherLeaveRequest
	e.f.db.First(&approved, "teacher_id = ? AND status = 'approved'", e.coTeacher.ID)
	_, err = svc.Cancel(ctx, e.coTeacher.ID, approved.ID)
	wantLeaveErr(t, "rút đơn đã duyệt", err, 409, ErrTeacherLeaveNotPendingCode)
}

func TestTeacherLeaveRequest_CreateValidation(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	svc := newLeaveService(e)
	ctx := context.Background()
	sess := e.session(t, ictDateOffset(2), "08:00", "09:00", nil)
	create := func(actor model.User, sessionID uuid.UUID, reason string, sub *string) error {
		_, err := svc.Create(ctx, actor.ID, dto.CreateTeacherLeaveRequestDTO{SessionID: sessionID.String(), Reason: reason, SubstituteTeacherID: sub})
		return err
	}
	str := func(id uuid.UUID) *string { s := id.String(); return &s }

	wantLeaveErr(t, "lý do trống", create(e.coTeacher, sess.ID, "   ", nil), 400, "ERR_VALIDATION")
	wantLeaveErr(t, "buổi không tồn tại", create(e.coTeacher, uuid.New(), "x", nil), 404, "ERR_NOT_FOUND")
	wantLeaveErr(t, "học viên xin nghỉ buổi của lớp", create(e.student, sess.ID, "x", nil), 404, "ERR_NOT_FOUND")
	wantLeaveErr(t, "giảng viên lạ", create(e.stranger, sess.ID, "x", nil), 404, "ERR_NOT_FOUND")
	wantLeaveErr(t, "tự đề cử mình dạy thay", create(e.coTeacher, sess.ID, "x", str(e.coTeacher.ID)), 400, ErrTeacherLeaveSubstituteCode)
	wantLeaveErr(t, "người dạy thay không phải giảng viên", create(e.coTeacher, sess.ID, "x", str(e.student.ID)), 400, ErrTeacherLeaveSubstituteCode)
	wantLeaveErr(t, "người dạy thay không tồn tại", create(e.coTeacher, sess.ID, "x", str(uuid.New())), 400, ErrTeacherLeaveSubstituteCode)

	cancelled := e.session(t, ictDateOffset(3), "08:00", "09:00", nil)
	e.f.db.Model(&model.ClassSession{}).Where("id = ?", cancelled.ID).Update("status", model.SessionCancelled)
	wantLeaveErr(t, "buổi đã huỷ", create(e.coTeacher, cancelled.ID, "x", nil), 409, ErrSessionCancelledCode)
	ended := e.session(t, ictDateOffset(-1), "08:00", "09:00", nil) // cột status vẫn scheduled nhưng đã qua giờ kết thúc
	wantLeaveErr(t, "buổi đã kết thúc", create(e.coTeacher, ended.ID, "x", nil), 409, ErrTeacherLeaveSessionEndedCode)

	// Trợ giảng xin nghỉ được; người dạy thay của buổi cũng xin nghỉ được buổi đó.
	if err := create(e.assistant, sess.ID, "Bận", nil); err != nil {
		t.Errorf("trợ giảng xin nghỉ: %v", err)
	}
	subSess := e.session(t, ictDateOffset(4), "08:00", "09:00", &e.substitute)
	if err := create(e.substitute, subSess.ID, "Bận", nil); err != nil {
		t.Errorf("người dạy thay xin nghỉ buổi được giao: %v", err)
	}
	var n int64
	e.f.db.Model(&model.TeacherLeaveRequest{}).Count(&n)
	if n != 2 {
		t.Errorf("có %d đơn, muốn 2 (các yêu cầu bị từ chối không được ghi)", n)
	}
}

func TestTeacherLeaveRequest_DuplicateAndConcurrentSubmitsCreateOne(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	svc := newLeaveService(e)
	sess := e.session(t, ictDateOffset(2), "08:00", "09:00", nil)
	req := dto.CreateTeacherLeaveRequestDTO{SessionID: sess.ID.String(), Reason: "Bận"}

	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < cap(errs); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.Create(context.Background(), e.coTeacher.ID, req)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	ok := 0
	for err := range errs {
		if err == nil {
			ok++
			continue
		}
		wantLeaveErr(t, "gửi trùng", err, 409, ErrTeacherLeaveDuplicateCode)
	}
	if ok != 1 {
		t.Fatalf("%d lần gửi thành công, muốn đúng 1", ok)
	}
	var n int64
	e.f.db.Model(&model.TeacherLeaveRequest{}).Count(&n)
	if n != 1 {
		t.Fatalf("có %d đơn, muốn 1", n)
	}
}
