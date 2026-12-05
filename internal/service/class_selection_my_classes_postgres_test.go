package service

// Postgres thật: GET /me/classes liệt kê MỌI lớp học viên đang học — kể cả lớp không gắn khoá và hai lớp cùng khoá (dữ liệu cũ
// trước luật một lớp mỗi khoá) — và bỏ lớp đã rời/đã xoá. Trang "Lớp của tôi" từng dựng từ /courses/:id/my-class nên mất cả hai.

import (
	"context"
	"testing"
	"time"

	"study.com/v1/internal/model"
)

func TestClassSelection_MyClasses_LietKeMoiLopKeCaKhongGanKhoa_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher, student, other := f.user("teacher"), f.user("student"), f.user("other")
	course := f.course(teacher, "Khoá React", 0)
	older, newer := f.class(course, "Lớp React K12"), f.class(course, "Lớp React K13")
	ended := f.class(course, "Lớp đã qua", endsOn(-1))
	other2 := f.course(teacher, "Khoá khác", 0)
	droppedClass := f.class(other2, "Lớp đã rời")
	deletedClass := f.class(other2, "Lớp đã xoá")
	free := model.Class{Name: "Lớp danh bạ", Status: "active"} // không gắn khoá
	mustCreate(t, f.db, &free)
	now := time.Now()
	join := func(class model.Class, status string, at time.Time) {
		mustCreate(t, f.db, &model.StudentClass{StudentID: student.ID, ClassID: class.ID, Status: status, EnrolledAt: at})
	}
	join(older, "active", now.Add(-48*time.Hour))
	join(newer, "active", now.Add(-24*time.Hour)) // hai lớp cùng khoá
	join(ended, "active", now.Add(-72*time.Hour))
	join(free, "active", now.Add(-12*time.Hour))
	join(droppedClass, "dropped", now)
	join(deletedClass, "active", now)
	if err := f.db.Delete(&deletedClass).Error; err != nil {
		t.Fatal(err)
	}
	mustCreate(t, f.db, &model.StudentClass{StudentID: other.ID, ClassID: older.ID, Status: "active"})

	got, err := f.sel.MyClasses(ctx, student.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("có %d lớp, muốn 4 (2 lớp cùng khoá + lớp không khoá + lớp đã qua): %+v", len(got), got)
	}
	byID := map[string]int{}
	for i, c := range got {
		byID[c.ClassID.String()] = i
	}
	for _, c := range []model.Class{older, newer, ended, free} {
		if _, ok := byID[c.ID.String()]; !ok {
			t.Errorf("thiếu lớp %q", c.Name)
		}
	}
	// Mới tham gia trước.
	if got[0].ClassID != free.ID {
		t.Errorf("lớp đầu = %s, muốn lớp tham gia gần nhất (%s)", got[0].ClassName, free.Name)
	}
	if fr := got[byID[free.ID.String()]]; fr.CourseID != nil || fr.CourseTitle != nil {
		t.Errorf("lớp không gắn khoá không được có course_id/course_title: %+v", fr)
	}
	if nw := got[byID[newer.ID.String()]]; nw.CourseID == nil || *nw.CourseID != course.ID || nw.CourseTitle == nil || *nw.CourseTitle != "Khoá React" || nw.IsEnded {
		t.Errorf("lớp gắn khoá: %+v", nw)
	}
	if en := got[byID[ended.ID.String()]]; !en.IsEnded {
		t.Errorf("lớp đã qua ngày kết thúc phải is_ended: %+v", en)
	}
	// Người chưa học lớp nào nhận danh sách rỗng (không phải null).
	empty, err := f.sel.MyClasses(ctx, f.user("none").ID)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("chưa có lớp: %v, %v", empty, err)
	}
}
