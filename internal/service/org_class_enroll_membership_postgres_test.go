package service

import (
	"context"
	"errors"
	"testing"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Lớp tổ chức không gắn khoá: ô chọn và ghi danh chỉ nhận thành viên của tổ chức. Lớp gắn khoá giữ luật mua khoá (QA-B-10), không xét ở đây.
func TestOrgClassEnroll_CourselessClassOnlyTakesOrgMembers_Postgres(t *testing.T) {
	e := newR5ClassEnv(t)
	ctx := context.Background()
	sys := model.SystemRole{Name: "STUDENT", Status: "active"}
	mustCreate(t, e.db, &sys)
	for _, u := range []model.User{e.student, e.newStudent} {
		mustCreate(t, e.db, &model.UserSystemRole{UserID: u.ID, SystemRoleID: sys.ID, Status: model.UserSystemRoleStatusActive})
	}
	free := model.Class{Name: "lớp tổ chức không khoá", Status: "active", OrganizationID: &e.orgA.ID}
	mustCreate(t, e.db, &free)

	if got, err := e.classes.SearchEnrollableStudents(ctx, free.ID, e.ownerA.ID, false, ""); err != nil || len(got) != 0 {
		t.Fatalf("chưa ai là thành viên tổ chức: ứng viên=%+v err=%v, muốn rỗng", got, err)
	}
	_, err := e.classes.EnrollStudentToClass(ctx, free.ID, e.ownerA.ID, false, dto.EnrollStudentDTO{StudentID: e.newStudent.ID})
	if !errors.Is(err, ErrStudentNotOrgMember) {
		t.Fatalf("ghi danh người ngoài tổ chức: err=%v, muốn ErrStudentNotOrgMember", err)
	}
	if e.studentInClass(t, free, e.newStudent) {
		t.Fatal("bị chặn mà học viên vẫn vào lớp")
	}

	e.grant(e.newStudent, e.orgA, e.orgRole(e.orgA, "ORG_STUDENT"))
	got, err := e.classes.SearchEnrollableStudents(ctx, free.ID, e.ownerA.ID, false, "")
	if err != nil || len(got) != 1 || got[0].ID != e.newStudent.ID {
		t.Fatalf("sau khi vào tổ chức: ứng viên=%+v err=%v, muốn đúng new-student", got, err)
	}
	if _, err := e.classes.EnrollStudentToClass(ctx, free.ID, e.ownerA.ID, false, dto.EnrollStudentDTO{StudentID: e.newStudent.ID}); err != nil {
		t.Fatalf("ghi danh thành viên tổ chức: %v", err)
	}
}
