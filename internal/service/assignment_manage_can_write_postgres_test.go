package service

// can_write của GET /assignments/:id/stats: thống kê theo quyền đọc, can_write = người gọi qua authorizeWrite. Postgres thật.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestAssignmentManageStats_CanWrite(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	orgOwner, orgAdmin := e.f.user("cw-owner"), e.f.user("cw-admin")
	orgA := orgOwnerOf(t, e, orgOwner)
	e.f.db.Model(&model.Class{}).Where("id = ?", e.class.ID).Update("organization_id", orgA)
	classRepo, courseRepo := repository.NewClassRepository(e.f.db), repository.NewCourseRepository(e.f.db)
	// orgAdmin xem được lớp của tổ chức A (ORG_CLASSES_VIEW, đọc được bài) nhưng không có ORG_ASSIGNMENTS_MANAGE.
	e.assignments.SetOrgAccess(NewClassOrgAccess(classRepo, courseRepo,
		manageOrgAuthz{managers: map[uuid.UUID]uuid.UUID{orgOwner.ID: orgA, orgAdmin.ID: orgA},
			perms: map[uuid.UUID][]string{orgAdmin.ID: {"ORG_CLASSES_VIEW"}}}))

	a := e.assignment(t, model.Assignment{Title: "CW", IsPublished: true, EndTime: tptr(time.Now().Add(-time.Hour))})

	for _, tc := range []struct {
		name string
		user uuid.UUID
		want bool
	}{
		{"giảng viên quản lý bài", e.owner.ID, true},
		{"chủ tổ chức", orgOwner.ID, true},
		{"chỉ xem lớp tổ chức (không có ORG_ASSIGNMENTS_MANAGE)", orgAdmin.ID, false},
	} {
		stats, err := e.svc.Stats(ctx, a.ID, tc.user, false)
		if err != nil {
			t.Fatalf("%s: Stats err=%v", tc.name, err)
		}
		if stats.Assignment.CanWrite != tc.want || stats.Assignment.ID != a.ID {
			t.Errorf("%s: can_write=%v, muốn %v", tc.name, stats.Assignment.CanWrite, tc.want)
		}
	}

	// Lớp khoá phí sàn: đường ghi của chủ tổ chức bị chặn -> can_write=false (không phải lỗi). Đường đọc qua vai tổ chức vẫn
	// mở (quyết định 04/12: lớp khoá chỉ đọc với vai tổ chức) nên Stats trả về với can_write=false; giảng viên quản lý bài vẫn
	// can_write=true.
	locked := WithPartnerGate(ctx, manageLockGate{db: e.f.db, classes: map[uuid.UUID]bool{e.class.ID: true}})
	if e.svc.canWrite(locked, a.ID, orgOwner.ID, false) {
		t.Error("chủ tổ chức khi khoá: can_write=true, muốn false")
	}
	if stats, err := e.svc.Stats(locked, a.ID, orgOwner.ID, false); err != nil || stats.Assignment.CanWrite {
		t.Errorf("Stats chủ tổ chức khi khoá: %+v err=%v, muốn đọc được, can_write=false", stats, err)
	}
	if stats, err := e.svc.Stats(locked, a.ID, e.owner.ID, false); err != nil || !stats.Assignment.CanWrite {
		t.Errorf("giảng viên khi khoá: %+v err=%v", stats, err)
	}
	// Không có quyền ghi lẫn đọc: canWrite trả false (404/403 nuốt lại).
	if e.svc.canWrite(ctx, a.ID, e.stranger.ID, false) {
		t.Error("người lạ: can_write=true")
	}
	// Lỗi hạ tầng (truy vấn hỏng vì context đã huỷ): ghi log, false — không làm hỏng lần đọc.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if e.svc.canWrite(cancelled, a.ID, e.owner.ID, false) {
		t.Error("lỗi truy vấn: can_write=true, muốn false")
	}
}
