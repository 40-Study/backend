package service

// Postgres thật, sửa sau review GD2 B2b: ô chọn người dạy thay của lớp cá nhân không lộ giảng viên toàn nền tảng và chỉ chủ lớp /
// admin gọi được; busy tính theo lô; lọc class_id cho quyền tổ chức trên lớp khoá phí sàn chỉ xem; tra khoá phí sàn lỗi thì
// đường ghi fail-closed còn đường đọc vẫn cho qua.

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// strictFailGate: ClassLocked cho qua (false) như PlatformFeeLock khi DB lỗi, còn ClassLockedStrict báo lỗi.
type strictFailGate struct{ lockedClassGate }

func (strictFailGate) ClassLockedStrict(context.Context, uuid.UUID) (bool, error) {
	return false, errors.New("db down")
}

func TestTeacherLeaveReviewFix_UngVienLopCaNhanGioiHan(t *testing.T) {
	e := newLeaveReviewEnv(t, nil)
	ctx := context.Background()
	sess := e.session(t, ictDateOffset(2), "08:00", "09:00", nil)
	created := e.request(t, e.assistant, sess, nil)
	// Giảng viên chính có buổi khác của lớp trùng giờ: bận.
	e.session(t, sess.Date, "08:30", "09:30", nil)
	// substitute cùng tổ chức với người tạo lớp: được hiện; newTeacher không liên quan: không hiện.
	org := model.Organization{Name: "QA leave personal org " + uuid.NewString()[:8]}
	mustCreate(t, e.f.db, &org)
	role := model.Role{Name: "QA_LEAVE_P", OrganizationID: &org.ID}
	mustCreate(t, e.f.db, &role)
	for _, u := range []model.User{e.creator, e.substitute} {
		mustCreate(t, e.f.db, &model.UserOrganizationRole{UserID: u.ID, RoleID: role.ID, OrganizationID: org.ID, Status: model.UserOrgRoleStatusActive})
	}

	got, err := e.review.SubstituteCandidates(ctx, e.creator.ID, false, created.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	byID := map[uuid.UUID]dto.LeaveSubstituteCandidateDTO{}
	for _, c := range got {
		byID[c.ID] = c
	}
	if c, ok := byID[e.coTeacher.ID]; !ok || !c.Busy {
		t.Errorf("giảng viên chính của lớp: %+v có=%v, muốn có và busy", c, ok)
	}
	if c, ok := byID[e.substitute.ID]; !ok || c.Busy {
		t.Errorf("giảng viên cùng tổ chức với chủ lớp: %+v có=%v, muốn có và rảnh", c, ok)
	}
	for name, u := range map[string]model.User{"giảng viên không liên quan": e.newTeacher, "người xin nghỉ": e.assistant} {
		if _, ok := byID[u.ID]; ok {
			t.Errorf("%s có trong ô chọn lớp cá nhân", name)
		}
	}
	// Giảng viên chính (duyệt được nhưng không phải chủ lớp): 403. Admin: được.
	_, err = e.review.SubstituteCandidates(ctx, e.coTeacher.ID, false, created.ID, "")
	wantLeaveErr(t, "giảng viên chính xem ứng viên lớp cá nhân", err, 403, ErrTeacherLeaveForbiddenCode)
	if _, err := e.review.SubstituteCandidates(ctx, e.admin.ID, true, created.ID, ""); err != nil {
		t.Fatalf("admin xem ứng viên: %v", err)
	}
	// SubstituteBusyMany khớp SubstituteBusy từng người.
	many, err := e.review.repo.SubstituteBusyMany(ctx, []uuid.UUID{e.coTeacher.ID, e.substitute.ID}, sess.ID, sess.Date, sess.StartTime, sess.EndTime)
	if err != nil || !many[e.coTeacher.ID] || many[e.substitute.ID] {
		t.Fatalf("SubstituteBusyMany = %v err=%v", many, err)
	}
}

func TestTeacherLeaveReviewFix_LocLopKhoaPhiSanChoQuyenToChuc(t *testing.T) {
	e := newLeaveOrgEnv(t)
	ctx := WithPartnerGate(context.Background(), lockedClassGate{class: e.class.ID})
	q := dto.TeacherLeaveReviewQuery{ClassID: &e.class.ID, Page: 1, PageSize: 20}
	l, err := e.review.List(ctx, e.academic.ID, false, q)
	if err != nil || l.Total != 1 || !l.Items[0].FeeLocked {
		t.Fatalf("giáo vụ lọc class_id lớp khoá phí sàn = %+v err=%v", l, err)
	}
	// Người không có quyền tổ chức vẫn 404.
	_, err = e.review.List(ctx, e.accountant.ID, false, q)
	wantLeaveErr(t, "kế toán lọc class_id", err, 404, "ERR_NOT_FOUND")
}

func TestTeacherLeaveReviewFix_TraKhoaLoiThiGhiFailClosed(t *testing.T) {
	e := newLeaveOrgEnv(t)
	ctx := WithPartnerGate(context.Background(), strictFailGate{})
	if _, err := e.review.Get(ctx, e.academic.ID, false, e.reqA.ID); err != nil {
		t.Fatalf("đọc khi tra khoá lỗi phải cho qua: %v", err)
	}
	if _, err := e.review.Approve(ctx, e.academic.ID, false, e.reqA.ID, dto.ReviewTeacherLeaveRequestDTO{}); err == nil {
		t.Fatal("duyệt khi tra khoá phí sàn lỗi phải thất bại")
	}
	if _, err := e.review.Reject(ctx, e.academic.ID, false, e.reqA.ID, "không"); err == nil {
		t.Fatal("từ chối khi tra khoá phí sàn lỗi phải thất bại")
	}
	if r := e.leaveRow(t, e.reqA.ID); r.Status != model.TeacherLeavePending {
		t.Fatalf("đơn bị đổi sang %s", r.Status)
	}
	// Admin không tra khoá.
	if _, err := e.review.Approve(ctx, e.admin.ID, true, e.reqA.ID, dto.ReviewTeacherLeaveRequestDTO{}); err != nil {
		t.Fatalf("admin duyệt: %v", err)
	}
}
