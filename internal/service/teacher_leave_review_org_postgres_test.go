package service

// Postgres thật, GD2 B2b (ORG-2.8): duyệt đơn xin nghỉ của giảng viên từ khu tổ chức. PermissionChecker THẬT trên bộ vai mặc
// định của tổ chức (EnsureOrgRolePermissions), nên ma trận quyền theo đúng quyền seed: ORG_ADMIN / ORG_ACADEMIC duyệt được,
// ORG_ACCOUNTANT / ORG_TEACHER không. Lọc ?organization_id không lộ đơn của tổ chức khác hay lớp cá nhân; lớp tổ chức khoá
// phí sàn chỉ xem; người dạy thay phải là giảng viên thuộc tổ chức của lớp và không trùng giờ.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/data"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type leaveOrgEnv struct {
	*leaveReviewEnv
	orgA, orgB                                 model.Organization
	orgAdmin, academic, accountant, orgTeacher model.User
	academicB                                  model.User
	classB, personal                           model.Class
	reqA, reqB, reqPersonal                    *dto.TeacherLeaveRequestDTO
	sessA                                      model.ClassSession
}

// ensureOrgDefaultRoles: quyền tổ chức có trong bảng permissions (như sau seeder) rồi dựng bộ vai mặc định của tổ chức.
func ensureOrgDefaultRoles(t *testing.T, db *gorm.DB, org model.Organization) {
	t.Helper()
	for _, name := range data.OrgPermissionNames() {
		p := model.Permission{Name: name}
		if err := db.Where("name = ?", name).FirstOrCreate(&p).Error; err != nil {
			t.Fatalf("permission %s: %v", name, err)
		}
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		_, err := repository.EnsureOrgRolePermissions(tx, org.ID)
		return err
	}); err != nil {
		t.Fatalf("vai mặc định của tổ chức: %v", err)
	}
}

func grantDefaultOrgRole(t *testing.T, db *gorm.DB, u model.User, org model.Organization, roleName string) {
	t.Helper()
	var r model.Role
	if err := db.Where("organization_id = ? AND name = ?", org.ID, roleName).First(&r).Error; err != nil {
		t.Fatalf("vai %s: %v", roleName, err)
	}
	mustCreate(t, db, &model.UserOrganizationRole{UserID: u.ID, RoleID: r.ID, OrganizationID: org.ID, Status: model.UserOrgRoleStatusActive})
}

// newLeaveOrgEnv: lớp của fixture thuộc tổ chức A (đơn reqA của trợ giảng), một lớp của tổ chức B (reqB) và một lớp cá nhân
// do giảng viên chính của lớp A tạo (reqPersonal). Học viên của tổ chức A giữ các vai mặc định.
func newLeaveOrgEnv(t *testing.T) *leaveOrgEnv {
	base := newTeacherScheduleEnv(t)
	db := base.f.db
	e := &leaveOrgEnv{}
	e.orgA = model.Organization{Name: "QA leave orgA " + uuid.NewString()[:8]}
	e.orgB = model.Organization{Name: "QA leave orgB " + uuid.NewString()[:8]}
	mustCreate(t, db, &e.orgA)
	mustCreate(t, db, &e.orgB)
	ensureOrgDefaultRoles(t, db, e.orgA)
	ensureOrgDefaultRoles(t, db, e.orgB)
	db.Model(&model.Class{}).Where("id = ?", base.class.ID).Update("organization_id", e.orgA.ID)

	checker := middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(db), repository.NewSystemRoleRepository(db),
		repository.NewUserOrganizationRoleRepository(db), repository.NewRoleRepository(db))
	lr := &leaveReviewEnv{teacherScheduleEnv: base, notifier: &leaveNotifierSpy{}}
	lr.leave = newLeaveService(base)
	teachers := leaveTeacherSet{base.coTeacher.ID: true, base.assistant.ID: true, base.substitute.ID: true, base.newTeacher.ID: true}
	grantLeaveTeachers(t, db, base.coTeacher, base.assistant, base.substitute, base.newTeacher)
	lr.review = NewTeacherLeaveReviewService(repository.NewTeacherLeaveRequestRepository(db), repository.NewClassRepository(db),
		repository.NewCourseRepository(db), teachers, checker, lr.notifier).WithSessionCanceller(base.svc.WithSessionNotifier(lr.notifier))
	e.leaveReviewEnv = lr

	e.orgAdmin, e.academic, e.accountant, e.orgTeacher = base.f.user("org-admin"), base.f.user("academic"), base.f.user("accountant"), base.f.user("org-teacher")
	e.academicB = base.f.user("academic-b")
	grantDefaultOrgRole(t, db, e.orgAdmin, e.orgA, repository.OrgAdminRoleName)
	grantDefaultOrgRole(t, db, e.academic, e.orgA, repository.OrgAcademicRoleName)
	grantDefaultOrgRole(t, db, e.accountant, e.orgA, repository.OrgAccountantRoleName)
	grantDefaultOrgRole(t, db, e.orgTeacher, e.orgA, repository.OrgTeacherRoleName)
	grantDefaultOrgRole(t, db, e.academicB, e.orgB, repository.OrgAcademicRoleName)

	e.sessA = base.session(t, ictDateOffset(2), "08:00", "09:00", nil)
	e.reqA = lr.request(t, base.assistant, e.sessA, nil)

	e.classB = model.Class{Name: "QA leave orgB class", Status: "active", CreatedBy: &base.creator.ID, OrganizationID: &e.orgB.ID}
	mustCreate(t, db, &e.classB)
	mustCreate(t, db, &model.TeacherClass{TeacherID: base.assistant.ID, ClassID: e.classB.ID, Role: "assistant"})
	sessB := model.ClassSession{ClassID: e.classB.ID, SessionNumber: 1, Date: ictDateOffset(3), StartTime: "08:00", EndTime: "09:00", Status: model.SessionScheduled}
	mustCreate(t, db, &sessB)
	e.reqB = lr.request(t, base.assistant, sessB, nil)

	e.personal = model.Class{Name: "QA leave personal", Status: "active", CreatedBy: &base.coTeacher.ID}
	mustCreate(t, db, &e.personal)
	mustCreate(t, db, &model.TeacherClass{TeacherID: base.assistant.ID, ClassID: e.personal.ID, Role: "assistant"})
	sessP := model.ClassSession{ClassID: e.personal.ID, SessionNumber: 1, Date: ictDateOffset(4), StartTime: "08:00", EndTime: "09:00", Status: model.SessionScheduled}
	mustCreate(t, db, &sessP)
	e.reqPersonal = lr.request(t, base.assistant, sessP, nil)
	return e
}

func leaveIDs(l *dto.TeacherLeaveRequestListDTO) map[uuid.UUID]bool {
	out := map[uuid.UUID]bool{}
	for _, it := range l.Items {
		out[it.ID] = true
	}
	return out
}

func orgQuery(org uuid.UUID) dto.TeacherLeaveReviewQuery {
	return dto.TeacherLeaveReviewQuery{OrganizationID: &org, Page: 1, PageSize: 50}
}

// Lọc theo tổ chức: chỉ đơn của lớp thuộc đúng tổ chức đó, không bao giờ của tổ chức khác hay lớp cá nhân (kể cả khi người gọi
// còn duyệt được lớp cá nhân theo vai trên lớp). Người không có ORG_LEAVE_APPROVE ở tổ chức nhận 403.
func TestTeacherLeaveReviewOrg_LocTheoToChucKhongLoDonToChucKhac(t *testing.T) {
	e := newLeaveOrgEnv(t)
	ctx := context.Background()

	l, err := e.review.List(ctx, e.academic.ID, false, orgQuery(e.orgA.ID))
	if err != nil {
		t.Fatal(err)
	}
	if ids := leaveIDs(l); l.Total != 1 || !ids[e.reqA.ID] {
		t.Fatalf("giáo vụ A lọc tổ chức A = %+v, muốn chỉ đơn của lớp A", l)
	}
	if l.Items[0].OrganizationID == nil || *l.Items[0].OrganizationID != e.orgA.ID || l.Items[0].FeeLocked {
		t.Fatalf("đơn trong danh sách: organization_id=%v fee_locked=%v", l.Items[0].OrganizationID, l.Items[0].FeeLocked)
	}
	// Giáo vụ A dò tổ chức B: 403, không trả gì.
	_, err = e.review.List(ctx, e.academic.ID, false, orgQuery(e.orgB.ID))
	wantLeaveErr(t, "giáo vụ A lọc tổ chức B", err, 403, ErrTeacherLeaveForbiddenCode)
	// Giáo vụ B chỉ thấy đơn của B.
	if l, err := e.review.List(ctx, e.academicB.ID, false, orgQuery(e.orgB.ID)); err != nil || l.Total != 1 || !leaveIDs(l)[e.reqB.ID] {
		t.Fatalf("giáo vụ B lọc tổ chức B = %+v err=%v", l, err)
	}
	// Giảng viên chính của lớp A (cũng là chủ lớp cá nhân) không có quyền tổ chức: 403 ở khu tổ chức, dù duyệt được cả hai lớp
	// theo vai trên lớp ở danh sách thường.
	_, err = e.review.List(ctx, e.coTeacher.ID, false, orgQuery(e.orgA.ID))
	wantLeaveErr(t, "giảng viên chính lọc tổ chức", err, 403, ErrTeacherLeaveForbiddenCode)
	if l, err := e.review.listBy(ctx, e.coTeacher.ID, false, nil, "", 1, 50); err != nil || !leaveIDs(l)[e.reqA.ID] || !leaveIDs(l)[e.reqPersonal.ID] || leaveIDs(l)[e.reqB.ID] {
		t.Fatalf("danh sách thường của giảng viên chính = %+v err=%v", l, err)
	}
	// Lọc tổ chức + lớp của tổ chức khác (hoặc lớp cá nhân): 404, không lộ đơn.
	for _, cid := range []uuid.UUID{e.classB.ID, e.personal.ID} {
		q := orgQuery(e.orgA.ID)
		q.ClassID = &cid
		_, err = e.review.List(ctx, e.academic.ID, false, q)
		wantLeaveErr(t, "lọc tổ chức A kèm lớp ngoài tổ chức", err, 404, "ERR_NOT_FOUND")
	}
	q := orgQuery(e.orgA.ID)
	q.ClassID = &e.class.ID
	if l, err := e.review.List(ctx, e.academic.ID, false, q); err != nil || l.Total != 1 {
		t.Fatalf("lọc tổ chức A kèm lớp A = %+v err=%v", l, err)
	}
	// Admin hệ thống lọc tổ chức B: chỉ đơn của B.
	if l, err := e.review.List(ctx, e.admin.ID, true, orgQuery(e.orgB.ID)); err != nil || l.Total != 1 || !leaveIDs(l)[e.reqB.ID] {
		t.Fatalf("admin lọc tổ chức B = %+v err=%v", l, err)
	}
	// Tổ chức đã xoá mềm: không ai còn quyền ở đó.
	e.f.db.Delete(&e.orgB)
	_, err = e.review.List(ctx, e.academicB.ID, false, orgQuery(e.orgB.ID))
	wantLeaveErr(t, "tổ chức đã xoá", err, 403, ErrTeacherLeaveForbiddenCode)
}

// Ma trận quyền theo bộ vai mặc định: quản trị và giáo vụ xem + duyệt/từ chối được; kế toán và giảng viên của tổ chức không.
func TestTeacherLeaveReviewOrg_MaTranVaiMacDinh(t *testing.T) {
	e := newLeaveOrgEnv(t)
	ctx := context.Background()
	cases := []struct {
		name      string
		user      model.User
		listCode  int    // 0 = được
		getStatus int    // 0 = được
		getCode   string // mã lỗi xem/duyệt khi không được
	}{
		{"ORG_ADMIN", e.orgAdmin, 0, 0, ""},
		{"ORG_ACADEMIC", e.academic, 0, 0, ""},
		{"ORG_ACCOUNTANT", e.accountant, 403, 404, "ERR_NOT_FOUND"},
		{"ORG_TEACHER", e.orgTeacher, 403, 404, "ERR_NOT_FOUND"},
	}
	for _, c := range cases {
		l, err := e.review.List(ctx, c.user.ID, false, orgQuery(e.orgA.ID))
		if c.listCode == 0 {
			if err != nil || l.Total != 1 {
				t.Errorf("%s danh sách: %+v err=%v", c.name, l, err)
			}
		} else {
			wantLeaveErr(t, c.name+" danh sách", err, c.listCode, ErrTeacherLeaveForbiddenCode)
		}
		_, err = e.review.Get(ctx, c.user.ID, false, e.reqA.ID)
		if c.getStatus == 0 {
			if err != nil {
				t.Errorf("%s xem đơn: %v", c.name, err)
			}
		} else {
			wantLeaveErr(t, c.name+" xem đơn", err, c.getStatus, c.getCode)
			_, err = e.review.Approve(ctx, c.user.ID, false, e.reqA.ID, dto.ReviewTeacherLeaveRequestDTO{})
			wantLeaveErr(t, c.name+" duyệt", err, c.getStatus, c.getCode)
			_, err = e.review.Reject(ctx, c.user.ID, false, e.reqA.ID, "không")
			wantLeaveErr(t, c.name+" từ chối", err, c.getStatus, c.getCode)
		}
	}
	if r := e.leaveRow(t, e.reqA.ID); r.Status != model.TeacherLeavePending {
		t.Fatalf("đơn bị đổi sang %s bởi vai không có quyền", r.Status)
	}
	// Giáo vụ duyệt, quản trị từ chối đơn khác: reviewed_by là người quyết định.
	out, err := e.review.Approve(ctx, e.academic.ID, false, e.reqA.ID, dto.ReviewTeacherLeaveRequestDTO{Note: "Đồng ý"})
	if err != nil || out.Status != model.TeacherLeaveApproved || out.ReviewedBy == nil || *out.ReviewedBy != e.academic.ID {
		t.Fatalf("giáo vụ duyệt: %+v err=%v", out, err)
	}
	sess2 := e.session(t, ictDateOffset(5), "08:00", "09:00", nil)
	req2 := e.request(t, e.assistant, sess2, nil)
	out, err = e.review.Reject(ctx, e.orgAdmin.ID, false, req2.ID, "Thiếu người dạy")
	if err != nil || out.Status != model.TeacherLeaveRejected || out.ReviewedBy == nil || *out.ReviewedBy != e.orgAdmin.ID {
		t.Fatalf("quản trị từ chối: %+v err=%v", out, err)
	}
	// Giáo vụ B không chạm được đơn của tổ chức A.
	_, err = e.review.Get(ctx, e.academicB.ID, false, e.reqA.ID)
	wantLeaveErr(t, "giáo vụ B xem đơn của A", err, 404, "ERR_NOT_FOUND")
}

// Lọc theo giảng viên và khoảng ngày của buổi; ngày sai dạng hoặc ngược 400.
func TestTeacherLeaveReviewOrg_LocGiangVienVaNgay(t *testing.T) {
	e := newLeaveOrgEnv(t)
	ctx := context.Background()
	sessCo := e.session(t, ictDateOffset(6), "10:00", "11:00", nil)
	reqCo := e.request(t, e.coTeacher, sessCo, nil)

	q := orgQuery(e.orgA.ID)
	q.TeacherID = &e.coTeacher.ID
	if l, err := e.review.List(ctx, e.academic.ID, false, q); err != nil || l.Total != 1 || !leaveIDs(l)[reqCo.ID] {
		t.Fatalf("lọc giảng viên = %+v err=%v", l, err)
	}
	q = orgQuery(e.orgA.ID)
	q.From, q.To = e.sessA.Date.Format("2006-01-02"), e.sessA.Date.Format("2006-01-02")
	if l, err := e.review.List(ctx, e.academic.ID, false, q); err != nil || l.Total != 1 || !leaveIDs(l)[e.reqA.ID] {
		t.Fatalf("lọc đúng ngày của buổi A = %+v err=%v", l, err)
	}
	q.From = sessCo.Date.Format("2006-01-02")
	q.To = ""
	if l, err := e.review.List(ctx, e.academic.ID, false, q); err != nil || l.Total != 1 || !leaveIDs(l)[reqCo.ID] {
		t.Fatalf("lọc từ ngày = %+v err=%v", l, err)
	}
	for _, bad := range []struct{ from, to string }{{"2026-13-01", ""}, {"", "hôm nay"}, {"2026-12-10", "2026-12-01"}} {
		q := orgQuery(e.orgA.ID)
		q.From, q.To = bad.from, bad.to
		_, err := e.review.List(ctx, e.academic.ID, false, q)
		wantLeaveErr(t, "ngày lọc "+bad.from+"/"+bad.to, err, 400, "ERR_VALIDATION")
	}
}

// Tổ chức quá hạn phí sàn: khu tổ chức vẫn XEM được đơn (fee_locked = true), duyệt/từ chối 403 PLATFORM_FEE_EXPIRED và đơn không
// đổi. Admin hệ thống không bị khoá.
func TestTeacherLeaveReviewOrg_KhoaPhiSanChiXem(t *testing.T) {
	e := newLeaveOrgEnv(t)
	ctx := WithPartnerGate(context.Background(), lockedClassGate{class: e.class.ID})

	l, err := e.review.List(ctx, e.academic.ID, false, orgQuery(e.orgA.ID))
	if err != nil || l.Total != 1 || !l.Items[0].FeeLocked {
		t.Fatalf("danh sách khi khoá phí sàn = %+v err=%v", l, err)
	}
	got, err := e.review.Get(ctx, e.academic.ID, false, e.reqA.ID)
	if err != nil || !got.FeeLocked {
		t.Fatalf("xem đơn khi khoá phí sàn: %+v err=%v", got, err)
	}
	_, err = e.review.Approve(ctx, e.academic.ID, false, e.reqA.ID, dto.ReviewTeacherLeaveRequestDTO{})
	wantLeaveErr(t, "duyệt khi khoá phí sàn", err, 403, "PLATFORM_FEE_EXPIRED")
	_, err = e.review.Reject(ctx, e.academic.ID, false, e.reqA.ID, "không")
	wantLeaveErr(t, "từ chối khi khoá phí sàn", err, 403, "PLATFORM_FEE_EXPIRED")
	if r := e.leaveRow(t, e.reqA.ID); r.Status != model.TeacherLeavePending {
		t.Fatalf("đơn bị đổi sang %s khi khoá phí sàn", r.Status)
	}
	// Kế toán (không có ORG_LEAVE_APPROVE) vẫn không thấy gì, kể cả khi khoá.
	_, err = e.review.Get(ctx, e.accountant.ID, false, e.reqA.ID)
	wantLeaveErr(t, "kế toán xem khi khoá", err, 404, "ERR_NOT_FOUND")
	// Admin: không khoá.
	if l, err := e.review.List(ctx, e.admin.ID, true, orgQuery(e.orgA.ID)); err != nil || l.Total != 1 || l.Items[0].FeeLocked {
		t.Fatalf("admin khi khoá phí sàn = %+v err=%v", l, err)
	}
}

// Người dạy thay do khu tổ chức chọn: phải là giảng viên (system role TEACHER) và thành viên active của tổ chức sở hữu lớp,
// không trùng giờ với buổi khác họ đang dạy (409 ERR_SUBSTITUTE_BUSY). Lỗi thì buổi và đơn không đổi.
func TestTeacherLeaveReviewOrg_KiemNguoiDayThay(t *testing.T) {
	e := newLeaveOrgEnv(t)
	ctx := context.Background()
	approve := func(sub uuid.UUID) error {
		_, err := e.review.Approve(ctx, e.academic.ID, false, e.reqA.ID, dto.ReviewTeacherLeaveRequestDTO{SubstituteTeacherID: strPtr(sub.String())})
		return err
	}
	// Giảng viên nhưng không thuộc tổ chức A (thuộc B): 400.
	grantDefaultOrgRole(t, e.f.db, e.newTeacher, e.orgB, repository.OrgTeacherRoleName)
	wantLeaveErr(t, "người dạy thay thuộc tổ chức khác", approve(e.newTeacher.ID), 400, ErrTeacherLeaveSubstituteCode)
	// Thành viên tổ chức A nhưng không phải giảng viên: 400.
	wantLeaveErr(t, "người dạy thay không phải giảng viên", approve(e.orgTeacher.ID), 400, ErrTeacherLeaveSubstituteCode)
	// Người xin nghỉ tự dạy thay: 400.
	wantLeaveErr(t, "người xin nghỉ tự dạy thay", approve(e.assistant.ID), 400, ErrTeacherLeaveSubstituteCode)

	// Giảng viên thuộc tổ chức A nhưng đang dạy buổi khác trùng giờ: 409 ERR_SUBSTITUTE_BUSY.
	grantDefaultOrgRole(t, e.f.db, e.substitute, e.orgA, repository.OrgTeacherRoleName)
	other := model.Class{Name: "QA leave busy", Status: "active", CreatedBy: &e.creator.ID, OrganizationID: &e.orgA.ID}
	mustCreate(t, e.f.db, &other)
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.substitute.ID, ClassID: other.ID, Role: "primary"})
	busy := model.ClassSession{ClassID: other.ID, SessionNumber: 1, Date: e.sessA.Date, StartTime: "08:30", EndTime: "09:30", Status: model.SessionScheduled}
	mustCreate(t, e.f.db, &busy)
	wantLeaveErr(t, "người dạy thay trùng giờ", approve(e.substitute.ID), 409, ErrTeacherLeaveSubstituteBusyCode)
	if sub := e.sessionSubstitute(t, e.sessA.ID); sub != nil {
		t.Fatalf("buổi bị gán %v khi lỗi", sub)
	}
	if r := e.leaveRow(t, e.reqA.ID); r.Status != model.TeacherLeavePending {
		t.Fatalf("đơn bị đổi sang %s khi lỗi", r.Status)
	}

	// Buổi trùng giờ bị huỷ: hết bận, duyệt được và buổi giao cho người dạy thay.
	e.f.db.Model(&model.ClassSession{}).Where("id = ?", busy.ID).Update("status", model.SessionCancelled)
	if err := approve(e.substitute.ID); err != nil {
		t.Fatalf("duyệt với người dạy thay hợp lệ: %v", err)
	}
	if sub := e.sessionSubstitute(t, e.sessA.ID); sub == nil || *sub != e.substitute.ID {
		t.Fatalf("buổi giao cho %v, muốn %s", sub, e.substitute.ID)
	}
}

// Ô chọn người dạy thay: chỉ giảng viên thuộc tổ chức của lớp (không có người xin nghỉ, người ngoài tổ chức, thành viên không
// phải giảng viên), busy = trùng giờ với buổi trong đơn. Chỉ người quyết định được đơn mới gọi được.
func TestTeacherLeaveReviewOrg_UngVienDayThay(t *testing.T) {
	e := newLeaveOrgEnv(t)
	ctx := context.Background()
	e.review.candidates = repository.NewTeacherRepository(e.f.db)
	grantDefaultOrgRole(t, e.f.db, e.substitute, e.orgA, repository.OrgTeacherRoleName)
	grantDefaultOrgRole(t, e.f.db, e.assistant, e.orgA, repository.OrgTeacherRoleName)
	grantDefaultOrgRole(t, e.f.db, e.newTeacher, e.orgB, repository.OrgTeacherRoleName)
	busyClass := model.Class{Name: "QA leave busy cand", Status: "active", CreatedBy: &e.creator.ID, OrganizationID: &e.orgA.ID}
	mustCreate(t, e.f.db, &busyClass)
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.substitute.ID, ClassID: busyClass.ID, Role: "primary"})
	mustCreate(t, e.f.db, &model.ClassSession{ClassID: busyClass.ID, SessionNumber: 1, Date: e.sessA.Date, StartTime: "08:00", EndTime: "08:45", Status: model.SessionScheduled})

	got, err := e.review.SubstituteCandidates(ctx, e.academic.ID, false, e.reqA.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	byID := map[uuid.UUID]dto.LeaveSubstituteCandidateDTO{}
	for _, c := range got {
		byID[c.ID] = c
	}
	if c, ok := byID[e.substitute.ID]; !ok || !c.Busy {
		t.Fatalf("giảng viên tổ chức A trùng giờ: %+v có=%v, muốn có và busy", c, ok)
	}
	for name, u := range map[string]model.User{"người xin nghỉ": e.assistant, "giảng viên tổ chức B": e.newTeacher, "thành viên không phải giảng viên": e.orgTeacher} {
		if _, ok := byID[u.ID]; ok {
			t.Errorf("%s có trong ô chọn", name)
		}
	}
	_, err = e.review.SubstituteCandidates(ctx, e.accountant.ID, false, e.reqA.ID, "")
	wantLeaveErr(t, "kế toán xem ứng viên", err, 404, "ERR_NOT_FOUND")
	_, err = e.review.SubstituteCandidates(WithPartnerGate(ctx, lockedClassGate{class: e.class.ID}), e.academic.ID, false, e.reqA.ID, "")
	wantLeaveErr(t, "ứng viên khi khoá phí sàn", err, 403, "PLATFORM_FEE_EXPIRED")
}
