package database

// Test Postgres THẬT cho migration cohort_for_courses_with_classes.go: chỉ khoá self_paced đang có lớp chưa lưu trữ và chưa xoá được đổi
// sang cohort; chạy lại không đổi gì. Bỏ lọc status, bỏ lọc deleted_at của lớp, hoặc bỏ điều kiện delivery_mode = 'self_paced'
// (đổi cả khoá cohort) thì test ĐỎ.

import (
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

func TestCohortForCoursesWithClasses_ChiDoiKhoaTuHocDangCoLop_ChayLaiKhongDoiGi(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	teacher := backfillUser(t, db, "teacher")

	newCourse := func(tag, mode string) model.Course {
		c := model.Course{InstructorID: teacher, Title: "QA-coh-" + tag, Slug: "qa-coh-" + tag + "-" + uuid.NewString()[:8], Status: "published"}
		if err := db.Create(&c).Error; err != nil {
			t.Fatalf("tạo khoá: %v", err)
		}
		if mode != model.CourseDeliveryModeSelfPaced {
			if err := db.Model(&model.Course{}).Where("id = ?", c.ID).Update("delivery_mode", mode).Error; err != nil {
				t.Fatal(err)
			}
		}
		return c
	}
	newClass := func(courseID uuid.UUID, status string) model.Class {
		c := model.Class{Name: "QA-coh-class-" + uuid.NewString()[:8], CourseID: &courseID, Status: "draft"}
		if err := db.Create(&c).Error; err != nil {
			t.Fatalf("tạo lớp: %v", err)
		}
		if status != "draft" {
			if err := db.Model(&model.Class{}).Where("id = ?", c.ID).Update("status", status).Error; err != nil {
				t.Fatal(err)
			}
		}
		return c
	}

	active := newCourse("active", model.CourseDeliveryModeSelfPaced)
	newClass(active.ID, "active")
	draft := newCourse("draft", model.CourseDeliveryModeSelfPaced)
	newClass(draft.ID, "draft")
	archivedOnly := newCourse("archived", model.CourseDeliveryModeSelfPaced)
	newClass(archivedOnly.ID, "archived")
	deletedClass := newCourse("deleted-class", model.CourseDeliveryModeSelfPaced)
	if err := db.Delete(&model.Class{}, "id = ?", newClass(deletedClass.ID, "active").ID).Error; err != nil {
		t.Fatal(err)
	}
	noClass := newCourse("no-class", model.CourseDeliveryModeSelfPaced)
	cohortNoClass := newCourse("cohort-no-class", model.CourseDeliveryModeCohort)

	run := func() int64 {
		t.Helper()
		res := db.Exec(cohortForCoursesWithClassesSQL)
		if res.Error != nil {
			t.Fatal(res.Error)
		}
		return res.RowsAffected
	}
	modeOf := func(c model.Course) string {
		var mode string
		db.Raw("SELECT delivery_mode FROM courses WHERE id = ?", c.ID).Scan(&mode)
		return mode
	}
	if got := run(); got != 2 {
		t.Fatalf("lần 1 đổi %d khoá, muốn 2 (lớp active và lớp draft)", got)
	}
	want := map[string]struct {
		c    model.Course
		mode string
	}{
		"lớp active":          {active, "cohort"},
		"lớp draft":           {draft, "cohort"},
		"chỉ lớp đã lưu trữ":  {archivedOnly, "self_paced"},
		"lớp đã xoá":          {deletedClass, "self_paced"},
		"không có lớp":        {noClass, "self_paced"},
		"cohort không có lớp": {cohortNoClass, "cohort"},
	}
	for name, w := range want {
		if got := modeOf(w.c); got != w.mode {
			t.Errorf("%s: delivery_mode=%s, muốn %s", name, got, w.mode)
		}
	}
	if got := run(); got != 0 {
		t.Errorf("lần 2 đổi %d khoá, muốn 0 (idempotent)", got)
	}
	// Qua RunPostMigrations như lúc API khởi động: cũng không đổi gì thêm.
	if err := runCohortForCoursesWithClasses(db); err != nil {
		t.Fatal(err)
	}
	for name, w := range want {
		if got := modeOf(w.c); got != w.mode {
			t.Errorf("sau lần chạy thứ ba, %s: delivery_mode=%s, muốn %s", name, got, w.mode)
		}
	}
}
