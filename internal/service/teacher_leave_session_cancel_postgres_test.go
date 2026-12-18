package service

// Postgres thật: duyệt/tự duyệt đơn xin nghỉ quyết định số phận của buổi học. Có người dạy thay: buổi giữ, giao người đó.
// Không có người dạy thay mà người xin nghỉ đang dạy buổi: buổi bị huỷ qua đường huỷ-dồn-bài của lịch, học viên và phụ huynh được
// báo. Lớp cá nhân tự duyệt ngay khi gửi; lớp tổ chức vẫn chờ người có quyền duyệt.

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type failingLeaveCanceller struct{}

func (failingLeaveCanceller) CancelSessionForLeave(context.Context, uuid.UUID, uuid.UUID, string) (*dto.SessionCancelResultDTO, error) {
	return nil, errors.New("không huỷ được")
}

// notifiedUsers: người nhận thông báo "Buổi học đã huỷ" (loại lesson_reminder) của lớp.
func (s *leaveNotifierSpy) cancelledNoticeUsers() map[uuid.UUID]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[uuid.UUID]bool{}
	for _, n := range s.sent {
		if n.Title == "Buổi học đã huỷ" {
			for _, id := range n.UserIDs {
				out[id] = true
			}
		}
	}
	return out
}

// classAudience: một học viên đang học và một phụ huynh đang liên kết với học viên đó.
func (e *leaveReviewEnv) classAudience(t *testing.T) (student, parent model.User) {
	t.Helper()
	student, parent = e.enrolled(t), e.f.user("parent")
	mustCreate(t, e.f.db, &model.ParentStudentRelation{ParentUserID: parent.ID, StudentUserID: student.ID, Status: model.ParentStudentStatusActive})
	return student, parent
}

func (e *leaveReviewEnv) autoApproveLeave() *TeacherLeaveRequestService {
	return newLeaveService(e.teacherScheduleEnv).WithAutoApprover(e.review)
}

// Org: duyệt có người dạy thay giữ nguyên buổi (hành vi cũ); không người dạy thay thì huỷ buổi, báo học viên + phụ huynh.
func TestTeacherLeaveSessionOrg_DuyetCoVaKhongCoNguoiDayThay(t *testing.T) {
	e := newLeaveOrgEnv(t)
	ctx := context.Background()
	student, parent := e.classAudience(t)
	grantDefaultOrgRole(t, e.f.db, e.newTeacher, e.orgA, repository.OrgTeacherRoleName)

	withSub := e.session(t, ictDateOffset(5), "08:00", "09:00", nil)
	req := e.request(t, e.coTeacher, withSub, nil)
	out, err := e.review.Approve(ctx, e.orgAdmin.ID, false, req.ID, dto.ReviewTeacherLeaveRequestDTO{SubstituteTeacherID: strPtr(e.newTeacher.ID.String())})
	if err != nil || out.Status != "approved" || out.SessionOutcome != dto.LeaveOutcomeSubstituteAssigned || out.SessionCancel != nil {
		t.Fatalf("duyệt có người dạy thay: %+v err=%v", out, err)
	}
	if st := e.sessionStatus(t, withSub.ID); st != model.SessionScheduled {
		t.Fatalf("buổi có người dạy thay status %q, muốn scheduled", st)
	}
	if sub := e.sessionSubstitute(t, withSub.ID); sub == nil || *sub != e.newTeacher.ID {
		t.Fatalf("người dạy thay của buổi = %v", sub)
	}
	if got := e.notifier.cancelledNoticeUsers(); len(got) != 0 {
		t.Fatalf("có người dạy thay mà vẫn báo huỷ buổi: %v", got)
	}

	noSub := e.session(t, ictDateOffset(6), "08:00", "09:00", nil)
	req2 := e.request(t, e.coTeacher, noSub, nil)
	out, err = e.review.Approve(ctx, e.orgAdmin.ID, false, req2.ID, dto.ReviewTeacherLeaveRequestDTO{})
	if err != nil || out.Status != "approved" || out.SessionOutcome != dto.LeaveOutcomeSessionCancelled || out.SessionCancel == nil ||
		out.SessionCancel.CancelledSessionID != noSub.ID {
		t.Fatalf("duyệt không người dạy thay: %+v err=%v", out, err)
	}
	var cancelled model.ClassSession
	e.f.db.First(&cancelled, "id = ?", noSub.ID)
	if cancelled.Status != model.SessionCancelled || cancelled.CancelledAt == nil || cancelled.CancelReason == nil || *cancelled.CancelReason != leaveCancelReason {
		t.Fatalf("buổi không ai dạy: status=%s reason=%v", cancelled.Status, cancelled.CancelReason)
	}
	got := e.notifier.cancelledNoticeUsers()
	if !got[student.ID] || !got[parent.ID] {
		t.Fatalf("học viên %v / phụ huynh %v chưa được báo huỷ buổi: %v", got[student.ID], got[parent.ID], got)
	}
}

// Trợ giảng xin nghỉ không làm buổi mất người dạy (giảng viên chính vẫn dạy): duyệt không người dạy thay giữ nguyên buổi.
func TestTeacherLeaveSessionOrg_TroGiangNghiBuoiGiuNguyen(t *testing.T) {
	e := newLeaveOrgEnv(t)
	out, err := e.review.Approve(context.Background(), e.orgAdmin.ID, false, e.reqA.ID, dto.ReviewTeacherLeaveRequestDTO{})
	if err != nil || out.SessionOutcome != dto.LeaveOutcomeSessionUnchanged {
		t.Fatalf("trợ giảng nghỉ: %+v err=%v", out, err)
	}
	if st := e.sessionStatus(t, e.sessA.ID); st != model.SessionScheduled {
		t.Fatalf("buổi của trợ giảng nghỉ status %q, muốn scheduled", st)
	}
}

// Huỷ buổi lỗi (buổi đã bắt đầu, hoặc dịch vụ lịch lỗi): đơn không kẹt ở "đã duyệt", người duyệt nhận lỗi và duyệt lại được.
func TestTeacherLeaveSessionOrg_HuyBuoiLoiThiDonVeChoDuyet(t *testing.T) {
	e := newLeaveOrgEnv(t)
	ctx := context.Background()

	started := e.session(t, ictDateOffset(0), "00:00", "23:59", nil)
	req := e.request(t, e.coTeacher, started, nil)
	_, err := e.review.Approve(ctx, e.orgAdmin.ID, false, req.ID, dto.ReviewTeacherLeaveRequestDTO{})
	wantLeaveErr(t, "buổi đã bắt đầu, không người dạy thay", err, 409, ErrTeacherLeaveSessionEndedCode)
	if r := e.leaveRow(t, req.ID); r.Status != model.TeacherLeavePending {
		t.Fatalf("đơn sau lỗi có status %q, muốn pending", r.Status)
	}

	future := e.session(t, ictDateOffset(7), "08:00", "09:00", nil)
	req2 := e.request(t, e.coTeacher, future, nil)
	good := e.review.canceller
	e.review.canceller = failingLeaveCanceller{}
	if _, err := e.review.Approve(ctx, e.orgAdmin.ID, false, req2.ID, dto.ReviewTeacherLeaveRequestDTO{}); err == nil {
		t.Fatal("dịch vụ lịch lỗi mà duyệt vẫn báo thành công")
	}
	if r := e.leaveRow(t, req2.ID); r.Status != model.TeacherLeavePending || r.ReviewedBy != nil || r.ReviewedAt != nil {
		t.Fatalf("đơn sau khi huỷ lỗi: %+v", r)
	}
	if st := e.sessionStatus(t, future.ID); st != model.SessionScheduled {
		t.Fatalf("huỷ lỗi mà buổi đổi status %q", st)
	}
	e.review.canceller = good
	if out, err := e.review.Approve(ctx, e.orgAdmin.ID, false, req2.ID, dto.ReviewTeacherLeaveRequestDTO{}); err != nil || out.SessionOutcome != dto.LeaveOutcomeSessionCancelled {
		t.Fatalf("duyệt lại: %+v err=%v", out, err)
	}
}

// Lớp tổ chức vẫn chờ duyệt dù có bật tự duyệt: chỉ lớp cá nhân được tự duyệt.
func TestTeacherLeaveSessionOrg_DonLopToChucVanChoDuyet(t *testing.T) {
	e := newLeaveOrgEnv(t)
	sess := e.session(t, ictDateOffset(5), "08:00", "09:00", nil)
	out, err := e.autoApproveLeave().Create(context.Background(), e.coTeacher.ID, dto.CreateTeacherLeaveRequestDTO{SessionID: sess.ID.String(), Reason: "Bận"})
	if err != nil || out.Status != model.TeacherLeavePending || out.SessionOutcome != "" || out.ReviewedBy != nil {
		t.Fatalf("đơn lớp tổ chức: %+v err=%v", out, err)
	}
	if st := e.sessionStatus(t, sess.ID); st != model.SessionScheduled {
		t.Fatalf("đơn chờ duyệt mà buổi đổi status %q", st)
	}
}

// Lớp cá nhân: giảng viên chính xin nghỉ không người dạy thay được tự duyệt, buổi huỷ, học viên + phụ huynh được báo; có người dạy
// thay thì giao buổi; trợ giảng xin nghỉ thì buổi giữ nguyên.
func TestTeacherLeaveSessionPersonal_TuDuyetNgayKhiGui(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	student, parent := e.classAudience(t)
	svc := e.autoApproveLeave()
	create := func(actor model.User, sess model.ClassSession, sub *model.User) *dto.TeacherLeaveRequestDTO {
		t.Helper()
		in := dto.CreateTeacherLeaveRequestDTO{SessionID: sess.ID.String(), Reason: "Bận việc"}
		if sub != nil {
			in.SubstituteTeacherID = strPtr(sub.ID.String())
		}
		out, err := svc.Create(ctx, actor.ID, in)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	cancelled := e.session(t, ictDateOffset(3), "08:00", "09:00", nil)
	out := create(e.coTeacher, cancelled, nil)
	if out.Status != model.TeacherLeaveApproved || out.OrganizationID != nil || out.ReviewedBy == nil || *out.ReviewedBy != e.coTeacher.ID ||
		out.SessionOutcome != dto.LeaveOutcomeSessionCancelled || out.SessionCancel == nil {
		t.Fatalf("lớp cá nhân không người dạy thay: %+v", out)
	}
	if st := e.sessionStatus(t, cancelled.ID); st != model.SessionCancelled {
		t.Fatalf("buổi status %q, muốn cancelled", st)
	}
	got := e.notifier.cancelledNoticeUsers()
	if !got[student.ID] || !got[parent.ID] {
		t.Fatalf("học viên/phụ huynh chưa được báo: %v", got)
	}
	if got[e.coTeacher.ID] {
		t.Fatal("người tự xin nghỉ không cần nhận báo huỷ của chính mình")
	}

	assigned := e.session(t, ictDateOffset(4), "08:00", "09:00", nil)
	out = create(e.coTeacher, assigned, &e.substitute)
	if out.Status != model.TeacherLeaveApproved || out.SessionOutcome != dto.LeaveOutcomeSubstituteAssigned {
		t.Fatalf("lớp cá nhân có người dạy thay: %+v", out)
	}
	if st, sub := e.sessionStatus(t, assigned.ID), e.sessionSubstitute(t, assigned.ID); st != model.SessionScheduled || sub == nil || *sub != e.substitute.ID {
		t.Fatalf("buổi có người dạy thay: status=%s sub=%v", st, sub)
	}

	assistantSess := e.session(t, ictDateOffset(5), "08:00", "09:00", nil)
	out = create(e.assistant, assistantSess, nil)
	if out.Status != model.TeacherLeaveApproved || out.SessionOutcome != dto.LeaveOutcomeSessionUnchanged {
		t.Fatalf("trợ giảng lớp cá nhân: %+v", out)
	}
	if st := e.sessionStatus(t, assistantSess.ID); st != model.SessionScheduled {
		t.Fatalf("trợ giảng nghỉ mà buổi đổi status %q", st)
	}
}

// Tự duyệt lỗi (buổi đã bắt đầu): đơn bị rút để giảng viên gửi lại, không kẹt ở "chờ duyệt" mà không ai duyệt được.
func TestTeacherLeaveSessionPersonal_TuDuyetLoiThiRutDon(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	started := e.session(t, ictDateOffset(0), "00:00", "23:59", nil)
	_, err := e.autoApproveLeave().Create(ctx, e.coTeacher.ID, dto.CreateTeacherLeaveRequestDTO{SessionID: started.ID.String(), Reason: "Bận"})
	wantLeaveErr(t, "buổi đã bắt đầu", err, 409, ErrTeacherLeaveSessionEndedCode)
	var rows []model.TeacherLeaveRequest
	e.f.db.Find(&rows, "session_id = ?", started.ID)
	if len(rows) != 1 || rows[0].Status != model.TeacherLeaveCancelled {
		t.Fatalf("đơn sau tự duyệt lỗi: %+v", rows)
	}
	if st := e.sessionStatus(t, started.ID); st != model.SessionScheduled {
		t.Fatalf("buổi status %q", st)
	}
}
