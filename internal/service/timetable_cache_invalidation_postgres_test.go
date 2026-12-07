package service

// Postgres thật + miniredis: GET /me/timetable cache lịch lặp tuần 15 phút (myWeeklyTimetable), nên thêm/gỡ học viên, đổi
// lịch lớp, gán/gỡ giảng viên phải xoá cache của người liên quan để họ thấy thay đổi ngay. Gỡ lệnh xoá cache ở các đường
// này thì các ca dưới ĐỎ (lịch cũ vẫn hiện).

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestTimetableCache_ThayDoiLopXoaCacheNgay_Postgres(t *testing.T) {
	e := newR5ClassEnv(t)
	ctx := context.Background()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	classes := e.buildClassService(e.checker).WithTimetableCache(rdb)
	schedule := NewScheduleService(repository.NewScheduleRepository(e.db), repository.NewClassRepository(e.db),
		repository.NewCourseRepository(e.db), rdb, nil).WithAuthorizer(e.checker)

	class := e.classInOrgA(t)
	var course model.Course
	if err := e.db.First(&course, "id = ?", *class.CourseID).Error; err != nil {
		t.Fatal(err)
	}
	markCohort(t, e.db, course)
	e.enrollInClassCourse(t, class, e.student)
	e.enrollInClassCourse(t, class, e.newStudent)
	// Lớp cá nhân thứ hai (không gắn khoá) có lịch: giữ cho thời khoá biểu của học viên không rỗng, nên luôn được cache.
	other := model.Class{Name: "lớp riêng " + class.Name, Status: "active"}
	mustCreate(t, e.db, &other)
	mustCreate(t, e.db, &model.StudentClass{StudentID: e.student.ID, ClassID: other.ID, Status: "active"})
	mustCreate(t, e.db, &model.ClassSchedule{ClassID: other.ID, DayOfWeek: 2, StartTime: "10:00", EndTime: "11:00", IsActive: true, EffectiveFrom: (*dayVN(-30))})
	mustCreate(t, e.db, &model.ClassSchedule{ClassID: class.ID, DayOfWeek: 1, StartTime: "08:00", EndTime: "09:00", IsActive: true, EffectiveFrom: (*dayVN(-30))})

	weekly := func(who model.User) (entries int, hasClass bool) {
		out, err := schedule.GetMyTimetable(ctx, who.ID, "STUDENT", dto.TimetableOrgFilter{})
		if err != nil {
			t.Fatal(err)
		}
		for _, en := range out.Entries {
			if en.ClassID == class.ID {
				hasClass = true
			}
		}
		return len(out.Entries), hasClass
	}
	if _, has := weekly(e.student); !has {
		t.Fatal("học viên đang học lớp phải thấy lịch lớp")
	}
	if n, has := weekly(e.student); !has || n != 2 { // lần hai đọc từ cache
		t.Fatalf("lần đọc cache: %d mục, có lớp=%v", n, has)
	}

	// Gỡ học viên (chỉ admin hệ thống được gỡ, học viên chưa trả tiền): lịch lớp vừa rời biến mất ngay, không đợi cache hết hạn.
	if err := classes.RemoveStudentFromClass(ctx, class.ID, e.student.ID, e.ownerA.ID, true); err != nil {
		t.Fatal(err)
	}
	if n, has := weekly(e.student); has || n != 1 {
		t.Fatalf("sau khi gỡ: %d mục, có lớp=%v — muốn 1 mục (lớp riêng), không còn lớp vừa rời", n, has)
	}
	// Thêm lại: lịch lớp hiện ngay.
	if _, err := classes.EnrollStudentToClass(ctx, class.ID, e.ownerA.ID, false, dto.EnrollStudentDTO{StudentID: e.student.ID}); err != nil {
		t.Fatal(err)
	}
	if n, has := weekly(e.student); !has || n != 2 {
		t.Fatalf("sau khi thêm lại: %d mục, có lớp=%v", n, has)
	}

	// Đổi lịch lớp: học viên thấy lịch mới ngay.
	if _, err := schedule.CreateSchedule(ctx, class.ID, e.ownerA.ID, false, dto.CreateClassScheduleDTO{
		DayOfWeek: intPtr(4), StartTime: "14:00", EndTime: "15:30", EffectiveFrom: (*dayVN(-1)).Format("2006-01-02")}); err != nil {
		t.Fatal(err)
	}
	if n, _ := weekly(e.student); n != 3 {
		t.Fatalf("sau khi thêm lịch lớp: %d mục, muốn 3", n)
	}
	var first model.ClassSchedule
	if err := e.db.Where("class_id = ? AND day_of_week = 4", class.ID).First(&first).Error; err != nil {
		t.Fatal(err)
	}
	if err := schedule.DeleteSchedule(ctx, first.ID, e.ownerA.ID, false); err != nil {
		t.Fatal(err)
	}
	if n, _ := weekly(e.student); n != 2 {
		t.Fatalf("sau khi xoá lịch lớp: %d mục, muốn 2", n)
	}

	// Chỉ gán được giảng viên đã là thành viên tổ chức.
	e.grant(e.newTeacher, e.orgA, e.orgRole(e.orgA, "GIANG_VIEN"))
	// Gán / gỡ giảng viên: cache của giảng viên đó (khoá không lọc và khoá lọc theo tổ chức của lớp) bị xoá.
	keys := timetableCacheKeys(e.newTeacher.ID, class.OrganizationID)
	for _, k := range keys {
		mr.Set(k, `{"entries":[]}`)
	}
	if _, err := classes.AssignTeacherToClass(ctx, class.ID, e.ownerA.ID, false, dto.AssignTeacherDTO{TeacherID: e.newTeacher.ID, Role: "assistant"}); err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if mr.Exists(k) {
			t.Fatalf("gán giảng viên không xoá cache %s", k)
		}
		mr.Set(k, `{"entries":[]}`)
	}
	if err := classes.RemoveTeacherFromClass(ctx, class.ID, e.newTeacher.ID, e.ownerA.ID, false); err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if mr.Exists(k) {
			t.Fatalf("gỡ giảng viên không xoá cache %s", k)
		}
	}
}

func TestTimetableCacheKeys_LopCaNhanVaLopToChuc(t *testing.T) {
	e := newR5ClassEnv(t)
	u := e.student.ID
	org := &e.orgA.ID
	if got := timetableCacheKeys(u, org); got[0] != timetableCachePrefix+u.String() || got[1] != timetableCachePrefix+u.String()+":org:"+org.String() {
		t.Fatalf("khoá lớp tổ chức = %v", got)
	}
	if got := timetableCacheKeys(u, nil); got[1] != timetableCachePrefix+u.String()+":personal" {
		t.Fatalf("khoá lớp cá nhân = %v", got)
	}
}
