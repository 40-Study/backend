package seeds

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// demo_scale_classes.go — lớp học của các khoá theo lớp (cohort): lớp, giáo viên chính, học viên, lịch tuần.
// Chỉ khoá cohort mới có lớp (luật "khoá tự học không có lớp"); mọi học viên trong lớp đều có ghi danh khoá đó.

type scaleSchedule struct {
	Label      string
	Days       []int // 0 = Chủ nhật ... 6 = Thứ bảy, tăng dần
	Start, End model.TimeOfDay
	Weeks      int
}

var scaleSchedules = []scaleSchedule{
	{"Tối 2-4-6", []int{1, 3, 5}, "19:00", "21:00", 8},
	{"Tối 3-5", []int{2, 4}, "19:30", "21:30", 10},
	{"Sáng thứ 7", []int{6}, "09:00", "12:00", 12},
	{"Sáng Chủ nhật", []int{0}, "08:30", "11:30", 12},
}

type scaleClass struct {
	ID       uuid.UUID
	Course   *scaleCourse
	Teacher  *scaleUser
	Name     string
	Sched    scaleSchedule
	First    time.Time // ngày buổi học đầu tiên (00:00 giờ Việt Nam)
	Status   string
	Max      int
	Students []*scaleEnroll
	Sessions []scaleSession
	Lives    []model.LivestreamSession
	Key      string
}

type scaleSession struct {
	Row   model.ClassSession
	Past  bool
	Class *scaleClass
}

// scaleFirstOnOrAfter: ngày đầu tiên từ d trở đi có đúng thứ weekday.
func scaleFirstOnOrAfter(d time.Time, weekday int) time.Time {
	d = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, seedZone)
	for int(d.Weekday()) != weekday {
		d = d.AddDate(0, 0, 1)
	}
	return d
}

// buildScaleClasses dựng các lớp (đã kết thúc, đang chạy, sắp khai giảng) và xếp học viên đã ghi danh khoá vào lớp.
func (w *scaleWorld) buildScaleClasses() []*scaleClass {
	r := scaleRand("classes")
	var all []*scaleClass
	for _, c := range w.courses {
		if c.Existing || !c.Cohort {
			continue
		}
		// k0: lớp đã kết thúc; k1: lớp đang chạy; k2: lớp sắp khai giảng. Mốc khai giảng phải sau ngày xuất bản khoá.
		windows := [][2]int{{-150, -95}, {-70, -12}, {-6, 24}}
		for k, win := range windows {
			lo, hi := w.now.AddDate(0, 0, win[0]), w.now.AddDate(0, 0, win[1])
			lo = maxTime(lo, c.PublishedAt.AddDate(0, 0, 12))
			if !lo.Before(hi) || (k == 2 && scaleChance(r, 0.4)) {
				continue
			}
			sched := scaleSchedules[(len(all)+k)%len(scaleSchedules)]
			first := scaleFirstOnOrAfter(scaleUniformTime(r, lo, hi), sched.Days[0])
			cl := &scaleClass{ID: scaleID("class", c.Slug, fmt.Sprint(k)), Course: c, Teacher: c.Teacher, Sched: sched, First: first,
				Status: "active", Max: scaleBetween(r, 18, 30), Key: fmt.Sprintf("%s-%d", c.Slug, k)}
			cl.Name = fmt.Sprintf("Lớp %s K%d - %s", scaleShortTitle(c.Title), len(c.Classes)+1, sched.Label)
			if end := cl.endDate(); end.Before(w.now.AddDate(0, 0, -2)) {
				cl.Status = "archived"
			}
			c.Classes = append(c.Classes, cl)
			all = append(all, cl)
		}
	}
	w.assignScaleClassMembers(r)
	return all
}

func scaleShortTitle(title string) string {
	if i := strings.Index(title, ":"); i > 0 {
		title = title[:i]
	}
	return title
}

func (cl *scaleClass) sessionCount() int { return cl.Sched.Weeks * len(cl.Sched.Days) }

// sessionDate: buổi thứ k (từ 0) — tuần k/số buổi mỗi tuần, thứ theo lịch.
func (cl *scaleClass) sessionDate(k int) time.Time {
	per := len(cl.Sched.Days)
	return cl.First.AddDate(0, 0, (k/per)*7+cl.Sched.Days[k%per]-cl.Sched.Days[0])
}

func (cl *scaleClass) endDate() time.Time { return cl.sessionDate(cl.sessionCount() - 1) }

// assignScaleClassMembers xếp ~80% học viên đã mua khoá cohort vào lớp có cửa sổ tuyển sinh chứa lúc mua.
func (w *scaleWorld) assignScaleClassMembers(r interface{ Float64() float64 }) {
	for _, e := range w.plan.enrolls {
		if !e.Course.Cohort || e.Course.Existing || e.Refunded || r.Float64() > 0.8 {
			continue
		}
		for _, cl := range e.Course.Classes {
			open, closeAt := cl.First.AddDate(0, 0, -30), cl.First.AddDate(0, 0, 28)
			if e.At.After(open) && e.At.Before(closeAt) && len(cl.Students) < cl.Max && e.At.Before(w.now) {
				cl.Students = append(cl.Students, e)
				e.Class = cl
				break
			}
		}
	}
}

func (w *scaleWorld) insertScaleClasses(t *scaleTx, classes []*scaleClass) error {
	var rows []model.Class
	var teachers []model.TeacherClass
	var students []model.StudentClass
	var schedules []model.ClassSchedule
	for _, cl := range classes {
		start, end := cl.First, cl.endDate()
		created := scaleLater(cl.First.AddDate(0, 0, -21), 0, w.now)
		created = maxTime(created, cl.Course.PublishedAt.AddDate(0, 0, 3))
		row := model.Class{BaseModel: model.BaseModel{ID: cl.ID, CreatedAt: created, UpdatedAt: created}, Name: cl.Name,
			Description: ptr(fmt.Sprintf("Lớp học trực tuyến kèm khoá \"%s\", học %s, có giảng viên chữa bài hằng tuần.", cl.Course.Title, strings.ToLower(cl.Sched.Label))),
			CourseID:    &cl.Course.ID, Status: cl.Status, MaxStudents: ptr(cl.Max), StartDate: &start, EndDate: &end, CreatedBy: &cl.Teacher.User.ID}
		if cl.Teacher.Org >= 0 {
			row.OrganizationID = &w.orgs[cl.Teacher.Org].ID
		}
		rows = append(rows, row)
		teachers = append(teachers, model.TeacherClass{ID: scaleID("teacher_class", cl.Key), TeacherID: cl.Teacher.User.ID, ClassID: cl.ID,
			Role: "primary", AssignedAt: created, CreatedAt: created})
		for i, e := range cl.Students {
			status := "active"
			if cl.Status == "archived" {
				status = "completed"
				if i%11 == 3 {
					status = "dropped"
				}
			}
			at := scaleLater(e.At, time.Minute, w.now)
			students = append(students, model.StudentClass{ID: scaleID("student_class", cl.Key, e.Student.User.Email), StudentID: e.Student.User.ID,
				ClassID: cl.ID, EnrolledAt: at, Status: status, CreatedAt: at})
		}
		for _, d := range cl.Sched.Days {
			until := end
			schedules = append(schedules, model.ClassSchedule{BaseModel: model.BaseModel{ID: scaleID("class_schedule", cl.Key, fmt.Sprint(d)), CreatedAt: created, UpdatedAt: created}, ClassID: cl.ID, DayOfWeek: d,
				StartTime: cl.Sched.Start, EndTime: cl.Sched.End, Room: ptr("Phòng học trực tuyến"), IsActive: true, EffectiveFrom: start, EffectiveUntil: &until})
		}
	}
	for _, step := range []func() error{
		func() error { return scaleInsert(t, "classes", rows) },
		func() error { return scaleInsert(t, "teacher_classes", teachers) },
		func() error { return scaleInsert(t, "student_classes", students) },
		func() error { return scaleInsert(t, "class_schedules", schedules) },
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}
