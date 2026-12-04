package repository

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// liveOrgOwnerSQL (GD0 B0b): userID đang giữ vai TÊN ORG_OWNER của chính tổ chức (role active, chưa xoá), bản gán active, tổ
// chức chưa xoá mềm và đang hoạt động. Dùng cho việc CHỈ chủ tổ chức được làm (service.isOrgOwner); quyền làm việc thường
// trong tổ chức đi theo quyền (service.orgAllows), không theo tên vai.
const liveOrgOwnerSQL = `SELECT EXISTS (
  SELECT 1 FROM user_organization_roles uor
  JOIN roles r ON r.id = uor.role_id AND r.deleted_at IS NULL AND r.status = ? AND r.name = ?
              AND r.organization_id = uor.organization_id
  JOIN organizations o ON o.id = uor.organization_id AND o.deleted_at IS NULL AND o.status = ?
  WHERE uor.user_id = ? AND uor.organization_id = ? AND uor.status = ? AND uor.deleted_at IS NULL)`

// IsLiveOrgOwner: userID là chủ (vai ORG_OWNER active) của tổ chức orgID còn sống và đang hoạt động.
func (r *UserOrganizationRoleRepository) IsLiveOrgOwner(ctx context.Context, orgID, userID uuid.UUID) (bool, error) {
	var ok bool
	err := r.db.WithContext(ctx).Raw(liveOrgOwnerSQL, model.RoleStatusActive, OrgOwnerRoleName, model.OrganizationStatusActive,
		userID, orgID, model.UserOrgRoleStatusActive).Scan(&ok).Error
	return ok, err
}
