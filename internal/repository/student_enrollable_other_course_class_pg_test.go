package repository

// Ô chọn học viên để ghi danh không gợi ý người đang học một lớp khác của cùng khoá (luật một học viên một lớp mỗi khoá);
// lớp khác khoá, lớp đã xoá, và người đã rời lớp kia vẫn được gợi ý. Chạy SQL thật (schema tạm).

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/database"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

func TestSearchEnrollable_ExcludesStudentsInOtherClassOfSameCourse(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	token := "enr" + strings.ReplaceAll(uuid.NewString(), "-", "")[:10]
	mustCreate := func(v any) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	role := model.SystemRole{Name: "STUDENT", Status: "active"}
	if err := db.Where("name = ?", "STUDENT").FirstOrCreate(&role).Error; err != nil {
		t.Fatal(err)
	}
	owner := model.User{Email: "own-" + token + "@40study.test", PasswordHash: "x", UserName: "own" + token}
	mustCreate(&owner)
	mkStudent := func(key string) model.User {
		u := model.User{Email: key + "-" + token + "@40study.test", PasswordHash: "x", UserName: key + token}
		mustCreate(&u)
		mustCreate(&model.UserSystemRole{UserID: u.ID, SystemRoleID: role.ID, Status: model.UserSystemRoleStatusActive})
		return u
	}
	mkCourse := func() model.Course {
		c := model.Course{Title: "Khoá " + token, Slug: "k-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12], InstructorID: owner.ID}
		mustCreate(&c)
		return c
	}
	course, otherCourse := mkCourse(), mkCourse()
	mkClass := func(name string, c model.Course) model.Class {
		cl := model.Class{Name: name, CourseID: &c.ID, Status: "active"}
		mustCreate(&cl)
		return cl
	}
	target, sibling, elsewhere, deleted := mkClass("Đích", course), mkClass("Cùng khoá", course), mkClass("Khoá khác", otherCourse), mkClass("Đã xoá", course)
	if err := db.Delete(&deleted).Error; err != nil {
		t.Fatal(err)
	}

	free, inSibling, leftSibling, inElsewhere, inDeleted, inTarget := mkStudent("free"), mkStudent("sib"), mkStudent("left"), mkStudent("else"), mkStudent("del"), mkStudent("tgt")
	for _, u := range []model.User{free, inSibling, leftSibling, inElsewhere, inDeleted, inTarget} {
		mustCreate(&model.Enrollment{UserID: u.ID, CourseID: course.ID})
	}
	mustCreate(&model.StudentClass{StudentID: inSibling.ID, ClassID: sibling.ID, Status: "active"})
	mustCreate(&model.StudentClass{StudentID: leftSibling.ID, ClassID: sibling.ID, Status: "dropped", EnrolledAt: time.Now()})
	mustCreate(&model.StudentClass{StudentID: inElsewhere.ID, ClassID: elsewhere.ID, Status: "active"})
	mustCreate(&model.StudentClass{StudentID: inDeleted.ID, ClassID: deleted.ID, Status: "active"})
	mustCreate(&model.StudentClass{StudentID: inTarget.ID, ClassID: target.ID, Status: "active"})

	got, err := NewStudentRepository(db).SearchEnrollable(context.Background(), target.ID, &course.ID, nil, token, 50)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[uuid.UUID]bool{}
	for _, u := range got {
		ids[u.ID] = true
	}
	want := map[string]struct {
		u    model.User
		show bool
	}{
		"chưa ở lớp nào":                 {free, true},
		"đang học lớp cùng khoá":         {inSibling, false},
		"đã rời lớp cùng khoá":           {leftSibling, true},
		"đang học lớp của khoá khác":     {inElsewhere, true},
		"đang ở lớp cùng khoá đã bị xoá": {inDeleted, true},
		"đã ở chính lớp này":             {inTarget, false},
	}
	for name, w := range want {
		if ids[w.u.ID] != w.show {
			t.Errorf("%s: gợi ý=%v, muốn %v", name, ids[w.u.ID], w.show)
		}
	}
}
