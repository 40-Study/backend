package service

// Postgres thật: luật "khoá tự học không có lớp" (course_class_rules.go) và bộ lọc lịch của học viên theo ghi danh khoá. Bỏ kiểm
// ensureCourseAcceptsClasses ở CreateClass/UpdateClass, bỏ kiểm CountLiveClasses ở UpdateCourse hoặc bỏ điều kiện ghi danh/cohort ở
// GetStudentClassIDs thì test tương ứng ĐỎ.

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestCreateClass_SelfPacedCourseIs422_CohortCourseWorks(t *testing.T) {
	e := newS4ClassEnv(t)
	ctx := context.Background()
	selfPaced := e.f.course(e.owner) // mặc định self_paced
	cohort := e.course

	req := func(c model.Course) dto.CreateClassDTO { return dto.CreateClassDTO{Name: "lớp thử", CourseID: &c.ID} }

	// Chủ khoá và admin (kể cả luồng tổ chức dùng cùng CreateClass) đều bị chặn với khoá tự học.
	for name, who := range map[string]struct {
		id      uuid.UUID
		isAdmin bool
	}{"chủ khoá": {e.owner.ID, false}, "admin": {e.admin.ID, true}} {
		_, err := e.svc.CreateClass(ctx, who.id, who.isAdmin, req(selfPaced))
		if !errors.Is(err, ErrCourseNotCohort) {
			t.Fatalf("%s tạo lớp vào khoá tự học: err=%v, muốn ErrCourseNotCohort", name, err)
		}
	}
	if ErrCourseNotCohort.Status != http.StatusUnprocessableEntity || ErrCourseNotCohort.Code != "COURSE_NOT_COHORT" || ErrCourseNotCohort.Message == "" {
		t.Errorf("ErrCourseNotCohort = %+v, muốn 422 COURSE_NOT_COHORT kèm thông điệp", ErrCourseNotCohort)
	}
	// Quyền xét TRƯỚC hình thức học: người ngoài nhận lỗi quyền, không dò được hình thức học của khoá người khác.
	if _, err := e.svc.CreateClass(ctx, e.coTeacher.ID, false, req(selfPaced)); !errors.Is(err, ErrNotCourseInstructor) {
		t.Errorf("giảng viên ngoài tạo lớp vào khoá tự học của người khác: err=%v, muốn ErrNotCourseInstructor", err)
	}
	var n int64
	e.f.db.Model(&model.Class{}).Where("course_id = ?", selfPaced.ID).Count(&n)
	if n != 0 {
		t.Fatalf("khoá tự học có %d lớp dù bị chặn", n)
	}
	// Khoá cohort tạo được; lớp không gắn khoá không bị ảnh hưởng.
	if _, err := e.svc.CreateClass(ctx, e.owner.ID, false, req(cohort)); err != nil {
		t.Errorf("tạo lớp vào khoá cohort: %v", err)
	}
	if _, err := e.svc.CreateClass(ctx, e.newTeacher.ID, false, dto.CreateClassDTO{Name: "lớp cá nhân"}); err != nil {
		t.Errorf("tạo lớp không gắn khoá: %v", err)
	}

	// Chuyển lớp sang khoá tự học khác cũng bị chặn; gửi lại đúng khoá hiện tại thì không.
	class, err := e.svc.CreateClass(ctx, e.owner.ID, false, req(cohort))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.UpdateClass(ctx, class.ID, e.owner.ID, false, dto.UpdateClassDTO{CourseID: &selfPaced.ID}); !errors.Is(err, ErrCourseNotCohort) {
		t.Errorf("chuyển lớp sang khoá tự học: err=%v, muốn ErrCourseNotCohort", err)
	}
	if _, err := e.svc.UpdateClass(ctx, class.ID, e.owner.ID, false, dto.UpdateClassDTO{CourseID: &cohort.ID}); err != nil {
		t.Errorf("gửi lại đúng khoá hiện tại: %v", err)
	}
	// Lớp cũ của khoá bị đổi về tự học bằng dữ liệu tay vẫn sửa được tên (không kiểm khi không đổi khoá).
	legacy := model.Class{Name: "lớp cũ", CourseID: &selfPaced.ID, Status: "active", CreatedBy: &e.owner.ID}
	mustCreate(t, e.f.db, &legacy)
	name := "tên mới"
	if _, err := e.svc.UpdateClass(ctx, legacy.ID, e.owner.ID, false, dto.UpdateClassDTO{Name: &name, CourseID: &selfPaced.ID}); err != nil {
		t.Errorf("sửa lớp cũ của khoá tự học: %v", err)
	}
}

func TestUpdateCourse_SwitchToSelfPacedWithLiveClasses409(t *testing.T) {
	e := newS4ClassEnv(t)
	ctx := context.Background()
	svc := NewCourseService(repository.NewCourseRepository(e.f.db), nil, nil, repository.NewEnrollmentRepository(e.f.db))
	selfPaced := model.CourseDeliveryModeSelfPaced
	setMode := func(c model.Course, mode string) error {
		_, err := svc.UpdateCourse(ctx, c.ID, e.owner.ID, false, dto.UpdateCourseDTO{DeliveryMode: &mode})
		return err
	}

	// Còn lớp active: 409 có mã, khoá giữ nguyên cohort.
	if err := setMode(e.course, selfPaced); !errors.Is(err, ErrCourseHasClasses) {
		t.Fatalf("khoá cohort còn lớp: err=%v, muốn ErrCourseHasClasses", err)
	}
	if ErrCourseHasClasses.Status != http.StatusConflict || ErrCourseHasClasses.Code != "COURSE_HAS_CLASSES" {
		t.Errorf("ErrCourseHasClasses = %+v, muốn 409 COURSE_HAS_CLASSES", ErrCourseHasClasses)
	}
	var mode string
	e.f.db.Raw("SELECT delivery_mode FROM courses WHERE id = ?", e.course.ID).Scan(&mode)
	if mode != "cohort" {
		t.Fatalf("delivery_mode = %s, muốn cohort sau khi bị chặn", mode)
	}
	// Chỉ còn lớp draft: vẫn chặn. Chỉ còn lớp đã lưu trữ: đổi được.
	e.f.db.Model(&model.Class{}).Where("id = ?", e.class.ID).Update("status", "draft")
	if err := setMode(e.course, selfPaced); !errors.Is(err, ErrCourseHasClasses) {
		t.Errorf("khoá cohort còn lớp draft: err=%v, muốn ErrCourseHasClasses", err)
	}
	e.f.db.Model(&model.Class{}).Where("id = ?", e.class.ID).Update("status", "archived")
	if err := setMode(e.course, selfPaced); err != nil {
		t.Errorf("khoá cohort chỉ còn lớp lưu trữ: %v", err)
	}
	// Khoá không có lớp đổi qua lại bình thường; gửi lại self_paced cho khoá đã self_paced không bị kiểm.
	free := markCohort(t, e.f.db, e.f.course(e.owner))
	if err := setMode(free, selfPaced); err != nil {
		t.Errorf("khoá cohort không có lớp: %v", err)
	}
	if err := setMode(free, selfPaced); err != nil {
		t.Errorf("gửi lại self_paced: %v", err)
	}
	// Khoá self_paced đã lỡ có lớp (dữ liệu cũ) vẫn gửi lại self_paced được, không bị 409 vô cớ.
	legacy := e.f.course(e.owner)
	mustCreate(t, e.f.db, &model.Class{Name: "lớp cũ", CourseID: &legacy.ID, Status: "active", CreatedBy: &e.owner.ID})
	if err := setMode(legacy, selfPaced); err != nil {
		t.Errorf("khoá đã self_paced gửi lại self_paced: %v", err)
	}
}

// Lịch của học viên: chỉ lớp mà học viên còn ghi danh khoá của lớp và khoá là cohort; lớp không gắn khoá giữ nguyên.
func TestStudentSchedule_OnlyClassesWithActiveCourseEnrollment(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	ctx := context.Background()
	repo := repository.NewScheduleRepository(e.f.db)
	student := e.student
	has := func(classID uuid.UUID) bool {
		ids, err := repo.GetStudentClassIDs(ctx, student.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range ids {
			if id == classID {
				return true
			}
		}
		return false
	}
	timetableHas := func(classID uuid.UUID) bool {
		tt, err := e.svc.GetMyTimetableWithSessions(ctx, student.ID, "STUDENT", ictDateOffset(0), ictDateOffset(7), dto.TimetableOrgFilter{})
		if err != nil {
			t.Fatal(err)
		}
		for _, en := range tt.Entries {
			if en.ClassID == classID {
				return true
			}
		}
		return false
	}
	e.session(t, ictDateOffset(1), "08:00", "09:00", nil)
	e.schedule(t, e.class.ID, time.Monday, "08:00", "09:00")

	// Thành viên lớp nhưng không ghi danh khoá: không thấy.
	if has(e.class.ID) || timetableHas(e.class.ID) {
		t.Fatal("học viên không ghi danh khoá vẫn thấy lớp trên lịch")
	}
	enrollInCourse(t, e.f.db, student.ID, e.course.ID)
	if !has(e.class.ID) || !timetableHas(e.class.ID) {
		t.Fatal("học viên đã ghi danh khoá không thấy lớp trên lịch")
	}
	// Ghi danh hết hạn hoặc đã xoá: không thấy.
	past := time.Now().Add(-time.Hour)
	e.f.db.Model(&model.Enrollment{}).Where("user_id = ? AND course_id = ?", student.ID, e.course.ID).Update("expires_at", past)
	if has(e.class.ID) {
		t.Error("ghi danh hết hạn vẫn thấy lớp")
	}
	e.f.db.Model(&model.Enrollment{}).Where("user_id = ? AND course_id = ?", student.ID, e.course.ID).Update("expires_at", nil)
	if !has(e.class.ID) {
		t.Fatal("ghi danh còn hạn không thấy lớp")
	}
	e.f.db.Delete(&model.Enrollment{}, "user_id = ? AND course_id = ?", student.ID, e.course.ID)
	if has(e.class.ID) {
		t.Error("ghi danh đã xoá vẫn thấy lớp")
	}
	// Dữ liệu cũ: lớp của khoá self_paced không bao giờ hiện, dù có ghi danh.
	selfPaced := e.f.course(e.owner)
	legacy := model.Class{Name: "lớp khoá tự học", CourseID: &selfPaced.ID, Status: "active", CreatedBy: &e.owner.ID}
	mustCreate(t, e.f.db, &legacy)
	mustCreate(t, e.f.db, &model.StudentClass{StudentID: student.ID, ClassID: legacy.ID, Status: "active"})
	enrollInCourse(t, e.f.db, student.ID, selfPaced.ID)
	mustCreate(t, e.f.db, &model.ClassSession{ClassID: legacy.ID, SessionNumber: 1, Date: ictDateOffset(1), StartTime: "10:00", EndTime: "11:00", Status: model.SessionScheduled})
	if has(legacy.ID) || timetableHas(legacy.ID) {
		t.Error("lớp của khoá self_paced hiện trên lịch học viên")
	}
	// Lớp không gắn khoá (cá nhân/tổ chức) không có khoá để kiểm: vẫn hiện.
	personal := model.Class{Name: "lớp cá nhân", Status: "active", CreatedBy: &e.owner.ID}
	mustCreate(t, e.f.db, &personal)
	mustCreate(t, e.f.db, &model.StudentClass{StudentID: student.ID, ClassID: personal.ID, Status: "active"})
	if !has(personal.ID) {
		t.Error("lớp không gắn khoá biến mất khỏi lịch")
	}
}
