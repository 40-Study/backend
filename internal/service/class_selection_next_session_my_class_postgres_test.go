package service

// Vá sau review PR #172 (L3, L7, L8 + endpoint my-class): Postgres thật trên schema tạm.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// firstWeekdayOnOrAfter: ngày (giờ VN) đầu tiên >= from có thứ = dow, dạng "2006-01-02".
func firstWeekdayOnOrAfter(from time.Time, dow int) string {
	for d := from; ; d = d.AddDate(0, 0, 1) {
		if int(d.Weekday()) == dow {
			return d.Format(dateLayout)
		}
	}
}

func TestOpenClasses_NextSession_Rules_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher := f.user("teacher")
	course := f.course(teacher, "Khoá next-session", 499000)
	nextOf := func(c model.Class) *struct{ Date, Start string } {
		list, err := f.sel.OpenClasses(ctx, course.ID, uuid.Nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range list {
			if o.ID == c.ID {
				if o.NextSession == nil {
					return nil
				}
				return &struct{ Date, Start string }{o.NextSession.Date, o.NextSession.StartTime}
			}
		}
		t.Fatalf("lớp %s không có trong danh sách", c.Name)
		return nil
	}
	today := time.Now().In(vnZone)

	t.Run("lớp khai giảng xa vẫn có next_session từ start_date, không bị cắt 14 ngày", func(t *testing.T) {
		far := f.class(course, "Khai giảng xa", startsOn(30))
		mustCreate(t, f.db, &model.ClassSchedule{ClassID: far.ID, DayOfWeek: 3, StartTime: "18:00", EndTime: "20:00", EffectiveFrom: *dayVN(-7)})
		want := firstWeekdayOnOrAfter(today.AddDate(0, 0, 30), 3)
		if got := nextOf(far); got == nil || got.Date != want || got.Start != "18:00" {
			t.Errorf("next_session = %+v, muốn %s 18:00", got, want)
		}
	})

	t.Run("buổi cụ thể xa hơn 14 ngày vẫn được lấy, buổi đã huỷ bị bỏ qua", func(t *testing.T) {
		c := f.class(course, "Buổi xa")
		mustCreate(t, f.db, &model.ClassSession{ClassID: c.ID, SessionNumber: 1, Date: *dayVN(1), StartTime: "09:00", EndTime: "10:00", Status: model.ClassSessionStatus("cancelled")})
		mustCreate(t, f.db, &model.ClassSession{ClassID: c.ID, SessionNumber: 2, Date: *dayVN(60), StartTime: "14:00", EndTime: "15:00"})
		mustCreate(t, f.db, &model.ClassSession{ClassID: c.ID, SessionNumber: 3, Date: *dayVN(61), StartTime: "08:00", EndTime: "09:00"})
		if got := nextOf(c); got == nil || got.Date != dayVN(60).Format(dateLayout) || got.Start != "14:00" {
			t.Errorf("next_session = %+v, muốn buổi +60 ngày 14:00", got)
		}
	})

	t.Run("chỉ còn buổi hôm nay đã qua giờ: rơi về lịch định kỳ thay vì null", func(t *testing.T) {
		c := f.class(course, "Buổi hôm nay đã qua")
		mustCreate(t, f.db, &model.ClassSession{ClassID: c.ID, SessionNumber: 1, Date: *dayVN(0), StartTime: "00:00", EndTime: "00:01"})
		dow := int(today.AddDate(0, 0, 2).Weekday())
		mustCreate(t, f.db, &model.ClassSchedule{ClassID: c.ID, DayOfWeek: dow, StartTime: "19:00", EndTime: "21:00", EffectiveFrom: *dayVN(-7)})
		if got := nextOf(c); got == nil || got.Date != today.AddDate(0, 0, 2).Format(dateLayout) || got.Start != "19:00" {
			t.Errorf("next_session = %+v, muốn %s 19:00 từ lịch định kỳ", got, today.AddDate(0, 0, 2).Format(dateLayout))
		}
	})
}

// L7: tên giảng viên công khai không bao giờ rơi về user_name (tên đăng nhập).
func TestOpenClasses_TeacherNameNeverExposesUserName_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher := f.user("teacher") // fixture không đặt full_name
	course := f.course(teacher, "Khoá tên GV", 499000)
	c := f.class(course, "Lớp")
	f.teach(c, teacher)
	named := f.user("named")
	fn := "Nguyễn Văn A"
	f.db.Model(&named).Update("full_name", fn)
	mustCreate(t, f.db, &model.TeacherClass{TeacherID: named.ID, ClassID: c.ID, Role: "assistant"}) // lớp chỉ có một giảng viên chính

	list, err := f.sel.OpenClasses(context.Background(), course.ID, uuid.Nil)
	if err != nil || len(list) != 1 || len(list[0].Teachers) != 2 {
		t.Fatalf("OpenClasses: %+v, %v", list, err)
	}
	got := map[uuid.UUID]string{}
	for _, tc := range list[0].Teachers {
		got[tc.ID] = tc.FullName
	}
	if got[teacher.ID] != "Giáo viên" || strings.Contains(got[teacher.ID], teacher.UserName) || got[named.ID] != fn {
		t.Errorf("tên giảng viên = %v, muốn {Giáo viên, %s}", got, fn)
	}
}

// L3: khoá chưa xuất bản/ngừng bán không lộ tên lớp/khoá/chỗ qua lỗi chọn lớp.
func TestClassPick_UnpublishedCourse_NoLeak_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher := f.user("teacher")
	course := f.course(teacher, "Khoá nháp bí mật", 0)
	class := f.class(course, "Lớp bí mật", withMax(1))
	f.seat(class, 1) // đầy: trước đây lộ CLASS_FULL + tên
	f.db.Model(&course).Update("status", model.CourseStatusDraft)

	_, err := f.sel.ResolveClassPick(ctx, course.ID, class.ID)
	known := assertClassErr(t, err, 400, ClassNotOpenCode, "khoá nháp")
	for _, k := range []string{"course_title", "class_name"} {
		if _, leaked := known.Fields[k]; leaked {
			t.Errorf("lỗi lộ %s: %v", k, known.Fields)
		}
	}
	if strings.Contains(known.Message, "Lớp bí mật") || strings.Contains(known.Message, "Khoá nháp bí mật") {
		t.Errorf("thông điệp lộ tên: %q", known.Message)
	}

	if err := f.sel.EnsureCourseOpen(ctx, course.ID); !errors.Is(err, ErrCourseHidden) {
		t.Errorf("khoá nháp: EnsureCourseOpen = %v, muốn ErrCourseHidden", err)
	}
	if err := f.sel.EnsureCourseOpen(ctx, uuid.New()); !errors.Is(err, ErrCourseHidden) {
		t.Errorf("khoá không tồn tại: %v, muốn ErrCourseHidden", err)
	}
	f.db.Model(&course).Update("status", model.CourseStatusArchived)
	if err := f.sel.EnsureCourseOpen(ctx, course.ID); !errors.Is(err, ErrCourseNotForSale) {
		t.Errorf("khoá ngừng bán: %v, muốn ErrCourseNotForSale", err)
	}
	f.db.Model(&course).Update("status", model.CourseStatusPublished)
	if err := f.sel.EnsureCourseOpen(ctx, course.ID); err != nil {
		t.Errorf("khoá đã xuất bản: %v, muốn nil", err)
	}
}

// L8: lớp không gắn khoá, giáo viên thêm tay: học viên vẫn được báo (câu không nhắc khoá).
func TestManualEnroll_ClassWithoutCourse_StillNotifies_Postgres(t *testing.T) {
	f := newCSFixture(t)
	student := f.user("student")
	class := model.Class{Name: "Lớp lẻ", Status: "active"}
	mustCreate(t, f.db, &class)
	f.sel.NotifyStudentJoinedClass(context.Background(), student.ID, &class)

	ns := f.notices(student.ID)
	if len(ns) != 1 {
		t.Fatalf("học viên nhận %d thông báo, muốn 1", len(ns))
	}
	wantContent(t, ns[0], "Bạn đã được xếp vào lớp Lớp lẻ")
	if ns[0].ReferenceType == nil || *ns[0].ReferenceType != "class" || *ns[0].ReferenceID != class.ID {
		t.Errorf("reference = %v/%v, muốn class/%s", ns[0].ReferenceType, ns[0].ReferenceID, class.ID)
	}
}

func TestMyClassInCourse_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher, me, other := f.user("teacher"), f.user("me"), f.user("other")
	course, otherCourse := f.course(teacher, "Khoá của tôi", 0), f.course(teacher, "Khoá khác", 0)

	if got, err := f.sel.MyClassInCourse(ctx, me.ID, course.ID); err != nil || got != nil {
		t.Fatalf("chưa có lớp: %+v, %v, muốn nil", got, err)
	}

	old, recent := f.class(course, "Lớp cũ"), f.class(course, "Lớp mới", startsOn(-30), endsOn(-1))
	dropped, deleted := f.class(course, "Lớp đã bỏ"), f.class(course, "Lớp bị xoá")
	foreign := f.class(otherCourse, "Lớp khoá khác")
	t0 := time.Now().Add(-48 * time.Hour)
	mustCreate(t, f.db, &model.StudentClass{StudentID: me.ID, ClassID: old.ID, Status: "active", EnrolledAt: t0})
	mustCreate(t, f.db, &model.StudentClass{StudentID: me.ID, ClassID: recent.ID, Status: "active", EnrolledAt: t0.Add(24 * time.Hour)})
	mustCreate(t, f.db, &model.StudentClass{StudentID: me.ID, ClassID: dropped.ID, Status: "dropped", EnrolledAt: t0.Add(36 * time.Hour)})
	mustCreate(t, f.db, &model.StudentClass{StudentID: me.ID, ClassID: deleted.ID, Status: "active", EnrolledAt: t0.Add(40 * time.Hour)})
	mustCreate(t, f.db, &model.StudentClass{StudentID: me.ID, ClassID: foreign.ID, Status: "active", EnrolledAt: t0.Add(44 * time.Hour)})
	mustCreate(t, f.db, &model.StudentClass{StudentID: other.ID, ClassID: old.ID, Status: "active"})
	f.db.Delete(&deleted)

	got, err := f.sel.MyClassInCourse(ctx, me.ID, course.ID)
	if err != nil || got == nil {
		t.Fatalf("MyClassInCourse: %+v, %v", got, err)
	}
	if got.ClassID != recent.ID || got.ClassName != "Lớp mới" || got.Status != "active" || !got.IsEnded {
		t.Errorf("= %+v, muốn lớp mới nhất đang học (đã kết thúc, is_ended=true), bỏ qua dropped/xoá mềm/khoá khác", got)
	}
	if got, err := f.sel.MyClassInCourse(ctx, other.ID, otherCourse.ID); err != nil || got != nil {
		t.Errorf("người khác trong khoá khác: %+v, %v, muốn nil", got, err)
	}
	if got, err := f.sel.MyClassInCourse(ctx, me.ID, uuid.New()); err != nil || got != nil {
		t.Errorf("khoá không tồn tại: %+v, %v, muốn nil (không lộ gì)", got, err)
	}
}
