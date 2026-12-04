package service

// GD0 B0b, sau review (Postgres thật, PermissionChecker thật, vai tạo bằng quyền thật):
//   - Khoá phí sàn CHỈ ĐỌC với vai tổ chức (quyết định 04/12): ORG_ADMIN đọc lớp / buổi / điểm danh / bài tập / thống kê /
//     scope=org / học viên / ngưỡng được; ghi trả 403 PLATFORM_FEE_EXPIRED. Giảng viên lớp vẫn bị khoá cả đọc như B0e.
//   - Tạo lớp trong tổ chức: ORG_CLASSES_MANAGE hoặc vai ORG_TEACHER; kế toán / học viên / vai không quyền bị từ chối.
//   - Cho 0 điểm qua trang quản lý bài tập: ORG_ASSIGNMENTS_MANAGE đủ (can_write khớp quyền ghi thật).
//   - Nội dung bài học của lớp: ORG_CLASSES_MANAGE gán / đổi lịch được (trước authz nil).
//   - Xem đơn vắng (GetForTeacher): quyền đọc lịch của tổ chức như danh sách.
//   - PUT ngưỡng mặc định: chỉ xem học viên của tổ chức thì không; ORG_STUDENT_ALERTS_MANAGE thì được.
//   - Trợ giảng đồng thời có ORG_SCHEDULE_MANAGE ghi được điểm danh.
//
// Đưa khoá phí sàn trở lại nhánh đọc (orgReadsClass / classReadAccessAsAdmin / authorizeRead / ResolveOrgScope / CanView /
// classTeachingAccess / managedClassIDs) thì ca "chỉ đọc" ĐỎ; bỏ khoá khỏi nhánh ghi thì ca "ghi" ĐỎ; quay về
// ActiveOrgMemberExists khi tạo lớp thì ca kế toán ĐỎ.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/data"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestOrgAccess_KhoaPhiSan_VaiToChucChiDoc_Postgres(t *testing.T) {
	e := newManageEnv(t)
	bg := context.Background()
	fx := newOrgPermFx(t, e.f.db)
	orgA := fx.org("B0b khoá")
	admin, viewer := e.f.user("org-admin"), e.f.user("org-viewer")
	fx.grantRole(admin, orgA, repository.OrgAdminRoleName, data.OrgPermissionNames()...)
	fx.grantRole(viewer, orgA, "XEM_LOP", "ORG_CLASSES_VIEW")
	e.f.db.Model(&model.Class{}).Where("id = ?", e.class.ID).Update("organization_id", orgA.ID)
	classRepo, courseRepo := repository.NewClassRepository(e.f.db), repository.NewCourseRepository(e.f.db)
	e.assignments.SetOrgAccess(NewClassOrgAccess(classRepo, courseRepo, fx.checker))
	classes := NewClassService(classRepo, courseRepo, s4TeacherRepo{}, r5StudentRepo{StudentRepositoryInterface: repository.NewStudentRepository(e.f.db)}, nil)
	classes.WithAuthorizer(fx.checker)
	sched := NewScheduleService(repository.NewScheduleRepository(e.f.db), classRepo, courseRepo, nil, nil).WithAuthorizer(fx.checker)

	a := e.assignment(t, model.Assignment{Title: "Khoá", IsPublished: true, EndTime: tptr(time.Now().Add(48 * time.Hour))})
	y, m, d := time.Now().In(sessionDayZone).Date()
	session := model.ClassSession{ClassID: e.class.ID, SessionNumber: 1, Date: time.Date(y, m, d, 0, 0, 0, 0, time.UTC),
		StartTime: "00:00", EndTime: "23:59", Status: model.SessionScheduled}
	mustCreate(t, e.f.db, &session)
	mark := dto.MarkAttendanceDTO{StudentID: e.s1.ID.String(), Status: string(model.AttendancePresent)}

	ctx := WithPartnerGate(bg, manageLockGate{db: e.f.db, classes: map[uuid.UUID]bool{e.class.ID: true}, orgs: map[uuid.UUID]bool{orgA.ID: true}})

	t.Run("ORG_ADMIN đọc được (chỉ đọc)", func(t *testing.T) {
		if got, err := classes.GetClassByID(ctx, e.class.ID, admin.ID, false); err != nil || got.CanManage {
			t.Errorf("chi tiết lớp: %+v err=%v, muốn xem được, can_manage=false", got, err)
		}
		if _, err := classes.GetClassByID(ctx, e.class.ID, viewer.ID, false); err != nil {
			t.Errorf("chi tiết lớp (chỉ ORG_CLASSES_VIEW): %v", err)
		}
		if _, err := sched.GetSessionsByClass(ctx, e.class.ID, admin.ID, false, 1, 20, repository.SessionListOptions{}); err != nil {
			t.Errorf("danh sách buổi: %v", err)
		}
		if _, err := sched.GetSessionAttendances(ctx, session.ID, admin.ID, false); err != nil {
			t.Errorf("xem điểm danh: %v", err)
		}
		if _, err := e.assignments.GetByClass(ctx, admin.ID, false, e.class.ID, 1, 20); err != nil {
			t.Errorf("bài tập theo lớp: %v", err)
		}
		if ok, err := e.assignments.CanView(ctx, a.ID, admin.ID, false); err != nil || !ok {
			t.Errorf("xem bài: %v %v", ok, err)
		}
		if _, err := e.svc.Reminders(ctx, a.ID, admin.ID, false); err != nil {
			t.Errorf("lịch sử nhắc (authorizeRead): %v", err)
		}
		if st, err := e.svc.Stats(ctx, a.ID, admin.ID, false); err != nil || st.Assignment.CanWrite {
			t.Errorf("thống kê: %+v err=%v, muốn đọc được, can_write=false", st, err)
		}
		sc, err := e.svc.ResolveOrgScope(ctx, admin.ID, &orgA.ID)
		if err != nil || sc.OrgID == nil || sc.CanWrite {
			t.Fatalf("scope=org: %+v err=%v, muốn chỉ đọc", sc, err)
		}
		if list, err := e.svc.ListAssignments(ctx, admin.ID, TeacherAssignmentQuery{Scope: sc}); err != nil || list.Total != 1 {
			t.Errorf("danh sách scope=org: %+v err=%v", list, err)
		}
	})

	t.Run("ORG_ADMIN ghi: PLATFORM_FEE_EXPIRED", func(t *testing.T) {
		active := "active"
		for name, call := range map[string]func() error{
			"sửa lớp": func() error {
				_, err := classes.UpdateClass(ctx, e.class.ID, admin.ID, false, dto.UpdateClassDTO{Status: &active})
				return err
			},
			"điểm danh": func() error { _, err := sched.MarkAttendance(ctx, session.ID, mark, admin.ID, false); return err },
			"đóng bài":  func() error { _, err := e.svc.Close(ctx, a.ID, admin.ID, false); return err },
			"nhắc nộp": func() error {
				_, err := e.svc.Remind(ctx, a.ID, admin.ID, false, dto.RemindAssignmentDTO{})
				return err
			},
		} {
			if err := call(); !errors.Is(err, ErrPartnerFeeExpiredManage) {
				t.Errorf("%s: err=%v, muốn PLATFORM_FEE_EXPIRED", name, err)
			}
		}
	})

	t.Run("giảng viên lớp vẫn bị khoá cả đọc", func(t *testing.T) {
		if _, err := sched.GetSessionAttendances(ctx, session.ID, e.owner.ID, false); !errors.Is(err, ErrPartnerFeeExpiredManage) {
			t.Errorf("giảng viên xem điểm danh: err=%v, muốn PLATFORM_FEE_EXPIRED", err)
		}
		if _, err := e.assignments.GetByClass(ctx, e.owner.ID, false, e.class.ID, 1, 20); !errors.Is(err, ErrPartnerLocked) {
			t.Errorf("giảng viên liệt kê bài: err=%v, muốn khoá", err)
		}
		if _, err := classes.GetClassByID(ctx, e.class.ID, e.owner.ID, false); err == nil {
			t.Error("giảng viên xem chi tiết lớp khoá được")
		}
	})

	t.Run("đối chứng hết khoá: ORG_ADMIN ghi được", func(t *testing.T) {
		open := WithPartnerGate(bg, manageLockGate{db: e.f.db})
		if _, err := e.svc.Remind(open, a.ID, admin.ID, false, dto.RemindAssignmentDTO{}); err != nil {
			t.Fatalf("nhắc nộp khi hết khoá: %v", err)
		}
		if sc, err := e.svc.ResolveOrgScope(open, admin.ID, &orgA.ID); err != nil || !sc.CanWrite {
			t.Fatalf("scope=org khi hết khoá: %+v err=%v, muốn can_write", sc, err)
		}
	})
}

func TestOrgAccess_KhoaPhiSan_HocVienCanhBaoChiDoc_Postgres(t *testing.T) {
	f := newInsightFx(t)
	fx := newOrgPermFx(t, f.db)
	org := fx.org("B0b insight khoá")
	f.must(f.db.Model(&model.Class{}).Where("id = ?", f.class.ID).Update("organization_id", org.ID).Error)
	st := f.student(f.class)
	admin := f.user("org-admin-i")
	fx.grantRole(admin, org, repository.OrgAdminRoleName, data.OrgPermissionNames()...)
	f.svc.authz = fx.checker
	ctx := WithPartnerGate(context.Background(), lockedClassGate{class: f.class.ID})
	five := 5

	if l, err := f.svc.ListStudents(ctx, admin.ID, StudentInsightFilter{}); err != nil || l.Total != 1 || l.Items[0].Student.ID != st.ID {
		t.Fatalf("ORG_ADMIN danh sách học viên lớp khoá: %+v err=%v, muốn thấy (chỉ đọc)", l, err)
	}
	if _, err := f.svc.GetClassThresholds(ctx, admin.ID, f.class.ID); err != nil {
		t.Errorf("ORG_ADMIN đọc ngưỡng lớp khoá: %v", err)
	}
	if _, err := f.svc.GetStudentProfile(ctx, admin.ID, st.ID, nil); err != nil {
		t.Errorf("ORG_ADMIN xem hồ sơ học viên lớp khoá: %v", err)
	}
	_, err := f.svc.PutClassThresholds(ctx, admin.ID, f.class.ID, dto.AlertThresholdValuesDTO{InactiveDays: &five})
	wantKnown(t, err, 403, "PLATFORM_FEE_EXPIRED")
	_, err = f.svc.RecomputeClassAlerts(ctx, admin.ID, f.class.ID)
	wantKnown(t, err, 403, "PLATFORM_FEE_EXPIRED")
	// Giảng viên lớp: vẫn khoá như B0e.
	_, err = f.svc.GetClassThresholds(ctx, f.teacher.ID, f.class.ID)
	wantKnown(t, err, 403, "PLATFORM_FEE_EXPIRED")
	if l, err := f.svc.ListStudents(ctx, f.teacher.ID, StudentInsightFilter{}); err != nil || l.Total != 0 {
		t.Errorf("giảng viên: lớp khoá không hiện trong danh sách: %+v %v", l, err)
	}
}

func TestOrgAccess_TaoLopTrongToChuc_Postgres(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	fx := newOrgPermFx(t, e.f.db)
	org := fx.org("B0b tạo lớp")
	academic, orgTeacher, accountant, orgStudent, empty, sysTeacherOnly := e.f.user("c-aca"), e.f.user("c-tea"), e.f.user("c-acc"),
		e.f.user("c-stu"), e.f.user("c-none"), e.f.user("c-sys")
	fx.grantRole(academic, org, repository.OrgAcademicRoleName, crossOrgAcademicPerms...)
	fx.grantRole(orgTeacher, org, repository.OrgTeacherRoleName, "ORG_DASHBOARD_VIEW")
	fx.grantRole(accountant, org, repository.OrgAccountantRoleName, crossOrgAccountantPerms...)
	fx.grantRole(orgStudent, org, repository.OrgStudentRoleName)
	fx.grantRole(empty, org, "KHONG_QUYEN")
	teachers := map[uuid.UUID]bool{}
	for _, u := range []model.User{academic, orgTeacher, accountant, orgStudent, empty, sysTeacherOnly} {
		teachers[u.ID] = true // đều có system TEACHER: chỉ quyền tổ chức quyết định
	}
	classRepo, courseRepo := repository.NewClassRepository(e.f.db), repository.NewCourseRepository(e.f.db)
	classes := NewClassService(classRepo, courseRepo, s4TeacherRepo{teachers: teachers}, r5StudentRepo{StudentRepositoryInterface: repository.NewStudentRepository(e.f.db)}, nil)
	classes.WithAuthorizer(fx.checker)

	for _, tc := range []struct {
		name string
		user model.User
		ok   bool
	}{
		{"giáo vụ (ORG_CLASSES_MANAGE)", academic, true},
		{"ORG_TEACHER", orgTeacher, true},
		{"kế toán", accountant, false},
		{"ORG_STUDENT", orgStudent, false},
		{"vai không quyền", empty, false},
		{"system TEACHER không có vai tổ chức", sysTeacherOnly, false},
	} {
		_, err := classes.CreateClass(ctx, tc.user.ID, false, dto.CreateClassDTO{Name: "Lớp " + tc.name, OrganizationID: &org.ID})
		if tc.ok && err != nil {
			t.Errorf("%s tạo lớp: %v", tc.name, err)
		}
		if !tc.ok && !errors.Is(err, ErrNotOrgMember) {
			t.Errorf("%s tạo lớp: err=%v, muốn ErrNotOrgMember", tc.name, err)
		}
	}
	// Tổ chức không hoạt động: kể cả ORG_TEACHER cũng không.
	e.f.db.Model(&model.Organization{}).Where("id = ?", org.ID).Update("status", "inactive")
	if _, err := classes.CreateClass(ctx, orgTeacher.ID, false, dto.CreateClassDTO{Name: "Lớp x", OrganizationID: &org.ID}); !errors.Is(err, ErrNotOrgMember) {
		t.Errorf("ORG_TEACHER tạo lớp vào tổ chức không hoạt động: err=%v", err)
	}
}

func TestOrgAccess_ChoDiemKhongVaNoiDungLop_Postgres(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	fx := newOrgPermFx(t, e.f.db)
	org := fx.org("B0b điểm 0")
	assignOnly, classManager := e.f.user("z-asg"), e.f.user("z-cls")
	fx.grantRole(assignOnly, org, "QUAN_LY_BAI", "ORG_ASSIGNMENTS_MANAGE")
	fx.grantRole(classManager, org, "QUAN_LY_LOP", "ORG_CLASSES_MANAGE")
	e.f.db.Model(&model.Class{}).Where("id = ?", e.class.ID).Update("organization_id", org.ID)
	classRepo, courseRepo := repository.NewClassRepository(e.f.db), repository.NewCourseRepository(e.f.db)
	e.assignments.SetOrgAccess(NewClassOrgAccess(classRepo, courseRepo, fx.checker))
	e.grades.authz = fx.checker

	a := e.assignment(t, model.Assignment{Title: "Quá hạn", IsPublished: true, EndTime: tptr(time.Now().Add(-48 * time.Hour))})
	if st, err := e.svc.Stats(ctx, a.ID, assignOnly.ID, false); err != nil || !st.Assignment.CanWrite {
		t.Fatalf("ORG_ASSIGNMENTS_MANAGE: stats %+v err=%v, muốn can_write", st, err)
	}
	res, err := e.svc.ZeroGrades(ctx, a.ID, assignOnly.ID, false, dto.ZeroGradesDTO{})
	if err != nil || len(res.Affected) == 0 {
		t.Fatalf("ORG_ASSIGNMENTS_MANAGE cho 0 điểm: %+v err=%v", res, err)
	}
	// Sổ điểm khác vẫn đòi ORG_CLASSES_MANAGE.
	if err := e.grades.requireClassGrader(ctx, e.class.ID, assignOnly.ID); err == nil {
		t.Error("chỉ ORG_ASSIGNMENTS_MANAGE mà chấm được sổ điểm lớp")
	}

	lc := NewClassLessonContentService(repository.NewClassLessonContentRepository(e.f.db), classRepo, courseRepo, nil, nil, nil).WithAuthorizer(fx.checker)
	missing := uuid.New()
	// Qua kiểm quyền thì gặp "chưa gán nội dung" (không phải lỗi quyền).
	if _, err := lc.UpdateClassContentSchedule(ctx, missing, e.class.ID, classManager.ID, false, dto.UpdateClassContentScheduleDTO{}); err == nil ||
		errors.Is(err, ErrNotClassTeacher) || errors.Is(err, ErrClassNotFound) {
		t.Errorf("ORG_CLASSES_MANAGE đổi lịch nội dung lớp: err=%v, muốn qua kiểm quyền", err)
	}
	if _, err := lc.UpdateClassContentSchedule(ctx, missing, e.class.ID, assignOnly.ID, false, dto.UpdateClassContentScheduleDTO{}); !errors.Is(err, ErrClassNotFound) {
		t.Errorf("không có ORG_CLASSES_MANAGE: err=%v, muốn ErrClassNotFound", err)
	}
	locked := WithPartnerGate(ctx, manageLockGate{db: e.f.db, classes: map[uuid.UUID]bool{e.class.ID: true}})
	if _, err := lc.UpdateClassContentSchedule(locked, missing, e.class.ID, classManager.ID, false, dto.UpdateClassContentScheduleDTO{}); !errors.Is(err, ErrPartnerFeeExpiredManage) {
		t.Errorf("lớp khoá: err=%v, muốn PLATFORM_FEE_EXPIRED", err)
	}
}

func TestOrgAccess_DonVangVaTroGiang_Postgres(t *testing.T) {
	f := newAbsenceFx(t)
	fx := newOrgPermFx(t, f.db)
	org := fx.org("B0b đơn vắng")
	if err := f.db.Model(&model.Class{}).Where("id = ?", f.class.ID).Update("organization_id", org.ID).Error; err != nil {
		t.Fatal(err)
	}
	viewer, scheduler := f.user("ab-view"), f.user("ab-sched")
	fx.grantRole(viewer, org, "XEM_LOP", "ORG_CLASSES_VIEW")
	fx.grantRole(scheduler, org, "LICH", "ORG_SCHEDULE_MANAGE")
	f.svc.authz = fx.checker
	req, err := f.create(f.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	id := req.ID
	if _, err := f.svc.GetForTeacher(f.ctx, viewer.ID, false, id, false); err != nil {
		t.Errorf("ORG_CLASSES_VIEW xem đơn: %v", err)
	}
	if _, err := f.svc.GetForTeacher(f.ctx, viewer.ID, false, id, true); err == nil {
		t.Error("ORG_CLASSES_VIEW mở đơn để duyệt được")
	}
	stranger := f.user("ab-stranger")
	if _, err := f.svc.GetForTeacher(f.ctx, stranger.ID, false, id, false); !errors.Is(err, errAbsenceRequestNotFound) {
		t.Errorf("người ngoài xem đơn: err=%v", err)
	}

	// Trợ giảng đồng thời có ORG_SCHEDULE_MANAGE: ghi được điểm danh (quyền ghi tổ chức xét trước vai trợ giảng).
	if err := f.db.Create(&model.TeacherClass{TeacherID: scheduler.ID, ClassID: f.class.ID, Role: "assistant"}).Error; err != nil {
		t.Fatal(err)
	}
	sched := NewScheduleService(repository.NewScheduleRepository(f.db), repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db), nil, nil).
		WithAuthorizer(fx.checker)
	acc, err := sched.classTeachingAccess(f.ctx, f.class.ID, scheduler.ID, false)
	if err != nil || !acc.canWrite {
		t.Errorf("trợ giảng + ORG_SCHEDULE_MANAGE: %+v err=%v, muốn ghi được", acc, err)
	}
	assistant := f.user("ab-assist")
	if err := f.db.Create(&model.TeacherClass{TeacherID: assistant.ID, ClassID: f.class.ID, Role: "assistant"}).Error; err != nil {
		t.Fatal(err)
	}
	if acc, err := sched.classTeachingAccess(f.ctx, f.class.ID, assistant.ID, false); err != nil || acc.canWrite || !acc.canRead {
		t.Errorf("trợ giảng thường: %+v err=%v, muốn chỉ đọc", acc, err)
	}
}

func TestOrgAccess_NguongMacDinh_CanQuyenCanhBao_Postgres(t *testing.T) {
	f := newInsightFx(t)
	fx := newOrgPermFx(t, f.db)
	org := fx.org("B0b ngưỡng")
	f.must(f.db.Model(&model.Class{}).Where("id = ?", f.class.ID).Update("organization_id", org.ID).Error)
	viewer, alerts := f.user("th-view"), f.user("th-alert")
	fx.grantRole(viewer, org, "XEM_HOC_VIEN", "ORG_STUDENTS_VIEW")
	fx.grantRole(alerts, org, "CANH_BAO", "ORG_STUDENT_ALERTS_MANAGE")
	f.svc.authz = fx.checker
	five := 5
	_, err := f.svc.PutTeacherThresholds(context.Background(), viewer.ID, dto.AlertThresholdValuesDTO{InactiveDays: &five})
	wantKnown(t, err, 403, "NOT_TEACHER")
	if _, err := f.svc.PutTeacherThresholds(context.Background(), alerts.ID, dto.AlertThresholdValuesDTO{InactiveDays: &five}); err != nil {
		t.Errorf("ORG_STUDENT_ALERTS_MANAGE lưu ngưỡng mặc định: %v", err)
	}
	if _, err := f.svc.PutTeacherThresholds(context.Background(), f.teacher.ID, dto.AlertThresholdValuesDTO{InactiveDays: &five}); err != nil {
		t.Errorf("giảng viên (TEACHER) lưu ngưỡng mặc định: %v", err)
	}
}
