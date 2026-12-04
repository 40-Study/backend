package service

// GD0 B0b (Postgres thật): rò rỉ chéo tổ chức và phân vai trên các luồng đã chuyển sang org_access.go — lớp, bài tập (trang quản
// lý + danh sách theo lớp), duyệt nghỉ giảng viên, học viên / cảnh báo. PermissionChecker thật, vai tạo bằng quyền thật:
// chủ tổ chức A (đủ quyền ở A) trên tài nguyên của B luôn 404 / danh sách sạch; giáo vụ B làm được; kế toán B không thấy;
// vai chỉ xem lớp B đọc được mà không ghi được (can_write = false).

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/data"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Quyền của vai mặc định (khớp repository.defaultOrgRoles; ORG_OWNER có đủ quyền tổ chức).
var (
	crossOrgAcademicPerms = []string{
		"ORG_DASHBOARD_VIEW", "ORG_CATEGORIES_MANAGE", "COURSES_APPROVE_OWN_ORG", "ORG_COURSES_VIEW", "ORG_COURSES_MANAGE",
		"ORG_CLASSES_VIEW", "ORG_CLASSES_MANAGE", "ORG_ASSIGNMENTS_MANAGE", "ORG_SCHEDULE_MANAGE", "ORG_BRANCHES_MANAGE",
		"ORG_STUDENTS_VIEW", "ORG_STUDENTS_MANAGE", "TRACKING_VIEW_ORG_STUDENTS", "ORG_STUDENT_ALERTS_MANAGE",
		"ORG_LEAVE_APPROVE", "ORG_TIMESHEETS_VIEW", "ORG_STAFF_VIEW",
	}
	crossOrgAccountantPerms = []string{
		"ORG_DASHBOARD_VIEW", "ORG_FINANCE_VIEW", "ORG_PLATFORM_FEE_MANAGE", "REPORTS_VIEW_ORG", "ORG_STAFF_VIEW",
		"ORG_CONTRACTS_VIEW", "ORG_TIMESHEETS_VIEW",
	}
)

// orgPermFx: tạo tổ chức / vai có quyền thật trên một db bất kỳ, kèm PermissionChecker thật.
type orgPermFx struct {
	t       *testing.T
	db      *gorm.DB
	checker *middleware.PermissionChecker
}

func newOrgPermFx(t *testing.T, db *gorm.DB) *orgPermFx {
	t.Helper()
	return &orgPermFx{t: t, db: db, checker: middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(db),
		repository.NewSystemRoleRepository(db), repository.NewUserOrganizationRoleRepository(db), repository.NewRoleRepository(db))}
}

func (f *orgPermFx) org(name string) model.Organization {
	f.t.Helper()
	o := model.Organization{Name: name + " " + uuid.NewString()[:8], Status: model.OrganizationStatusActive}
	mustCreate(f.t, f.db, &o)
	return o
}

// grantRole: user giữ vai name (active) của tổ chức org mang perms.
func (f *orgPermFx) grantRole(u model.User, org model.Organization, name string, perms ...string) {
	f.t.Helper()
	r := model.Role{Name: name, OrganizationID: &org.ID, Status: model.RoleStatusActive}
	mustCreate(f.t, f.db, &r)
	for _, p := range perms {
		perm := model.Permission{Name: p}
		if err := f.db.Where("name = ?", p).FirstOrCreate(&perm).Error; err != nil {
			f.t.Fatalf("quyền %s: %v", p, err)
		}
		mustCreate(f.t, f.db, &model.RolePermission{RoleID: r.ID, PermissionID: perm.ID})
	}
	mustCreate(f.t, f.db, &model.UserOrganizationRole{UserID: u.ID, RoleID: r.ID, OrganizationID: org.ID, Status: model.UserOrgRoleStatusActive})
}

func (f *orgPermFx) owner(u model.User, org model.Organization) {
	f.grantRole(u, org, repository.OrgOwnerRoleName, data.OrgPermissionNames()...)
}

func TestOrgAccess_CheoToChuc_LopVaBaiTap_Postgres(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	fx := newOrgPermFx(t, e.f.db)
	orgA, orgB := fx.org("B0b A"), fx.org("B0b B")
	ownerA, academicB, accountantB, viewB := e.f.user("owner-a"), e.f.user("academic-b"), e.f.user("accountant-b"), e.f.user("view-b")
	fx.owner(ownerA, orgA)
	fx.grantRole(academicB, orgB, repository.OrgAcademicRoleName, crossOrgAcademicPerms...)
	fx.grantRole(accountantB, orgB, repository.OrgAccountantRoleName, crossOrgAccountantPerms...)
	fx.grantRole(viewB, orgB, "XEM_LOP", "ORG_CLASSES_VIEW")
	e.f.db.Model(&model.Class{}).Where("id = ?", e.class.ID).Update("organization_id", orgB.ID)
	classRepo, courseRepo := repository.NewClassRepository(e.f.db), repository.NewCourseRepository(e.f.db)
	e.assignments.SetOrgAccess(NewClassOrgAccess(classRepo, courseRepo, fx.checker))
	classes := NewClassService(classRepo, courseRepo, s4TeacherRepo{}, r5StudentRepo{StudentRepositoryInterface: repository.NewStudentRepository(e.f.db)}, nil)
	classes.WithAuthorizer(fx.checker)

	a := e.assignment(t, model.Assignment{Title: "B0b", IsPublished: true, EndTime: tptr(time.Now().Add(48 * time.Hour))})

	t.Run("lớp", func(t *testing.T) {
		for _, tc := range []struct {
			name              string
			user              model.User
			visible, canWrite bool
		}{
			{"chủ tổ chức A trên lớp B", ownerA, false, false},
			{"kế toán B", accountantB, false, false},
			{"chỉ xem lớp B", viewB, true, false},
			{"giáo vụ B", academicB, true, true},
		} {
			got, err := classes.GetClassByID(ctx, e.class.ID, tc.user.ID, false)
			if !tc.visible {
				if !errors.Is(err, ErrClassNotFound) {
					t.Errorf("%s: GET lớp err=%v, muốn ErrClassNotFound", tc.name, err)
				}
				continue
			}
			if err != nil || got.CanManage != tc.canWrite || got.CanAssignTeachers != tc.canWrite {
				t.Errorf("%s: GET lớp %+v err=%v, muốn can_manage=%v", tc.name, got, err, tc.canWrite)
			}
		}
		if list, err := classes.GetAllClasses(ctx, ownerA.ID, false, 1, 50, "", ""); err != nil {
			t.Fatal(err)
		} else {
			for _, c := range list.Classes {
				if c.ID == e.class.ID {
					t.Error("chủ tổ chức A thấy lớp của B trong danh sách lớp")
				}
			}
		}
		active := "active"
		if _, err := classes.UpdateClass(ctx, e.class.ID, viewB.ID, false, dto.UpdateClassDTO{Status: &active}); err == nil {
			t.Error("vai chỉ xem sửa được lớp")
		}
	})

	t.Run("bài tập", func(t *testing.T) {
		if _, err := e.assignments.GetByClass(ctx, ownerA.ID, false, e.class.ID, 1, 20); !errors.Is(err, ErrClassNotFound) {
			t.Errorf("chủ tổ chức A liệt kê bài lớp B: err=%v, muốn ErrClassNotFound", err)
		}
		if _, err := e.assignments.GetByClass(ctx, accountantB.ID, false, e.class.ID, 1, 20); !errors.Is(err, ErrClassNotFound) {
			t.Errorf("kế toán B liệt kê bài lớp B: err=%v, muốn ErrClassNotFound", err)
		}
		if _, err := e.assignments.GetByClass(ctx, viewB.ID, false, e.class.ID, 1, 20); err != nil {
			t.Errorf("vai chỉ xem lớp B liệt kê bài: %v", err)
		}

		for _, tc := range []struct {
			name     string
			user     model.User
			read     bool
			canWrite bool
		}{
			{"chủ tổ chức A", ownerA, false, false},
			{"kế toán B", accountantB, false, false},
			{"chỉ xem lớp B", viewB, true, false},
			{"giáo vụ B", academicB, true, true},
		} {
			stats, err := e.svc.Stats(ctx, a.ID, tc.user.ID, false)
			if !tc.read {
				if !errors.Is(err, errManageAssignmentNotFound) {
					t.Errorf("%s: Stats err=%v, muốn 404", tc.name, err)
				}
			} else if err != nil || stats.Assignment.CanWrite != tc.canWrite {
				t.Errorf("%s: Stats %+v err=%v, muốn can_write=%v", tc.name, stats, err, tc.canWrite)
			}
			err = e.svc.AuthorizeEdit(ctx, a.ID, tc.user.ID, false)
			switch {
			case tc.canWrite && err != nil:
				t.Errorf("%s: AuthorizeEdit err=%v", tc.name, err)
			case !tc.canWrite && tc.read && !errors.Is(err, errManageAssignmentDenied):
				t.Errorf("%s: AuthorizeEdit err=%v, muốn 403", tc.name, err)
			case !tc.read && !errors.Is(err, errManageAssignmentNotFound):
				t.Errorf("%s: AuthorizeEdit err=%v, muốn 404", tc.name, err)
			}
		}

		// scope=org: theo quyền ở tổ chức đang chọn; can_write từng dòng khớp authorizeWrite.
		if _, err := e.svc.ResolveOrgScope(ctx, ownerA.ID, &orgB.ID); !errors.Is(err, errOrgScopeDenied) {
			t.Errorf("chủ A chọn scope tổ chức B: err=%v", err)
		}
		if _, err := e.svc.ResolveOrgScope(ctx, accountantB.ID, &orgB.ID); !errors.Is(err, errOrgScopeDenied) {
			t.Errorf("kế toán B scope=org: err=%v", err)
		}
		scopeA, err := e.svc.ResolveOrgScope(ctx, ownerA.ID, &orgA.ID)
		if err != nil || !scopeA.CanWrite {
			t.Fatalf("chủ A scope tổ chức A: %+v err=%v", scopeA, err)
		}
		if list, err := e.svc.ListAssignments(ctx, ownerA.ID, TeacherAssignmentQuery{Scope: scopeA}); err != nil || list.Total != 0 {
			t.Errorf("danh sách tổ chức A không được chứa bài của B: %+v err=%v", list, err)
		}
		for _, tc := range []struct {
			name     string
			user     model.User
			canWrite bool
		}{{"chỉ xem lớp B", viewB, false}, {"giáo vụ B", academicB, true}} {
			scope, err := e.svc.ResolveOrgScope(ctx, tc.user.ID, &orgB.ID)
			if err != nil || scope.CanWrite != tc.canWrite {
				t.Fatalf("%s scope=org: %+v err=%v", tc.name, scope, err)
			}
			list, err := e.svc.ListAssignments(ctx, tc.user.ID, TeacherAssignmentQuery{Scope: scope})
			if err != nil || list.Total != 1 || list.Items[0].ID != a.ID || list.Items[0].CanWrite != tc.canWrite {
				t.Errorf("%s danh sách scope=org: %+v err=%v, muốn 1 bài can_write=%v", tc.name, list, err, tc.canWrite)
			}
		}
		// Giảng viên quản lý bài vẫn can_write = true trong phạm vi tổ chức dù vai tổ chức chỉ xem.
		fx.grantRole(e.owner, orgB, "XEM_LOP_GV", "ORG_CLASSES_VIEW")
		scope, err := e.svc.ResolveOrgScope(ctx, e.owner.ID, &orgB.ID)
		if err != nil || scope.CanWrite {
			t.Fatalf("giảng viên scope=org: %+v err=%v", scope, err)
		}
		if list, err := e.svc.ListAssignments(ctx, e.owner.ID, TeacherAssignmentQuery{Scope: scope}); err != nil || list.Total != 1 || !list.Items[0].CanWrite {
			t.Errorf("giảng viên quản lý bài trong scope=org: %+v err=%v, muốn can_write=true", list, err)
		}
		// Giáo vụ B ghi được thật (đóng bài).
		if _, err := e.svc.Close(ctx, a.ID, academicB.ID, false); err != nil {
			t.Errorf("giáo vụ B đóng bài: %v", err)
		}
	})
}

func TestOrgAccess_CheoToChuc_DuyetNghi_Postgres(t *testing.T) {
	base := newTeacherScheduleEnv(t)
	ctx := context.Background()
	fx := newOrgPermFx(t, base.f.db)
	orgA, orgB := fx.org("B0b leave A"), fx.org("B0b leave B")
	base.f.db.Model(&model.Class{}).Where("id = ?", base.class.ID).Update("organization_id", orgB.ID)
	ownerA, academicB, accountantB, viewB := base.f.user("owner-a"), base.f.user("academic-b"), base.f.user("accountant-b"), base.f.user("view-b")
	fx.owner(ownerA, orgA)
	fx.grantRole(academicB, orgB, repository.OrgAcademicRoleName, crossOrgAcademicPerms...)
	fx.grantRole(accountantB, orgB, repository.OrgAccountantRoleName, crossOrgAccountantPerms...)
	fx.grantRole(viewB, orgB, "XEM_LOP", "ORG_CLASSES_VIEW", "ORG_CLASSES_MANAGE")

	e := &leaveReviewEnv{teacherScheduleEnv: base, notifier: &leaveNotifierSpy{}}
	e.leave = newLeaveService(base)
	teachers := leaveTeacherSet{e.coTeacher.ID: true, e.assistant.ID: true, e.substitute.ID: true, e.newTeacher.ID: true}
	grantLeaveTeachers(t, e.f.db, e.coTeacher, e.assistant, e.substitute, e.newTeacher)
	e.review = NewTeacherLeaveReviewService(repository.NewTeacherLeaveRequestRepository(e.f.db), repository.NewClassRepository(e.f.db),
		repository.NewCourseRepository(e.f.db), teachers, fx.checker, e.notifier)
	sess := e.session(t, ictDateOffset(2), "08:00", "09:00", nil)
	created := e.request(t, e.assistant, sess, nil)

	// Không có ORG_LEAVE_APPROVE ở B (kể cả quản lý lớp B): 404, danh sách rỗng.
	for _, u := range []struct {
		name string
		user model.User
	}{{"chủ tổ chức A", ownerA}, {"kế toán B", accountantB}, {"quản lý lớp B không duyệt nghỉ", viewB}} {
		_, err := e.review.Get(ctx, u.user.ID, false, created.ID)
		wantLeaveErr(t, u.name+" xem đơn", err, 404, "ERR_NOT_FOUND")
		_, err = e.review.Reject(ctx, u.user.ID, false, created.ID, "Không có người dạy thay")
		wantLeaveErr(t, u.name+" từ chối đơn", err, 404, "ERR_NOT_FOUND")
		if l, err := e.review.listBy(ctx, u.user.ID, false, nil, "", 1, 20); err != nil || l.Total != 0 {
			t.Errorf("%s: danh sách %+v err=%v, muốn rỗng", u.name, l, err)
		}
	}
	// Giáo vụ B: thấy và quyết định được.
	if l, err := e.review.listBy(ctx, academicB.ID, false, nil, "pending", 1, 20); err != nil || l.Total != 1 || l.Items[0].ID != created.ID {
		t.Fatalf("giáo vụ B danh sách: %+v err=%v", l, err)
	}
	if out, err := e.review.Reject(ctx, academicB.ID, false, created.ID, "Không có người dạy thay"); err != nil || out.Status != "rejected" {
		t.Fatalf("giáo vụ B từ chối: %+v err=%v", out, err)
	}
}

func TestOrgAccess_CheoToChuc_HocVienCanhBao_Postgres(t *testing.T) {
	f := newInsightFx(t)
	ctx := context.Background()
	fx := newOrgPermFx(t, f.db)
	orgA, orgB := fx.org("B0b insight A"), fx.org("B0b insight B")
	f.must(f.db.Model(&model.Class{}).Where("id = ?", f.class.ID).Update("organization_id", orgB.ID).Error)
	st := f.student(f.class)
	ownerA, academicB, accountantB, viewB := f.user("own-a"), f.user("aca-b"), f.user("acc-b"), f.user("view-b")
	fx.owner(ownerA, orgA)
	fx.grantRole(academicB, orgB, repository.OrgAcademicRoleName, crossOrgAcademicPerms...)
	fx.grantRole(accountantB, orgB, repository.OrgAccountantRoleName, crossOrgAccountantPerms...)
	fx.grantRole(viewB, orgB, "XEM_HOC_VIEN", "ORG_STUDENTS_VIEW")
	f.svc.authz = fx.checker
	five := 5

	for _, u := range []struct {
		name string
		user model.User
	}{{"chủ tổ chức A", ownerA}, {"kế toán B", accountantB}} {
		if list, err := f.svc.ListStudents(ctx, u.user.ID, StudentInsightFilter{}); err != nil || list.Total != 0 {
			t.Errorf("%s: danh sách học viên %+v err=%v, muốn rỗng", u.name, list, err)
		}
		_, err := f.svc.GetStudentProfile(ctx, u.user.ID, st.ID, nil)
		wantKnown(t, err, 404, "ERR_NOT_FOUND")
		_, err = f.svc.GetClassThresholds(ctx, u.user.ID, f.class.ID)
		wantKnown(t, err, 404, "ERR_NOT_FOUND")
		_, err = f.svc.PutClassThresholds(ctx, u.user.ID, f.class.ID, dto.AlertThresholdValuesDTO{InactiveDays: &five})
		wantKnown(t, err, 404, "ERR_NOT_FOUND")
	}

	// Chỉ ORG_STUDENTS_VIEW: đọc được, không ghi ngưỡng / cảnh báo.
	if list, err := f.svc.ListStudents(ctx, viewB.ID, StudentInsightFilter{}); err != nil || list.Total != 1 || list.Items[0].Student.ID != st.ID {
		t.Fatalf("vai xem học viên B: %+v err=%v", list, err)
	}
	if _, err := f.svc.GetClassThresholds(ctx, viewB.ID, f.class.ID); err != nil {
		t.Errorf("vai xem học viên B đọc ngưỡng: %v", err)
	}
	_, err := f.svc.PutClassThresholds(ctx, viewB.ID, f.class.ID, dto.AlertThresholdValuesDTO{InactiveDays: &five})
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	_, err = f.svc.RecomputeClassAlerts(ctx, viewB.ID, f.class.ID)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")

	// Giáo vụ B: ghi được.
	if _, err := f.svc.PutClassThresholds(ctx, academicB.ID, f.class.ID, dto.AlertThresholdValuesDTO{InactiveDays: &five}); err != nil {
		t.Fatalf("giáo vụ B ghi ngưỡng: %v", err)
	}
	if _, err := f.svc.RecomputeClassAlerts(ctx, academicB.ID, f.class.ID); err != nil {
		t.Fatalf("giáo vụ B tính lại: %v", err)
	}
	a := f.openAlert(st, model.StudentAlertSignalNoParent)
	if a == nil {
		t.Fatal("thiếu cảnh báo no_parent")
	}
	_, err = f.svc.DismissAlert(ctx, viewB.ID, a.ID, nil)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	_, err = f.svc.DismissAlert(ctx, ownerA.ID, a.ID, nil)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	if out, err := f.svc.DismissAlert(ctx, academicB.ID, a.ID, nil); err != nil || out.Status != model.StudentAlertDismissed {
		t.Fatalf("giáo vụ B bỏ qua cảnh báo: %+v err=%v", out, err)
	}
}
