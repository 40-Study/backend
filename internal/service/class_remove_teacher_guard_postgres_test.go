package service

import (
	"context"
	"errors"
	"testing"

	"study.com/v1/internal/model"
)

// Discord #5 (Postgres thật): giảng viên không tự gỡ được chính mình; người tạo lớp chỉ admin/quản lý tổ chức gỡ được
// và chỉ khi lớp còn giảng viên chính khác. Bỏ ensureTeacherRemovable khỏi RemoveTeacherFromClass -> test ĐỎ.
func TestRemoveTeacherFromClass_ChanTuGoVaGoNguoiTaoLop(t *testing.T) {
	ctx := context.Background()

	t.Run("nguoi tao lop tu go chinh minh", func(t *testing.T) {
		e := newS4ClassEnv(t)
		if err := e.f.db.Create(&model.TeacherClass{TeacherID: e.creator.ID, ClassID: e.class.ID, Role: "primary"}).Error; err != nil {
			t.Fatal(err)
		}
		err := e.svc.RemoveTeacherFromClass(ctx, e.class.ID, e.creator.ID, e.creator.ID, false)
		if !errors.Is(err, ErrClassTeacherCannotRemoveSelf) {
			t.Fatalf("err=%v, muon ErrClassTeacherCannotRemoveSelf", err)
		}
		if !e.isTeacherOf(t, e.creator) {
			t.Error("nguoi tao lop da bi go")
		}
	})

	t.Run("admin tu go chinh minh", func(t *testing.T) {
		e := newS4ClassEnv(t)
		if err := e.f.db.Create(&model.TeacherClass{TeacherID: e.admin.ID, ClassID: e.class.ID, Role: "assistant"}).Error; err != nil {
			t.Fatal(err)
		}
		if err := e.svc.RemoveTeacherFromClass(ctx, e.class.ID, e.admin.ID, e.admin.ID, true); !errors.Is(err, ErrClassTeacherCannotRemoveSelf) {
			t.Fatalf("err=%v, muon ErrClassTeacherCannotRemoveSelf", err)
		}
	})

	t.Run("chu khoa go nguoi tao lop", func(t *testing.T) {
		e := newS4ClassEnv(t)
		if err := e.f.db.Create(&model.TeacherClass{TeacherID: e.creator.ID, ClassID: e.class.ID, Role: "primary"}).Error; err != nil {
			t.Fatal(err)
		}
		err := e.svc.RemoveTeacherFromClass(ctx, e.class.ID, e.creator.ID, e.owner.ID, false)
		if !errors.Is(err, ErrClassOwnerCannotBeRemoved) {
			t.Fatalf("err=%v, muon ErrClassOwnerCannotBeRemoved", err)
		}
		if !e.isTeacherOf(t, e.creator) {
			t.Error("nguoi tao lop da bi go")
		}
	})

	t.Run("admin go nguoi tao lop khi con giang vien chinh khac", func(t *testing.T) {
		e := newS4ClassEnv(t) // coTeacher là giảng viên chính khác
		if err := e.f.db.Create(&model.TeacherClass{TeacherID: e.creator.ID, ClassID: e.class.ID, Role: "primary"}).Error; err != nil {
			t.Fatal(err)
		}
		if err := e.svc.RemoveTeacherFromClass(ctx, e.class.ID, e.creator.ID, e.admin.ID, true); err != nil {
			t.Fatalf("admin go nguoi tao lop (con GV chinh khac): %v", err)
		}
		if e.isTeacherOf(t, e.creator) {
			t.Error("nguoi tao lop chua bi go")
		}
	})

	t.Run("admin go nguoi tao lop la giang vien chinh duy nhat", func(t *testing.T) {
		e := newS4ClassEnv(t)
		if err := e.f.db.Where("class_id = ? AND teacher_id = ?", e.class.ID, e.coTeacher.ID).Delete(&model.TeacherClass{}).Error; err != nil {
			t.Fatal(err)
		}
		if err := e.f.db.Create(&model.TeacherClass{TeacherID: e.creator.ID, ClassID: e.class.ID, Role: "primary"}).Error; err != nil {
			t.Fatal(err)
		}
		err := e.svc.RemoveTeacherFromClass(ctx, e.class.ID, e.creator.ID, e.admin.ID, true)
		if !errors.Is(err, ErrClassOwnerCannotBeRemoved) {
			t.Fatalf("err=%v, muon ErrClassOwnerCannotBeRemoved", err)
		}
		if !e.isTeacherOf(t, e.creator) {
			t.Error("lop bi bo trong giang vien chinh")
		}
	})
}
