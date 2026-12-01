package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// Discord #5 (Postgres thật, contract mobile): giảng viên tự gỡ chính mình khỏi LỚP CÁ NHÂN (organization_id NULL)
// bị chặn 403 PERSONAL_CLASS_SELF_REMOVAL; lớp tổ chức và gỡ người khác không đổi. Bỏ ensureTeacherRemovable khỏi
// RemoveTeacherFromClass -> ca chặn ĐỎ.
func TestRemoveTeacherFromClass_ChanTuGoKhoiLopCaNhan(t *testing.T) {
	ctx := context.Background()

	t.Run("nguoi tao lop ca nhan tu go chinh minh", func(t *testing.T) {
		e := newS4ClassEnv(t) // e.class không có organization_id: lớp cá nhân
		if err := e.f.db.Create(&model.TeacherClass{TeacherID: e.creator.ID, ClassID: e.class.ID, Role: "assistant"}).Error; err != nil {
			t.Fatal(err)
		}
		err := e.svc.RemoveTeacherFromClass(ctx, e.class.ID, e.creator.ID, e.creator.ID, false)
		if !errors.Is(err, ErrPersonalClassSelfRemoval) {
			t.Fatalf("err=%v, muon ErrPersonalClassSelfRemoval", err)
		}
		if !e.isTeacherOf(t, e.creator) {
			t.Error("giang vien da bi go khoi lop ca nhan")
		}
	})

	t.Run("nguoi tao lop ca nhan go giang vien khac van duoc", func(t *testing.T) {
		e := newS4ClassEnv(t)
		if err := e.svc.RemoveTeacherFromClass(ctx, e.class.ID, e.coTeacher.ID, e.creator.ID, false); err != nil {
			t.Fatalf("go giang vien khac: %v", err)
		}
	})

	t.Run("lop to chuc tu go chinh minh khong bi chan", func(t *testing.T) {
		e := newS4ClassEnv(t)
		org := model.Organization{Name: "BE-FIX-5 " + uuid.NewString()[:8]}
		if err := e.f.db.Create(&org).Error; err != nil {
			t.Fatal(err)
		}
		if err := e.f.db.Model(&model.Class{}).Where("id = ?", e.class.ID).Update("organization_id", org.ID).Error; err != nil {
			t.Fatal(err)
		}
		if err := e.f.db.Create(&model.TeacherClass{TeacherID: e.creator.ID, ClassID: e.class.ID, Role: "assistant"}).Error; err != nil {
			t.Fatal(err)
		}
		if err := e.svc.RemoveTeacherFromClass(ctx, e.class.ID, e.creator.ID, e.creator.ID, false); errors.Is(err, ErrPersonalClassSelfRemoval) {
			t.Fatalf("lop to chuc khong ap luat lop ca nhan, nhan %v", err)
		}
	})
}
