package service

// Phạm vi khoá phí sàn trên Postgres thật: khoá theo CHÍNH lớp / khoá (không theo vai hay tổ chức trong token) cho mọi
// thao tác quản lý, host phiên live cũng bị chặn, trung tâm hết hạn khoá lớp của trung tâm kể cả việc học nội dung khoá
// qua lớp đó, lớp của trung tâm hết hạn không hiện để chọn / mua.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// pfOrgAuthz: chủ trung tâm giả — có mọi quyền vai tổ chức trong orgID.
type pfOrgAuthz struct{ owner, orgID uuid.UUID }

func (a pfOrgAuthz) IsSystemAdmin(context.Context, uuid.UUID) (bool, error) { return false, nil }
func (a pfOrgAuthz) HasAnyOrgRolePermission(_ context.Context, userID, orgID uuid.UUID, _ ...string) (bool, error) {
	return userID == a.owner && orgID == a.orgID, nil
}

type pfOrgClass struct {
	org     model.Organization
	class   model.Class
	course  model.Course
	teacher model.User
	student model.User
	sub     uuid.UUID
}

// orgClass: trung tâm có một lớp (cohort) của khoá do giảng viên độc lập (chưa bị áp phí) dạy; một học viên trong lớp.
func (f *pfFixture) orgClass() pfOrgClass {
	f.t.Helper()
	var o pfOrgClass
	o.org = model.Organization{Name: "QA PF scope " + uuid.NewString()[:8]}
	if err := f.db.Create(&o.org).Error; err != nil {
		f.t.Fatalf("tạo tổ chức: %v", err)
	}
	o.teacher = f.user("pf-scope-teacher")
	o.student = f.user("pf-scope-student")
	o.course = f.course(o.teacher)
	if err := f.db.Model(&model.Course{}).Where("id = ?", o.course.ID).Update("delivery_mode", model.CourseDeliveryModeCohort).Error; err != nil {
		f.t.Fatalf("đặt khoá cohort: %v", err)
	}
	o.class = model.Class{Name: "QA PF scope class", Status: "active", OrganizationID: &o.org.ID, CourseID: &o.course.ID, CreatedBy: &o.teacher.ID}
	if err := f.db.Create(&o.class).Error; err != nil {
		f.t.Fatalf("tạo lớp: %v", err)
	}
	if err := f.db.Create(&model.TeacherClass{TeacherID: o.teacher.ID, ClassID: o.class.ID, Role: "primary"}).Error; err != nil {
		f.t.Fatalf("gán giảng viên lớp: %v", err)
	}
	if err := f.db.Create(&model.StudentClass{StudentID: o.student.ID, ClassID: o.class.ID, Status: "active"}).Error; err != nil {
		f.t.Fatalf("xếp học viên vào lớp: %v", err)
	}
	if err := f.db.Create(&model.Enrollment{UserID: o.student.ID, CourseID: o.course.ID}).Error; err != nil {
		f.t.Fatalf("ghi danh: %v", err)
	}
	tier := f.tier(model.PlatformFeeTargetOrg)
	o.sub = f.assign(model.PlatformFeeTargetOrg, o.org.ID, tier.ID, nil).ID
	return o
}

// lớp của trung tâm hết hạn khoá mọi thao tác quản lý của giảng viên lớp và chủ trung tâm, theo chính lớp đó, nên
// đổi vai / rời ngữ cảnh tổ chức (không còn qua middleware) không né được. Host phiên live của lớp cũng bị chặn.
func TestPlatformFee_LockedClassManageBlockedRegardlessOfTokenContext(t *testing.T) {
	f := newPFFixture(t)
	o := f.orgClass()
	ctx := WithPartnerGate(context.Background(), f.lock)
	classRepo := repository.NewClassRepository(f.db)
	courseRepo := repository.NewCourseRepository(f.db)
	ownerUser := f.user("pf-scope-owner")
	authz := pfOrgAuthz{owner: ownerUser.ID, orgID: o.org.ID}
	session := &model.LivestreamSession{HostID: o.teacher.ID, ClassID: o.class.ID}
	live := &LivestreamService{}
	live.SetPartnerGate(f.lock)

	if err := ensureClassManage(ctx, classRepo, courseRepo, o.teacher.ID, o.class.ID, false); err != nil {
		t.Fatalf("còn hạn: giảng viên lớp quản lý được: %v", err)
	}
	if ok, err := classAccessAsAdmin(ctx, classRepo, authz, ownerUser.ID, o.class.ID, false, orgClassWritePerms); err != nil || !ok {
		t.Fatalf("còn hạn: chủ trung tâm quản lý được lớp: %v %v", ok, err)
	}
	if err := live.canManageSession(ctx, o.teacher.ID, false, session); err != nil {
		t.Fatalf("còn hạn: host điều hành phiên được: %v", err)
	}

	f.expire(o.sub, time.Hour)
	if err := ensureClassManage(ctx, classRepo, courseRepo, o.teacher.ID, o.class.ID, false); !errors.Is(err, ErrPartnerFeeExpiredManage) {
		t.Fatalf("hết hạn: giảng viên lớp phải bị chặn: err=%v", err)
	}
	if err := ensureClassManageWrite(ctx, classRepo, courseRepo, authz, ownerUser.ID, o.class.ID, false); !errors.Is(err, ErrPartnerFeeExpiredManage) {
		t.Fatalf("hết hạn: chủ trung tâm (bất kể vai / tổ chức đang chọn) phải bị chặn ghi: err=%v", err)
	}
	if ok, _ := classAccessAsAdmin(ctx, classRepo, authz, ownerUser.ID, o.class.ID, false, orgClassWritePerms); ok {
		t.Fatal("hết hạn: chủ trung tâm không còn được nâng quyền trên lớp")
	}
	if err := live.canManageSession(ctx, o.teacher.ID, false, session); !errors.Is(err, ErrPartnerFeeExpiredManage) {
		t.Fatalf("hết hạn: host phiên live của lớp phải bị chặn: err=%v", err)
	}
	if err := ensureClassManage(ctx, classRepo, courseRepo, o.teacher.ID, o.class.ID, true); err != nil {
		t.Fatalf("admin hệ thống không bị chặn: %v", err)
	}
}

// giảng viên hết hạn không sửa / tạo khoá dù đang ở vai nào; học ở tài khoản học viên thì vẫn được.
func TestPlatformFee_LockedTeacherCannotEditCoursesFromAnyRole(t *testing.T) {
	f := newPFFixture(t)
	teacher := f.user("pf-edit-teacher")
	course := f.course(teacher)
	tier := f.tier(model.PlatformFeeTargetTeacher)
	sub := f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, nil)
	ctx := WithPartnerGate(context.Background(), f.lock)
	if err := ensureCourseEditable(ctx, &course, false); err != nil {
		t.Fatalf("còn hạn: sửa khoá được: %v", err)
	}
	other := f.course(f.user("pf-edit-other"))
	f.expire(sub.ID, time.Hour)
	if err := ensureCourseEditable(ctx, &course, false); !errors.Is(err, ErrPartnerFeeExpiredManage) {
		t.Fatalf("hết hạn: sửa khoá phải bị chặn: err=%v", err)
	}
	if err := ensureCourseEditable(ctx, &course, true); err != nil {
		t.Fatalf("admin sửa được: %v", err)
	}
	// Giảng viên hết hạn vẫn học khoá của người khác (chỉ vai đối tác bị khoá).
	if err := ensureLearnerCourseActive(ctx, teacher.ID, other.ID); err != nil {
		t.Fatalf("giảng viên hết hạn vẫn học được khoá của người khác: %v", err)
	}
}

// trung tâm hết hạn — học viên của lớp trung tâm không học được nội dung khoá qua lớp đó, không xem bài tập của lớp,
// lớp không hiện để chọn / mua; học viên học khoá đó mà không qua lớp trung tâm vẫn học được (khoá thuộc giảng viên).
func TestPlatformFee_OrgLockBlocksLearningThroughItsClasses(t *testing.T) {
	f := newPFFixture(t)
	o := f.orgClass()
	ctx := WithPartnerGate(context.Background(), f.lock)
	solo := f.user("pf-scope-solo")
	if err := f.db.Create(&model.Enrollment{UserID: solo.ID, CourseID: o.course.ID}).Error; err != nil {
		t.Fatalf("ghi danh tự học: %v", err)
	}
	asg := model.Assignment{Title: "QA PF scope asg", Description: "d", Language: pq.StringArray{"python"}, ClassID: &o.class.ID, IsPublished: true}
	if err := f.db.Create(&asg).Error; err != nil {
		t.Fatalf("tạo bài tập: %v", err)
	}
	enrollments := repository.NewEnrollmentRepository(f.db)
	assignments := &AssignmentService{repo: repository.NewAssignmentRepository(f.db), classAccess: repository.NewClassRepository(f.db)}
	picks := NewClassSelectionService(repository.NewClassSelectionRepository(f.db), repository.NewClassRepository(f.db))

	if _, err := gatherLessonLockInput(ctx, enrollments, o.student.ID, o.course.ID, false, false); err != nil {
		t.Fatalf("còn hạn: học viên lớp học được: %v", err)
	}
	if ok, err := assignments.CanView(ctx, asg.ID, o.student.ID, false); err != nil || !ok {
		t.Fatalf("còn hạn: học viên xem bài tập lớp được: %v %v", ok, err)
	}
	if open, err := picks.OpenClasses(ctx, o.course.ID, uuid.Nil); err != nil || len(open) != 1 {
		t.Fatalf("còn hạn: lớp hiện để chọn: %d %v", len(open), err)
	}

	f.expire(o.sub, time.Hour)
	if _, err := gatherLessonLockInput(ctx, enrollments, o.student.ID, o.course.ID, false, false); !errors.Is(err, ErrPartnerLocked) {
		t.Fatalf("hết hạn: học viên lớp trung tâm không học được nội dung khoá: err=%v", err)
	}
	if _, err := gatherLessonLockInput(ctx, enrollments, solo.ID, o.course.ID, false, false); err != nil {
		t.Fatalf("học viên tự học (không qua lớp trung tâm) vẫn học được: %v", err)
	}
	if _, err := assignments.CanView(ctx, asg.ID, o.student.ID, false); !errors.Is(err, ErrPartnerLocked) {
		t.Fatalf("hết hạn: bài tập của lớp phải bị chặn (cả chi tiết): err=%v", err)
	}
	if err := ensureClassView(ctx, repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db), o.student.ID, o.class.ID, false); !errors.Is(err, ErrPartnerLocked) {
		t.Fatalf("hết hạn: học viên không xem được lớp: err=%v", err)
	}
	if open, err := picks.OpenClasses(ctx, o.course.ID, uuid.Nil); err != nil || len(open) != 0 {
		t.Fatalf("hết hạn: lớp của trung tâm phải ẩn khỏi danh sách chọn lớp: %d %v", len(open), err)
	}
	if _, err := picks.ResolveClassPick(ctx, o.course.ID, o.class.ID); err == nil {
		t.Fatal("hết hạn: không được chọn / mua lớp của trung tâm")
	}
}

// Học viên của lớp trung tâm hết hạn vẫn thấy lớp trong "Lớp của tôi" kèm partner_locked để web báo lớp tạm khoá,
// thay vì lớp biến mất hoặc trang lớp lỗi.
func TestPlatformFee_MyClassReportsPartnerLock(t *testing.T) {
	f := newPFFixture(t)
	o := f.orgClass()
	ctx := WithPartnerGate(context.Background(), f.lock)
	sel := NewClassSelectionService(repository.NewClassSelectionRepository(f.db), repository.NewClassRepository(f.db))

	got, err := sel.MyClassInCourse(ctx, o.student.ID, o.course.ID)
	if err != nil || got == nil || got.ClassID != o.class.ID || got.PartnerLocked {
		t.Fatalf("còn hạn: %+v, %v, muốn lớp của học viên, partner_locked=false", got, err)
	}
	f.expire(o.sub, time.Hour)
	got, err = sel.MyClassInCourse(ctx, o.student.ID, o.course.ID)
	if err != nil || got == nil || got.ClassID != o.class.ID || !got.PartnerLocked {
		t.Fatalf("hết hạn: %+v, %v, muốn vẫn trả lớp với partner_locked=true", got, err)
	}
}

// Điểm danh lớp của trung tâm hết hạn: giảng viên lớp và chủ trung tâm không đọc / ghi (kể cả khi đã đổi vai trong
// token), học viên không tự điểm danh; admin hệ thống vẫn làm được.
func TestPlatformFee_LockedClassAttendanceBlocked(t *testing.T) {
	f := newPFFixture(t)
	o := f.orgClass()
	ctx := WithPartnerGate(context.Background(), f.lock)
	owner := f.user("pf-att-owner")
	sched := NewScheduleService(repository.NewScheduleRepository(f.db), repository.NewClassRepository(f.db),
		repository.NewCourseRepository(f.db), nil, nil).WithAuthorizer(pfOrgAuthz{owner: owner.ID, orgID: o.org.ID})
	y, m, d := time.Now().In(sessionDayZone).Date()
	session := model.ClassSession{ClassID: o.class.ID, SessionNumber: 1, Date: time.Date(y, m, d, 0, 0, 0, 0, time.UTC),
		StartTime: "00:00", EndTime: "23:59", Status: model.SessionScheduled}
	if err := f.db.Create(&session).Error; err != nil {
		t.Fatalf("tạo buổi: %v", err)
	}
	mark := dto.MarkAttendanceDTO{StudentID: o.student.ID.String(), Status: string(model.AttendancePresent)}

	att, err := sched.MarkAttendance(ctx, session.ID, mark, o.teacher.ID, false)
	if err != nil {
		t.Fatalf("còn hạn: giảng viên điểm danh được: %v", err)
	}
	if _, err := sched.GetSessionAttendances(ctx, session.ID, owner.ID, false); err != nil {
		t.Fatalf("còn hạn: chủ trung tâm xem điểm danh được: %v", err)
	}
	if _, err := sched.StudentCheckIn(ctx, session.ID, o.student.ID); err != nil {
		t.Fatalf("còn hạn: học viên tự điểm danh được: %v", err)
	}

	f.expire(o.sub, time.Hour)
	attID := att.ID
	status := string(model.AttendanceLate)
	for name, call := range map[string]func() error{
		"mark (giảng viên)":    func() error { _, err := sched.MarkAttendance(ctx, session.ID, mark, o.teacher.ID, false); return err },
		"mark (chủ trung tâm)": func() error { _, err := sched.MarkAttendance(ctx, session.ID, mark, owner.ID, false); return err },
		"bulk": func() error {
			_, err := sched.BulkMarkAttendance(ctx, session.ID, dto.BulkMarkAttendanceDTO{Attendances: []dto.MarkAttendanceDTO{mark}}, o.teacher.ID, false)
			return err
		},
		"update": func() error {
			_, err := sched.UpdateAttendance(ctx, session.ID, attID, dto.UpdateSessionAttendanceDTO{Status: &status}, o.teacher.ID, false)
			return err
		},
		"read (giảng viên)": func() error { _, err := sched.GetSessionAttendances(ctx, session.ID, o.teacher.ID, false); return err },
	} {
		if err := call(); !errors.Is(err, ErrPartnerFeeExpiredManage) {
			t.Errorf("hết hạn: %s phải bị chặn bằng PLATFORM_FEE_EXPIRED, err=%v", name, err)
		}
	}
	// Quyết định 04/12: vai tổ chức (chủ trung tâm) CHỈ ĐỌC trên lớp khoá: xem điểm danh được, ghi 403 (ở trên).
	if _, err := sched.GetSessionAttendances(ctx, session.ID, owner.ID, false); err != nil {
		t.Errorf("hết hạn: chủ trung tâm vẫn xem được điểm danh (chỉ đọc), err=%v", err)
	}
	if _, err := sched.StudentCheckIn(ctx, session.ID, o.student.ID); !errors.Is(err, ErrPartnerLocked) {
		t.Errorf("hết hạn: học viên tự điểm danh phải bị chặn, err=%v", err)
	}
	if _, err := sched.StudentCheckOut(ctx, session.ID, o.student.ID); !errors.Is(err, ErrPartnerLocked) {
		t.Errorf("hết hạn: học viên tự điểm danh ra phải bị chặn, err=%v", err)
	}
	if _, err := sched.UpdateAttendance(ctx, session.ID, attID, dto.UpdateSessionAttendanceDTO{Status: &status}, f.admin.ID, true); err != nil {
		t.Errorf("admin hệ thống không bị chặn: %v", err)
	}
}

// Học viên tự mua khoá (đơn hoàn tất không qua lớp trung tâm) mà cũng ở lớp của trung tâm hết hạn: vẫn học khoá được,
// chỉ phần của lớp bị khoá. Học viên có quyền học qua chính lớp đó (mua kèm lớp của trung tâm) thì bị khoá cả khoá.
func TestPlatformFee_SelfBoughtCourseSurvivesLockedCentreClass(t *testing.T) {
	f := newPFFixture(t)
	o := f.orgClass()
	ctx := context.Background()
	buyer, viaClass := f.user("pf-n5-buyer"), f.user("pf-n5-via-class")
	order := func(user model.User, classID *uuid.UUID) {
		ord := model.Order{UserID: user.ID, OrderNumber: "QA-PF-" + uuid.NewString()[:12], Status: "completed"}
		if err := f.db.Create(&ord).Error; err != nil {
			t.Fatalf("tạo đơn: %v", err)
		}
		if err := f.db.Create(&model.OrderItem{OrderID: ord.ID, CourseID: o.course.ID, ClassID: classID}).Error; err != nil {
			t.Fatalf("tạo dòng đơn: %v", err)
		}
	}
	order(buyer, nil)
	order(viaClass, &o.class.ID)
	for _, u := range []model.User{buyer, viaClass} {
		if err := f.db.Create(&model.StudentClass{StudentID: u.ID, ClassID: o.class.ID, Status: "active"}).Error; err != nil {
			t.Fatalf("xếp lớp: %v", err)
		}
		if err := f.db.Create(&model.Enrollment{UserID: u.ID, CourseID: o.course.ID}).Error; err != nil {
			t.Fatalf("ghi danh: %v", err)
		}
	}
	f.expire(o.sub, time.Hour)
	if f.lock.LearnerCourseLocked(ctx, buyer.ID, o.course.ID) {
		t.Error("học viên tự mua khoá không được bị khoá cả khoá vì lớp trung tâm hết hạn")
	}
	if !f.lock.LearnerCourseLocked(ctx, viaClass.ID, o.course.ID) || !f.lock.LearnerCourseLocked(ctx, o.student.ID, o.course.ID) {
		t.Error("học viên học khoá qua lớp của trung tâm hết hạn phải bị khoá")
	}
	if !f.lock.ClassLocked(ctx, o.class.ID) {
		t.Error("lớp của trung tâm hết hạn vẫn bị khoá với mọi học viên")
	}
}

// "Bài tập của tôi": bài của lớp trung tâm hết hạn bị bỏ ngay trong truy vấn, nên total và từng trang khớp nhau
// (không trừ total sau khi đã cắt trang).
func TestPlatformFee_MyAssignmentsTotalMatchesPagesWhenClassLocked(t *testing.T) {
	f := newPFFixture(t)
	o := f.orgClass()
	ctx := WithPartnerGate(context.Background(), f.lock)
	free := model.Class{Name: "QA PF free class", Status: "active", CreatedBy: &o.teacher.ID}
	if err := f.db.Create(&free).Error; err != nil {
		t.Fatalf("tạo lớp: %v", err)
	}
	if err := f.db.Create(&model.StudentClass{StudentID: o.student.ID, ClassID: free.ID, Status: "active"}).Error; err != nil {
		t.Fatalf("xếp lớp: %v", err)
	}
	for _, classID := range []uuid.UUID{o.class.ID, o.class.ID, o.class.ID, free.ID, free.ID} {
		a := model.Assignment{Title: "QA PF mine " + uuid.NewString()[:6], Description: "d", Language: pq.StringArray{"python"},
			ClassID: &classID, IsPublished: true}
		if err := f.db.Create(&a).Error; err != nil {
			t.Fatalf("tạo bài: %v", err)
		}
	}
	svc := &AssignmentService{repo: repository.NewAssignmentRepository(f.db), classAccess: repository.NewClassRepository(f.db)}
	if got, err := svc.GetMine(ctx, o.student.ID, 1, 2); err != nil || got.Total != 5 {
		t.Fatalf("còn hạn: total=%v err=%v, muốn 5", got, err)
	}
	f.expire(o.sub, time.Hour)
	seen := 0
	for page := 1; page <= 3; page++ {
		got, err := svc.GetMine(ctx, o.student.ID, page, 2)
		if err != nil {
			t.Fatalf("trang %d: %v", page, err)
		}
		if got.Total != 2 {
			t.Fatalf("trang %d: total=%d, muốn 2 (chỉ bài của lớp còn hạn)", page, got.Total)
		}
		for _, a := range got.Data {
			if a.ClassID == nil || *a.ClassID != free.ID {
				t.Fatalf("trang %d lộ bài của lớp bị khoá: %+v", page, a)
			}
		}
		seen += len(got.Data)
	}
	if seen != 2 {
		t.Fatalf("duyệt hết các trang thấy %d bài, muốn 2", seen)
	}
}
