package service

// Khoá phí sàn trên đường quyền của chủ tổ chức (04/12): kiểm quyền trước (404), rồi lớp / tổ chức của đối tác hết hạn
// -> 403 PLATFORM_FEE_EXPIRED, như classAccessAsAdmin. Giảng viên quản lý bài trực tiếp không đi qua nhánh này.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// manageLockGate: cổng phí sàn giả khoá đúng các lớp / tổ chức cho trước. AssignmentLocked nhất quán với ClassLocked như
// PlatformFeeLock thật: bài bị khoá khi lớp của bài (class_id, hoặc lớp của phiên live) bị khoá — tra lớp qua db.
type manageLockGate struct {
	db      *gorm.DB
	classes map[uuid.UUID]bool
	orgs    map[uuid.UUID]bool
}

func (g manageLockGate) CourseLocked(context.Context, uuid.UUID) bool     { return false }
func (g manageLockGate) ClassLocked(_ context.Context, id uuid.UUID) bool { return g.classes[id] }
func (g manageLockGate) AssignmentLocked(ctx context.Context, id uuid.UUID) bool {
	classID, err := repository.NewAssignmentManageRepository(g.db).AssignmentClassID(ctx, id)
	return err == nil && classID != nil && g.classes[*classID]
}
func (g manageLockGate) SessionLocked(context.Context, uuid.UUID) bool { return false }
func (g manageLockGate) TeacherLocked(context.Context, uuid.UUID) bool { return false }
func (g manageLockGate) LearnerCourseLocked(context.Context, uuid.UUID, uuid.UUID) bool {
	return false
}
func (g manageLockGate) OwnerLocked(_ context.Context, ownerType string, id uuid.UUID) (bool, *time.Time) {
	return ownerType == model.PlatformFeeTargetOrg && g.orgs[id], nil
}

// manageOrgAuthz: managers[user] = tổ chức user có vai trong đó. perms[user] (tuỳ chọn) = các quyền tổ chức user có ở đó;
// user không có trong perms thì có mọi quyền (như ORG_OWNER).
type manageOrgAuthz struct {
	managers map[uuid.UUID]uuid.UUID
	perms    map[uuid.UUID][]string
}

func (a manageOrgAuthz) IsSystemAdmin(context.Context, uuid.UUID) (bool, error) { return false, nil }
func (a manageOrgAuthz) HasAnyOrgRolePermission(_ context.Context, userID, orgID uuid.UUID, perms ...string) (bool, error) {
	org, ok := a.managers[userID]
	if !ok || org != orgID {
		return false, nil
	}
	granted, limited := a.perms[userID]
	if !limited {
		return true, nil
	}
	for _, p := range granted {
		for _, want := range perms {
			if p == want {
				return true, nil
			}
		}
	}
	return false, nil
}

func TestAssignmentManagePartnerLock_OrgOwnerPaths(t *testing.T) {
	e := newManageEnv(t)
	now := time.Now()
	orgOwner, otherOwner := e.f.user("lock-owner"), e.f.user("lock-b-owner")
	orgA, orgB := orgOwnerOf(t, e, orgOwner), orgOwnerOf(t, e, otherOwner)
	e.f.db.Model(&model.Class{}).Where("id IN ?", []uuid.UUID{e.class.ID, e.class2.ID}).Update("organization_id", orgA)
	e.f.db.Model(&model.Class{}).Where("id = ?", e.otherClass.ID).Update("organization_id", orgB)
	classRepo, courseRepo := repository.NewClassRepository(e.f.db), repository.NewCourseRepository(e.f.db)
	e.assignments.SetOrgAccess(NewClassOrgAccess(classRepo, courseRepo, manageOrgAuthz{managers: map[uuid.UUID]uuid.UUID{orgOwner.ID: orgA}}))

	a := e.assignment(t, model.Assignment{Title: "Lock A", IsPublished: true, EndTime: tptr(now.Add(-48 * time.Hour))})
	b := e.assignment(t, model.Assignment{Title: "Lock B", ClassID: &e.otherClass.ID, IsPublished: true, EndTime: tptr(now.Add(-48 * time.Hour))})

	// Tổ chức A và mọi lớp (kể cả lớp của tổ chức B) đang khoá.
	locked := WithPartnerGate(context.Background(), manageLockGate{
		db:      e.f.db,
		classes: map[uuid.UUID]bool{e.class.ID: true, e.class2.ID: true, e.otherClass.ID: true},
		orgs:    map[uuid.UUID]bool{orgA: true, orgB: true},
	})

	// Ghi qua vai chủ tổ chức trên lớp bị khoá: 403 PLATFORM_FEE_EXPIRED.
	if _, err := e.svc.Remind(locked, a.ID, orgOwner.ID, false, dto.RemindAssignmentDTO{}); !errors.Is(err, ErrPartnerFeeExpiredManage) {
		t.Fatalf("chủ tổ chức nhắc nộp khi khoá: err=%v", err)
	}
	if _, err := e.svc.Close(locked, a.ID, orgOwner.ID, false); !errors.Is(err, ErrPartnerFeeExpiredManage) {
		t.Fatalf("chủ tổ chức đóng bài khi khoá: err=%v", err)
	}
	// Quyết định 04/12: lớp khoá là CHỈ ĐỌC với vai tổ chức — đọc qua vai tổ chức vẫn được.
	if _, err := e.svc.Reminders(locked, a.ID, orgOwner.ID, false); err != nil {
		t.Fatalf("chủ tổ chức đọc lịch sử nhắc khi khoá (chỉ đọc): err=%v", err)
	}
	// Kiểm quyền trước khoá: bài của tổ chức khác vẫn 404, không lộ là lớp đang khoá.
	if _, err := e.svc.Close(locked, b.ID, orgOwner.ID, false); !errors.Is(err, errManageAssignmentNotFound) {
		t.Fatalf("bài tổ chức B khi khoá: err=%v, muốn 404", err)
	}
	// scope=org: tổ chức đang khoá -> vẫn liệt kê nhưng không ghi qua vai tổ chức; không phải chủ vẫn 403 ERR_FORBIDDEN.
	if sc, err := e.svc.ResolveOrgScope(locked, orgOwner.ID, &orgA); err != nil || sc.OrgID == nil || sc.CanWrite {
		t.Fatalf("scope=org khi tổ chức khoá = %+v err=%v, muốn chỉ đọc", sc, err)
	}
	if _, err := e.svc.ResolveOrgScope(locked, orgOwner.ID, &orgB); !errors.Is(err, errOrgScopeDenied) {
		t.Fatalf("scope tổ chức không làm chủ khi khoá: err=%v", err)
	}
	// Giảng viên quản lý bài trực tiếp không đi nhánh vai tổ chức (khoá theo vai TEACHER ở middleware).
	if _, err := e.svc.Reminders(locked, a.ID, e.owner.ID, false); err != nil {
		t.Fatalf("giảng viên chủ bài đọc lịch sử nhắc: %v", err)
	}

	// Nhân bản: bài gốc mở, lớp đích (tổ chức A) bị khoá, quyền đích đến từ vai chủ tổ chức -> 403.
	targetOnly := WithPartnerGate(context.Background(), manageLockGate{db: e.f.db, classes: map[uuid.UUID]bool{e.class2.ID: true}})
	if _, err := e.svc.Duplicate(targetOnly, a.ID, orgOwner.ID, false, dto.DuplicateAssignmentDTO{ClassID: e.class2.ID.String()}); !errors.Is(err, ErrPartnerFeeExpiredManage) {
		t.Fatalf("nhân bản sang lớp khoá qua vai chủ tổ chức: err=%v", err)
	}

	// Hết khoá: cùng thao tác chạy bình thường.
	open := WithPartnerGate(context.Background(), manageLockGate{db: e.f.db})
	if _, err := e.svc.Remind(open, a.ID, orgOwner.ID, false, dto.RemindAssignmentDTO{}); err != nil {
		t.Fatalf("chủ tổ chức nhắc nộp khi hết khoá: %v", err)
	}
	if _, err := e.svc.Reminders(open, a.ID, orgOwner.ID, false); err != nil {
		t.Fatalf("chủ tổ chức đọc lịch sử nhắc khi hết khoá: %v", err)
	}
	scope, err := e.svc.ResolveOrgScope(open, orgOwner.ID, &orgA)
	if err != nil {
		t.Fatal(err)
	}
	if list, err := e.svc.ListAssignments(open, orgOwner.ID, TeacherAssignmentQuery{Scope: scope}); err != nil || list.Total != 1 {
		t.Fatalf("danh sách scope=org khi hết khoá: %+v err=%v", list, err)
	}
	if _, err := e.svc.Duplicate(open, a.ID, orgOwner.ID, false, dto.DuplicateAssignmentDTO{ClassID: e.class2.ID.String()}); err != nil {
		t.Fatalf("nhân bản khi hết khoá: %v", err)
	}
}
