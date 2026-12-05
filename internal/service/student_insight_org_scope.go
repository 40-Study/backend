package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/apperr"
)

// Phạm vi tổ chức cho tính năng quản lý học viên (ORG-2.x): các route /organizations/:organization_id/students... dùng lại
// đúng logic của StudentInsightService nhưng gắn tổ chức vào ctx. Khi có phạm vi tổ chức, managedClassIDsOrg chỉ trả lớp của
// ĐÚNG tổ chức đó (qua quyền tổ chức), không cộng lớp cá nhân của người gọi (giảng viên đồng thời là nhân sự tổ chức không
// kéo dữ liệu lớp cá nhân vào màn tổ chức) và không cộng lớp của tổ chức khác. Dữ liệu học viên ở các route này vì vậy chỉ gồm
// những gì phát sinh trong tổ chức.

type insightOrgScopeKey struct{}

// WithInsightOrgScope: ctx giới hạn mọi truy vấn phạm vi lớp về tổ chức orgID.
func WithInsightOrgScope(ctx context.Context, orgID uuid.UUID) context.Context {
	return context.WithValue(ctx, insightOrgScopeKey{}, orgID)
}

// InsightOrgScopeOf: tổ chức của phạm vi trong ctx (ok=false: không có phạm vi tổ chức).
func InsightOrgScopeOf(ctx context.Context) (uuid.UUID, bool) { return insightOrgScopeOf(ctx) }

func insightOrgScopeOf(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(insightOrgScopeKey{}).(uuid.UUID)
	return id, ok && id != uuid.Nil
}

var (
	// ErrOrgStudentForbidden: người gọi không có quyền xem học viên ở tổ chức này (hoặc tổ chức không còn hoạt động).
	ErrOrgStudentForbidden = apperr.ForbiddenCode("ORG_STUDENT_FORBIDDEN", "Bạn không có quyền xem học viên của tổ chức này.")
	errOrgStudentNotFound  = apperr.NotFound("Không tìm thấy học viên trong tổ chức.")
	errOrgAlertForbidden   = apperr.ForbiddenCode("ORG_ALERT_FORBIDDEN", "Bạn không có quyền xử lý cảnh báo học viên của tổ chức này.")
)

// OrgStudentService: màn học viên của tổ chức. Mỗi hàm tự kiểm quyền tổ chức ở tầng service (orgAllows, kiểm tổ chức còn hoạt
// động) ngoài cổng RequireOrgAnyPermission của route: quản trị hệ thống không được nâng quyền (cùng luật StudentInsightService).
type OrgStudentService struct {
	insight *StudentInsightService
	db      *gorm.DB
}

func NewOrgStudentService(insight *StudentInsightService) *OrgStudentService {
	return &OrgStudentService{insight: insight, db: insight.db}
}

// requireOrgPerms: người gọi có một quyền trong perms ở tổ chức orgID (tổ chức còn hoạt động). Không thì sentinel.
func (o *OrgStudentService) requireOrgPerms(ctx context.Context, actorID, orgID uuid.UUID, deny error, perms []string) error {
	ok, err := orgAllows(ctx, o.insight.classRepo, o.insight.authz, actorID, &orgID, perms...)
	if err != nil {
		return err
	}
	if !ok {
		return deny
	}
	return nil
}

func (o *OrgStudentService) requireRead(ctx context.Context, actorID, orgID uuid.UUID) error {
	return o.requireOrgPerms(ctx, actorID, orgID, ErrOrgStudentForbidden, orgInsightReadPerms)
}

func (o *OrgStudentService) requireAlertWrite(ctx context.Context, actorID, orgID uuid.UUID) error {
	return o.requireOrgPerms(ctx, actorID, orgID, errOrgAlertForbidden, orgAlertWritePerms)
}

// hasCourseOrgColumn: xem StudentInsightService.hasCourseOrgColumn.
func (o *OrgStudentService) hasCourseOrgColumn(ctx context.Context) (bool, error) {
	return o.insight.hasCourseOrgColumn(ctx)
}

// hasCourseOrgColumn: courses.organization_id có trong DB không. Cột thuộc ORG-1.1 (khoá học của tổ chức); chưa có thì không
// khoá học nào thuộc tổ chức và học viên chỉ tính theo lớp / vai ORG_STUDENT. Chỉ nhớ kết quả "có" (đã thêm cột thì không
// mất; "chưa có" đọc lại để thấy cột ngay khi migration thêm). atomic.Bool: an toàn khi nhiều request đọc / ghi cùng lúc.
func (s *StudentInsightService) hasCourseOrgColumn(ctx context.Context) (bool, error) {
	if s.courseOrgColumn.Load() {
		return true, nil
	}
	var ok bool
	if err := s.db.WithContext(ctx).Raw(`SELECT EXISTS (SELECT 1 FROM information_schema.columns
  WHERE table_schema = current_schema() AND table_name = 'courses' AND column_name = 'organization_id')`).Scan(&ok).Error; err != nil {
		return false, fmt.Errorf("check courses.organization_id: %w", err)
	}
	if ok {
		s.courseOrgColumn.Store(true)
	}
	return ok, nil
}

// orgCourseIDsSQL: câu con trả id khoá học (chưa xoá) của tổ chức @org; rỗng khi chưa có cột organization_id.
func (o *OrgStudentService) orgCourseIDsSQL(ctx context.Context) (string, error) {
	has, err := o.hasCourseOrgColumn(ctx)
	if err != nil {
		return "", err
	}
	if !has {
		return `SELECT NULL::uuid AS id WHERE FALSE`, nil
	}
	return `SELECT oc.id FROM courses oc WHERE oc.organization_id = @org AND oc.deleted_at IS NULL`, nil
}

// classInOrg: lớp thuộc đúng tổ chức (chưa xoá). Không thì 404 (không dò được lớp của tổ chức khác).
func (o *OrgStudentService) classInOrg(ctx context.Context, orgID, classID uuid.UUID) error {
	var n int64
	if err := o.db.WithContext(ctx).Raw(`SELECT COUNT(*) FROM classes WHERE id = ? AND organization_id = ? AND deleted_at IS NULL`, classID, orgID).
		Scan(&n).Error; err != nil {
		return fmt.Errorf("check class org: %w", err)
	}
	if n == 0 {
		return errInsightClassNotFound
	}
	return nil
}
