package seeds

// Seed danh bạ giáo viên (plan 261130 phase 01) trên Postgres THẬT trong schema tạm: chạy hai lần không nhân bản, và các ca
// (chỉ học lớp, phụ huynh cho phép / tắt liên hệ, học viên đã chặn) đi qua CHÍNH TeacherReachRepository mà guard + API dùng.

import (
	"testing"

	"study.com/v1/internal/database"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/testutil/pgtest"
)

func TestSeedDemoTeacherContacts_Postgres_IdempotentVaDungCaDanhBa(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	s := NewSeeder(db)
	for _, name := range []string{"SYSTEM_ADMIN", "TEACHER", "STUDENT", "PARENT"} {
		if err := db.Create(&model.SystemRole{Name: name, Status: "active"}).Error; err != nil {
			t.Fatalf("tạo role %s: %v", name, err)
		}
	}
	users, err := s.SeedDemoUsers()
	if err != nil {
		t.Fatalf("seed users: %v", err)
	}
	courses := seedDemoCoursesOnce(t, s, users)
	if err := s.SeedDemoClasses(users, courses); err != nil {
		t.Fatalf("seed classes: %v", err)
	}

	var firstUsers, firstLinks, firstClassRows int64
	for run := 1; run <= 2; run++ {
		if err := s.SeedDemoTeacherContacts(users); err != nil {
			t.Fatalf("lần %d: %v", run, err)
		}
		u, l, c := countRows(t, db, &model.User{}), countRows(t, db, &model.ParentStudentRelation{}), countRows(t, db, &model.StudentClass{})
		if run == 1 {
			firstUsers, firstLinks, firstClassRows = u, l, c
			continue
		}
		if u != firstUsers || l != firstLinks || c != firstClassRows {
			t.Errorf("lần 2 nhân bản: users %d→%d, links %d→%d, student_classes %d→%d", firstUsers, u, firstLinks, l, firstClassRows, c)
		}
	}

	var teacher, s6, s7, s8, s9, p2, p3 model.User
	for email, dst := range map[string]*model.User{"teacher1@demo.com": &teacher, "student6@demo.com": &s6, "student7@demo.com": &s7,
		"student8@demo.com": &s8, "student9@demo.com": &s9, "parent2@demo.com": &p2, "parent3@demo.com": &p3} {
		if err := db.Where("email = ?", email).First(dst).Error; err != nil {
			t.Fatalf("thiếu %s: %v", email, err)
		}
	}
	// Không ai trong ba học viên này ghi danh khoá nào: chỉ học lớp (đúng ca trước đây guard từ chối).
	var enrolled int64
	db.Model(&model.Enrollment{}).Where("user_id IN ?", []any{s6.ID, s7.ID, s8.ID, s9.ID}).Count(&enrolled)
	if enrolled != 0 {
		t.Errorf("student6/7/8 phải chỉ học lớp, nhưng có %d lượt ghi danh khoá", enrolled)
	}

	reach := repository.NewTeacherReachRepository(db)
	res, err := reach.ListContacts(t.Context(), teacher.ID, repository.TeacherContactFilter{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range res.Rows {
		got[r.UserName] = true
	}
	for _, name := range []string{"student6", "student7", "student8", "parent2"} {
		if !got[name] {
			t.Errorf("danh bạ teacher1 phải có %s", name)
		}
	}
	if got["student9"] {
		t.Error("student9 chỉ ở lớp cá nhân không khoá không tổ chức: không được hiện trong danh bạ")
	}
	if ok, err := reach.IsStudentOfTeacher(t.Context(), teacher.ID, s9.ID); err != nil || ok {
		t.Errorf("guard: student9 (lớp cá nhân) phải bị từ chối, nhận %v (lỗi %v)", ok, err)
	}
	if ok, err := reach.IsStudentOfTeacher(t.Context(), teacher.ID, s6.ID); err != nil || !ok {
		t.Errorf("guard: student6 (lớp tổ chức) phải được phép, nhận %v (lỗi %v)", ok, err)
	}
	// QA-B-10: mọi lớp gắn khoá của teacher1 không được chứa student6..9 (họ không ghi danh khoá nào).
	var inCourseClass int64
	db.Table("student_classes sc").Joins("JOIN classes cl ON cl.id = sc.class_id").
		Where("sc.student_id IN ? AND cl.course_id IS NOT NULL", []any{s6.ID, s7.ID, s8.ID, s9.ID}).Count(&inCourseClass)
	if inCourseClass != 0 {
		t.Errorf("student6..9 không được nằm trong lớp gắn khoá, có %d dòng", inCourseClass)
	}
	// Chạy lại phải khôi phục thành viên QA đã đổi tay về active (không idempotent nếu bỏ qua).
	if err := db.Model(&model.StudentClass{}).Where("student_id = ?", s6.ID).Update("status", "dropped").Error; err != nil {
		t.Fatal(err)
	}
	if err := s.SeedDemoTeacherContacts(users); err != nil {
		t.Fatalf("lần 3: %v", err)
	}
	if ok, err := reach.IsStudentOfTeacher(t.Context(), teacher.ID, s6.ID); err != nil || !ok {
		t.Errorf("seed phải đặt lại student6 về active, guard nhận %v (lỗi %v)", ok, err)
	}
	if got["parent3"] {
		t.Error("parent3 (can_contact_teachers=false) không được hiện trong danh bạ")
	}
	if ok, err := reach.IsParentOfTaughtStudent(t.Context(), teacher.ID, p3.ID); err != nil || ok {
		t.Errorf("guard: parent3 phải bị từ chối, nhận %v (lỗi %v)", ok, err)
	}
	if ok, err := reach.IsParentOfTaughtStudent(t.Context(), teacher.ID, p2.ID); err != nil || !ok {
		t.Errorf("guard: parent2 phải được phép, nhận %v (lỗi %v)", ok, err)
	}
	var blocks int64
	db.Model(&model.UserBlock{}).Where("blocker_id = ? AND blocked_id = ?", s8.ID, teacher.ID).Count(&blocks)
	if blocks != 1 {
		t.Errorf("student8 phải chặn teacher1 đúng 1 dòng, có %d", blocks)
	}
}
