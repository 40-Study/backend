package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// Chuyển quyền sở hữu tổ chức (GD0 B0d). Kiểm tra đọc trước khi gửi OTP và bước chuyển có khoá dùng CHUNG điều kiện ở đây,
// để "người nhận hợp lệ" lúc gửi mã và lúc xác nhận không lệch nhau.

// ErrOwnershipTransferStale: lúc xác nhận, tổ chức không còn hoạt động, người chuyển không còn là chủ, hoặc người nhận
// không còn hợp lệ (rời tổ chức, bị khoá, đã là chủ). Không đổi gì.
var ErrOwnershipTransferStale = errors.New("ownership transfer no longer valid")

// OwnershipTransferTarget: tình trạng của người nhận trong tổ chức (chỉ đọc).
type OwnershipTransferTarget struct {
	// Active: tài khoản tồn tại, chưa xoá, đang hoạt động.
	Active   bool
	Verified bool
	// Member: có ít nhất một bản gán vai active (vai còn sống) trong tổ chức.
	Member bool
	// Owner: đang là chủ tổ chức (bản gán ORG_OWNER đang hiệu lực).
	Owner bool
}

// Eligible: người nhận hợp lệ để nhận quyền sở hữu.
func (t OwnershipTransferTarget) Eligible() bool {
	return t.Active && t.Verified && t.Member && !t.Owner
}

// liveActiveOrgSQL: tổ chức chưa xoá mềm và status = active.
const liveActiveOrgSQL = `SELECT id FROM organizations WHERE id = ? AND deleted_at IS NULL AND status = 'active'`

// IsActiveOrgOwner: userID đang là chủ tổ chức (bản gán ORG_OWNER đang hiệu lực, cùng định nghĩa với chặn chủ cuối cùng)
// của orgID. Không xét tổ chức còn hoạt động; người gọi tự kiểm.
func (r *UserOrganizationRoleRepository) IsActiveOrgOwner(ctx context.Context, orgID, userID uuid.UUID) (bool, error) {
	owners, err := activeOrgOwners(r.db.WithContext(ctx), orgID)
	if err != nil {
		return false, err
	}
	for _, o := range owners {
		if o.UserID == userID {
			return true, nil
		}
	}
	return false, nil
}

// OwnershipTransferTargetStatus đọc tình trạng của userID trong orgID để làm người nhận quyền sở hữu.
func (r *UserOrganizationRoleRepository) OwnershipTransferTargetStatus(ctx context.Context, orgID, userID uuid.UUID) (OwnershipTransferTarget, error) {
	return transferTargetStatus(r.db.WithContext(ctx), orgID, userID)
}

func transferTargetStatus(db *gorm.DB, orgID, userID uuid.UUID) (OwnershipTransferTarget, error) {
	var row struct {
		Active   bool
		Verified bool
		Member   bool
	}
	err := db.Raw(`SELECT (u.deleted_at IS NULL AND u.is_active) AS active, u.is_verified AS verified,
  EXISTS (SELECT 1 FROM user_organization_roles uor
    JOIN roles r ON r.id = uor.role_id AND r.deleted_at IS NULL AND r.status = ?
    WHERE uor.user_id = u.id AND uor.organization_id = ? AND uor.status = 'active' AND uor.deleted_at IS NULL) AS member
FROM users u WHERE u.id = ?`, model.RoleStatusActive, orgID, userID).Scan(&row).Error
	if err != nil {
		return OwnershipTransferTarget{}, err
	}
	out := OwnershipTransferTarget{Active: row.Active, Verified: row.Verified, Member: row.Member}
	owners, err := activeOrgOwners(db, orgID)
	if err != nil {
		return OwnershipTransferTarget{}, err
	}
	for _, o := range owners {
		if o.UserID == userID {
			out.Owner = true
		}
	}
	return out, nil
}

// TransferOrgOwnership chuyển quyền sở hữu orgID từ fromUserID sang toUserID trong MỘT transaction:
//  1. khoá dòng chủ tổ chức (lockOrgOwnerRows, cùng thứ tự khoá với thu hồi vai và xoá tài khoản), rồi giữ khoá chia sẻ
//     dòng tổ chức (xoá/đổi trạng thái tổ chức song song phải chờ) và kiểm tổ chức còn hoạt động;
//  2. kiểm lại: người chuyển
//     vẫn là chủ, người nhận vẫn hợp lệ (đang hoạt động, đã xác minh email, là thành viên, chưa là chủ);
//  3. gán (hoặc bật lại) vai ORG_OWNER cho người nhận; thu hồi mọi bản gán ORG_OWNER của người chuyển; keepAsAdmin thì gán
//     (hoặc bật lại) vai ORG_ADMIN cho người chuyển. Các vai khác của hai người giữ nguyên;
//  4. đọc lại: tổ chức phải còn ít nhất một chủ và người nhận là chủ, nếu không thì huỷ cả transaction (ErrLastOrgOwner).
//
// Điều kiện không còn đúng ở bước 1-2: ErrOwnershipTransferStale, không đổi gì.
func (r *UserOrganizationRoleRepository) TransferOrgOwnership(ctx context.Context, orgID, fromUserID, toUserID uuid.UUID, keepAsAdmin bool) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Review M1: khoá chia sẻ dòng users của hai người (thứ tự id cố định) TRƯỚC khoá dòng chủ, cùng thứ tự với
		// DeactivateUnlessSoleOwner (users rồi dòng chủ). Xoá/khoá tài khoản một trong hai người phải chờ transaction này.
		var lockedUsers []uuid.UUID
		if err := tx.Raw(`SELECT id FROM users WHERE id IN ? ORDER BY id FOR SHARE`, []uuid.UUID{fromUserID, toUserID}).Scan(&lockedUsers).Error; err != nil {
			return err
		}
		// Thứ tự khoá như xoá mềm tổ chức (OrganizationRepository.Delete: dòng chủ tổ chức trước, dòng tổ chức sau) để hai bên không khoá chéo nhau.
		if err := lockOrgOwnerRows(tx, []uuid.UUID{orgID}); err != nil {
			return err
		}
		var live []uuid.UUID
		if err := tx.Raw(liveActiveOrgSQL+` FOR SHARE`, orgID).Scan(&live).Error; err != nil {
			return err
		}
		if len(live) == 0 {
			return ErrOwnershipTransferStale
		}
		owners, err := activeOrgOwners(tx, orgID)
		if err != nil {
			return err
		}
		fromIsOwner := false
		for _, o := range owners {
			if o.UserID == fromUserID {
				fromIsOwner = true
			}
		}
		if !fromIsOwner {
			return ErrOwnershipTransferStale
		}
		target, err := transferTargetStatus(tx, orgID, toUserID)
		if err != nil {
			return err
		}
		if !target.Eligible() {
			return ErrOwnershipTransferStale
		}

		ownerRoleID, err := orgDefaultRoleID(tx, orgID, OrgOwnerRoleName)
		if err != nil {
			return err
		}
		now := time.Now()
		if err := activateOrgRole(tx, toUserID, ownerRoleID, orgID, fromUserID, now); err != nil {
			return err
		}
		// Thu hồi mọi bản gán ORG_OWNER của người chuyển trong tổ chức (cùng điều kiện tên vai với activeOrgOwnersSQL).
		if err := tx.Exec(`UPDATE user_organization_roles uor SET status = ?, revoked_by = ?, revoked_at = ?, updated_at = ?
FROM roles r
WHERE r.id = uor.role_id AND upper(btrim(r.name)) = 'ORG_OWNER'
  AND uor.organization_id = ? AND uor.user_id = ? AND uor.status = 'active' AND uor.deleted_at IS NULL`,
			model.UserOrgRoleStatusInactive, fromUserID, now, now, orgID, fromUserID).Error; err != nil {
			return err
		}
		if keepAsAdmin {
			adminRoleID, err := orgDefaultRoleID(tx, orgID, OrgAdminRoleName)
			if err != nil {
				return err
			}
			if err := activateOrgRole(tx, fromUserID, adminRoleID, orgID, fromUserID, now); err != nil {
				return err
			}
		}

		// activeOrgOwners chỉ tính tài khoản đang hoạt động: người nhận bị khoá giữa chừng thì không thành chủ -> huỷ.
		after, err := activeOrgOwners(tx, orgID)
		if err != nil {
			return err
		}
		toIsOwner := false
		for _, o := range after {
			if o.UserID == toUserID {
				toIsOwner = true
			}
		}
		if len(after) == 0 || !toIsOwner {
			return ErrLastOrgOwner
		}
		return nil
	})
}

// orgDefaultRoleID: vai mặc định tên name (đang hoạt động, chưa xoá) của tổ chức; nhiều vai trùng tên thì lấy vai cũ nhất.
func orgDefaultRoleID(tx *gorm.DB, orgID uuid.UUID, name string) (uuid.UUID, error) {
	var role model.Role
	err := tx.Where("organization_id = ? AND upper(btrim(name)) = ? AND status = ?", orgID, strings.ToUpper(strings.TrimSpace(name)), model.RoleStatusActive).
		Order("created_at, id").First(&role).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return uuid.Nil, ErrOwnershipTransferStale
	}
	return role.ID, err
}

// activateOrgRole: bản gán (user, role, org) thành active. Unique index idx_uor_user_role_org tính cả dòng đã xoá mềm nên
// tìm cả dòng đã xoá/thu hồi để bật lại thay vì tạo mới.
func activateOrgRole(tx *gorm.DB, userID, roleID, orgID, grantedBy uuid.UUID, now time.Time) error {
	var existing model.UserOrganizationRole
	err := tx.Unscoped().Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("user_id = ? AND role_id = ? AND organization_id = ?", userID, roleID, orgID).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return tx.Create(&model.UserOrganizationRole{
			UserID: userID, RoleID: roleID, OrganizationID: orgID,
			GrantedAt: now, GrantedBy: &grantedBy, Status: model.UserOrgRoleStatusActive,
		}).Error
	}
	if err != nil {
		return err
	}
	if existing.Status == model.UserOrgRoleStatusActive && !existing.DeletedAt.Valid {
		return nil
	}
	return tx.Unscoped().Model(&model.UserOrganizationRole{}).Where("id = ?", existing.ID).Updates(map[string]any{
		"status": model.UserOrgRoleStatusActive, "deleted_at": nil, "revoked_by": nil, "revoked_at": nil,
		"granted_at": now, "granted_by": grantedBy, "updated_at": now,
	}).Error
}

// OrgDefaultRoleExists: tổ chức có vai mặc định tên name (đang hoạt động, chưa xoá; cùng cách so tên với bước chuyển).
func (r *UserOrganizationRoleRepository) OrgDefaultRoleExists(ctx context.Context, orgID uuid.UUID, name string) (bool, error) {
	_, err := orgDefaultRoleID(r.db.WithContext(ctx), orgID, name)
	if errors.Is(err, ErrOwnershipTransferStale) {
		return false, nil
	}
	return err == nil, err
}

// ActiveOrgOwnerIDs: chủ tổ chức đang hiệu lực của orgID (để gửi thông báo).
func (r *UserOrganizationRoleRepository) ActiveOrgOwnerIDs(ctx context.Context, orgID uuid.UUID) ([]uuid.UUID, error) {
	owners, err := activeOrgOwners(r.db.WithContext(ctx), orgID)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(owners))
	for _, o := range owners {
		ids = append(ids, o.UserID)
	}
	return ids, nil
}
