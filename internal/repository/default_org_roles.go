package repository

import (
	"context"
	"database/sql"
	"fmt"
	"hash/fnv"
	"log"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/data"
	"study.com/v1/internal/model"
)

// QA-C-01 (261110): tổ chức mới chỉ có vai ORG_OWNER nên chủ tổ chức (và cả admin) không có vai nào để thêm giảng viên
// hay học viên vào tổ chức, kéo theo không gán được giảng viên vào lớp của tổ chức. Mỗi tổ chức có sẵn bộ vai mặc định.
//
// Quyền: chỉ quyền phạm vi tổ chức (data/permissions/org_owner_permissions.json) mới có nghĩa với org role
// (PermissionChecker lọc bỏ quyền khác), và đó đều là quyền QUẢN TRỊ tổ chức. Giảng viên và học viên không quản trị
// tổ chức nên vai của họ không mang quyền nào: là thành viên active là đủ để được gán dạy lớp của tổ chức
// (requireOrgMemberTeacher) hay học lớp; quyền dạy (COURSES_CREATE...) vẫn đến từ system role TEACHER.
//
// Tên vai CỐ Ý khác mã system role (ORG_TEACHER, không phải TEACHER): chọn org role lúc đăng nhập thì tên vai thành claim
// active_role, mà một số route chỉ kiểm claim này (vd /open-design đòi active_role == "TEACHER"). Đặt trùng tên thì chủ
// tổ chức gán vai cho một học viên là học viên đó vượt được cổng dành cho giảng viên đã được admin duyệt.
type defaultOrgRole struct {
	name        string
	description string
	permissions []string
}

// Tên vai mặc định của mỗi tổ chức. ORG_OWNER đã tồn tại trước QA-C-01, giữ tên. ORG_ADMIN/ORG_ACADEMIC/ORG_ACCOUNTANT
// (GD0, 04/12/2026) là vai làm việc cho tổ chức: không trùng tên vai hệ thống nên chọn làm active_role được, và không nằm
// trong danh sách miễn khoá phí sàn (middleware.platformFeeExemptOrgRoles).
const (
	OrgOwnerRoleName      = "ORG_OWNER"
	OrgAdminRoleName      = "ORG_ADMIN"
	OrgAcademicRoleName   = "ORG_ACADEMIC"
	OrgAccountantRoleName = "ORG_ACCOUNTANT"
	OrgTeacherRoleName    = "ORG_TEACHER"
	OrgStudentRoleName    = "ORG_STUDENT"
)

// Quyền của vai giáo vụ và kế toán (plan GD0). ORG_ADMIN có đủ quyền tổ chức như ORG_OWNER; việc chỉ chủ tổ chức được làm
// (chuyển quyền sở hữu, sửa vai ORG_OWNER) kiểm theo TÊN vai, không theo quyền.
var (
	orgAcademicPermissions = []string{
		"ORG_DASHBOARD_VIEW", "ORG_CATEGORIES_MANAGE", "COURSES_APPROVE_OWN_ORG", "ORG_COURSES_VIEW", "ORG_COURSES_MANAGE",
		"ORG_CLASSES_VIEW", "ORG_CLASSES_MANAGE", "ORG_ASSIGNMENTS_MANAGE", "ORG_SCHEDULE_MANAGE", "ORG_BRANCHES_MANAGE",
		"ORG_STUDENTS_VIEW", "ORG_STUDENTS_MANAGE", "TRACKING_VIEW_ORG_STUDENTS", "ORG_STUDENT_ALERTS_MANAGE",
		"ORG_LEAVE_APPROVE", "ORG_TIMESHEETS_VIEW", "ORG_STAFF_VIEW",
	}
	orgAccountantPermissions = []string{
		"ORG_DASHBOARD_VIEW", "ORG_FINANCE_VIEW", "ORG_PLATFORM_FEE_MANAGE", "REPORTS_VIEW_ORG", "ORG_STAFF_VIEW",
		"ORG_CONTRACTS_VIEW", "ORG_TIMESHEETS_VIEW",
	}
	// orgMembersManageCompatPermissions: trước GD0, ORG_MEMBERS_MANAGE là cổng quản lý lớp, bài tập, lịch, học viên, cảnh
	// báo và duyệt nghỉ của tổ chức. Vai tuỳ chỉnh đang mang ORG_MEMBERS_MANAGE được cấp thêm các quyền tách riêng này MỘT
	// lần để không mất quyền khi các cổng chuyển sang quyền mới (B0b).
	orgMembersManageCompatPermissions = []string{
		"ORG_CLASSES_VIEW", "ORG_CLASSES_MANAGE", "ORG_ASSIGNMENTS_MANAGE", "ORG_SCHEDULE_MANAGE", "ORG_STUDENTS_VIEW",
		"TRACKING_VIEW_ORG_STUDENTS", "ORG_STUDENT_ALERTS_MANAGE", "ORG_LEAVE_APPROVE",
	}
)

func defaultOrgRoles() []defaultOrgRole {
	return []defaultOrgRole{
		{OrgOwnerRoleName, "Chủ tổ chức: toàn quyền trong tổ chức, chuyển quyền sở hữu", data.OrgPermissionNames()},
		{OrgAdminRoleName, "Quản trị tổ chức: toàn bộ quyền tổ chức trừ việc chỉ chủ tổ chức được làm", data.OrgPermissionNames()},
		{OrgAcademicRoleName, "Giáo vụ: khoá học, lớp, lịch, học viên, duyệt nghỉ của tổ chức", orgAcademicPermissions},
		{OrgAccountantRoleName, "Kế toán: tài chính, phí sàn, báo cáo, hợp đồng và bảng công của tổ chức", orgAccountantPermissions},
		{OrgTeacherRoleName, "Giảng viên của tổ chức: được gán dạy các lớp thuộc tổ chức", nil},
		{OrgStudentRoleName, "Học viên của tổ chức", nil},
	}
}

// DefaultOrgRoleNames: tên các vai mặc định mà mọi tổ chức có (thứ tự cố định).
func DefaultOrgRoleNames() []string {
	specs := defaultOrgRoles()
	out := make([]string, len(specs))
	for i, s := range specs {
		out[i] = s.name
	}
	return out
}

// OrgRolePermissionsReport: kết quả đồng bộ vai + quyền mặc định của một hoặc nhiều tổ chức.
type OrgRolePermissionsReport struct {
	OrgsProcessed int // tổ chức cần xử lý (lúc khởi động: chỉ tổ chức còn việc, xem orgsNeedingRoleBackfill)
	RolesCreated  int // vai mặc định vừa tạo
	DefaultGrants int // dòng role_permissions vừa thêm cho vai mặc định
	CompatGrants  int // dòng role_permissions vừa thêm theo bước tương thích ORG_MEMBERS_MANAGE
	Skipped       int // vai cùng tên vai mặc định nhưng không do backfill tạo (không cấp quyền, xem log)
}

func (r *OrgRolePermissionsReport) add(o OrgRolePermissionsReport) {
	r.OrgsProcessed += o.OrgsProcessed
	r.RolesCreated += o.RolesCreated
	r.DefaultGrants += o.DefaultGrants
	r.CompatGrants += o.CompatGrants
	r.Skipped += o.Skipped
}

// Changed: có ghi gì vào DB không (bỏ qua OrgsProcessed/Skipped).
func (r OrgRolePermissionsReport) Changed() bool {
	return r.RolesCreated+r.DefaultGrants+r.CompatGrants > 0
}

// orgRoleBackfillLockKey: khoá advisory (theo transaction) cho một tổ chức, để hai instance khởi động cùng lúc (hoặc
// backfill chạy song song CreateOrganization) không đọc dấu cũ rồi cùng ghi. Các lệnh ghi vẫn ON CONFLICT DO NOTHING nên
// thiếu khoá cũng không lỗi, khoá chỉ thu hẹp khe giữa "đọc dấu" và "cấp quyền".
func orgRoleBackfillLockKey(orgID uuid.UUID) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("org_role_permission_backfill:"))
	_, _ = h.Write(orgID[:])
	return int64(h.Sum64())
}

// EnsureDefaultOrgRoles đồng bộ bộ vai mặc định của MỘT tổ chức (idempotent), trả số vai vừa tạo. Dùng chung cho tạo tổ
// chức, seed demo và backfill lúc khởi động (cùng một đường code). Xem EnsureOrgRolePermissions.
func EnsureDefaultOrgRoles(tx *gorm.DB, orgID uuid.UUID) (int, error) {
	r, err := EnsureOrgRolePermissions(tx, orgID)
	return r.RolesCreated, err
}

// EnsureOrgRolePermissions, trong transaction tx của caller:
//  1. Tạo vai mặc định còn THIẾU (ON CONFLICT DO NOTHING) và đánh dấu mức vai (OrgRoleSeedKindDefaultRole). Vai đã có cùng
//     tên (kể cả đã xoá mềm, unique idx_role_name_org) được giữ nguyên tên/trạng thái.
//  2. Cấp quyền mặc định CHỈ cho vai có dấu mức vai (backfill đã tạo nó). Vai cùng tên có sẵn mà không có dấu (tổ chức tự
//     tạo trước khi tên bị giữ riêng, hoặc vai mặc định đã đổi tên rồi tạo lại) bị bỏ qua và ghi log: không leo quyền. Quyền
//     chưa từng cấp (chưa có dấu theo tên) được cấp rồi đánh dấu; quyền người quản trị đã gỡ (có dấu) được tôn trọng.
//     Riêng ORG_OWNER (tên luôn giữ riêng, do hệ thống tạo) luôn có ĐỦ quyền tổ chức (vai bị khoá sửa, xem RoleService).
//  3. Tương thích: vai còn sống đang mang ORG_MEMBERS_MANAGE được cấp các quyền tách khỏi nó (orgMembersManageCompat...)
//     chưa có dấu, rồi đánh dấu. Vai tạo/sửa quyền bằng bản mới đã có dấu "compat_exempt" (MarkOrgRoleCompatHandled).
//
// Quyền chưa có trong bảng permissions (seeder chưa chạy) thì chưa cấp và chưa đánh dấu: lần chạy sau sẽ cấp. Không gán vai
// cho ai. Chạy lại bao nhiêu lần cũng không đổi gì.
func EnsureOrgRolePermissions(tx *gorm.DB, orgID uuid.UUID) (OrgRolePermissionsReport, error) {
	rep := OrgRolePermissionsReport{OrgsProcessed: 1}
	if tx.Dialector != nil && tx.Dialector.Name() == "postgres" {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", orgRoleBackfillLockKey(orgID)).Error; err != nil {
			return rep, fmt.Errorf("lock org %s: %w", orgID, err)
		}
	}

	var perms []model.Permission
	if err := tx.Where("name IN ?", data.OrgPermissionNames()).Find(&perms).Error; err != nil {
		return rep, err
	}
	permIDs := make(map[string]uuid.UUID, len(perms))
	for _, p := range perms {
		permIDs[p.Name] = p.ID
	}

	for _, spec := range defaultOrgRoles() {
		role := model.Role{
			Name:           spec.name,
			OrganizationID: &orgID,
			Description:    sql.NullString{String: spec.description, Valid: true},
			Status:         model.RoleStatusActive,
		}
		// ON CONFLICT DO NOTHING thay cho kiểm-rồi-tạo: hai tiến trình chạy cùng lúc không làm hỏng transaction.
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&role)
		if res.Error != nil {
			return rep, fmt.Errorf("create org role %s: %w", spec.name, res.Error)
		}
		if res.RowsAffected > 0 {
			rep.RolesCreated++
			mark := model.OrgRolePermissionSeed{RoleID: role.ID, PermissionName: model.OrgRoleSeedRoleMarker, Kind: model.OrgRoleSeedKindDefaultRole}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&mark).Error; err != nil {
				return rep, fmt.Errorf("mark org role %s: %w", spec.name, err)
			}
		}
		if len(spec.permissions) == 0 {
			continue
		}
		// Vai còn sống (chưa xoá mềm) cùng tên; vai đã xoá mềm thì để nguyên.
		var live model.Role
		if err := tx.Where("organization_id = ? AND name = ?", orgID, spec.name).Limit(1).Find(&live).Error; err != nil {
			return rep, err
		}
		if live.ID == uuid.Nil {
			continue
		}
		owner := spec.name == OrgOwnerRoleName
		if !owner {
			var marked int64
			if err := tx.Model(&model.OrgRolePermissionSeed{}).
				Where("role_id = ? AND permission_name = ? AND kind = ?", live.ID, model.OrgRoleSeedRoleMarker, model.OrgRoleSeedKindDefaultRole).
				Count(&marked).Error; err != nil {
				return rep, err
			}
			if marked == 0 {
				log.Printf("[org-role-backfill] tổ chức %s: vai %q (%s) có sẵn, không do hệ thống tạo: không cấp quyền mặc định", orgID, spec.name, live.ID)
				rep.Skipped++
				continue
			}
		}
		n, err := grantSeededPermissions(tx, live.ID, spec.permissions, permIDs, model.OrgRoleSeedKindDefault, owner)
		if err != nil {
			return rep, fmt.Errorf("grant default permissions to %s: %w", spec.name, err)
		}
		rep.DefaultGrants += n
	}

	membersManage, ok := permIDs["ORG_MEMBERS_MANAGE"]
	if !ok {
		return rep, nil
	}
	var compatRoles []uuid.UUID
	if err := tx.Model(&model.Role{}).
		Joins("JOIN role_permissions rp ON rp.role_id = roles.id AND rp.permission_id = ?", membersManage).
		Where("roles.organization_id = ?", orgID).
		Pluck("roles.id", &compatRoles).Error; err != nil {
		return rep, err
	}
	for _, roleID := range compatRoles {
		n, err := grantSeededPermissions(tx, roleID, orgMembersManageCompatPermissions, permIDs, model.OrgRoleSeedKindCompat, false)
		if err != nil {
			return rep, fmt.Errorf("grant compat permissions to role %s: %w", roleID, err)
		}
		rep.CompatGrants += n
	}
	return rep, nil
}

// grantSeededPermissions cấp cho roleID các quyền trong want (theo tên) mà vai chưa có và chưa có dấu (always=true: mọi quyền
// vai chưa có, bỏ qua dấu), rồi đánh dấu với kind. Dấu "compat_exempt" (chưa từng cấp gì) không chặn bước mặc định: quyền đó
// được cấp và dấu đổi sang kind mặc định. Quyền chưa có trong bảng permissions bị bỏ qua (không đánh dấu). Trả số dòng
// role_permissions vừa thêm.
func grantSeededPermissions(tx *gorm.DB, roleID uuid.UUID, want []string, permIDs map[string]uuid.UUID, kind string, always bool) (int, error) {
	var names []string
	for _, n := range want {
		if _, ok := permIDs[n]; ok {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return 0, nil
	}
	var marks []model.OrgRolePermissionSeed
	if err := tx.Where("role_id = ? AND permission_name IN ?", roleID, names).Find(&marks).Error; err != nil {
		return 0, err
	}
	marked := make(map[string]string, len(marks))
	for _, m := range marks {
		marked[m.PermissionName] = m.Kind
	}
	var heldIDs []uuid.UUID
	if err := tx.Model(&model.RolePermission{}).Where("role_id = ?", roleID).Pluck("permission_id", &heldIDs).Error; err != nil {
		return 0, err
	}
	held := make(map[uuid.UUID]bool, len(heldIDs))
	for _, id := range heldIDs {
		held[id] = true
	}

	var grants []model.RolePermission
	var newMarks []model.OrgRolePermissionSeed
	var upgrade []string
	for _, n := range names {
		pid := permIDs[n]
		prev, has := marked[n]
		exempt := has && prev == model.OrgRoleSeedKindCompatExempt
		wantGrant := always || !has || (kind == model.OrgRoleSeedKindDefault && exempt)
		if wantGrant && !held[pid] {
			grants = append(grants, model.RolePermission{RoleID: roleID, PermissionID: pid})
		}
		switch {
		case !has:
			newMarks = append(newMarks, model.OrgRolePermissionSeed{RoleID: roleID, PermissionName: n, Kind: kind})
		case wantGrant && exempt && kind == model.OrgRoleSeedKindDefault:
			upgrade = append(upgrade, n)
		}
	}
	added := 0
	if len(grants) > 0 {
		res := tx.Omit(clause.Associations).Clauses(clause.OnConflict{DoNothing: true}).Create(&grants)
		if res.Error != nil {
			return 0, res.Error
		}
		added = int(res.RowsAffected)
	}
	if len(newMarks) > 0 {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&newMarks).Error; err != nil {
			return added, err
		}
	}
	if len(upgrade) > 0 {
		if err := tx.Model(&model.OrgRolePermissionSeed{}).
			Where("role_id = ? AND permission_name IN ? AND kind = ?", roleID, upgrade, model.OrgRoleSeedKindCompatExempt).
			Update("kind", kind).Error; err != nil {
			return added, err
		}
	}
	return added, nil
}

// MarkOrgRoleCompatHandled đánh dấu vai roleID đã theo nghĩa quyền mới (tạo hoặc sửa quyền bằng bản sau GD0): bước tương
// thích ORG_MEMBERS_MANAGE của backfill bỏ qua vai này. Không cấp quyền nào. Dấu theo tên nên không phụ thuộc quyền đã được
// seed hay chưa. Idempotent.
func MarkOrgRoleCompatHandled(tx *gorm.DB, roleID uuid.UUID) error {
	marks := make([]model.OrgRolePermissionSeed, len(orgMembersManageCompatPermissions))
	for i, n := range orgMembersManageCompatPermissions {
		marks[i] = model.OrgRolePermissionSeed{RoleID: roleID, PermissionName: n, Kind: model.OrgRoleSeedKindCompatExempt}
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&marks).Error
}

// orgsNeedingRoleBackfill: MỘT câu truy vấn tìm tổ chức còn sống còn việc cho backfill, để lần khởi động bình thường (không
// có gì mới) không mở transaction cho từng tổ chức. Còn việc khi: thiếu vai mặc định (tính cả vai xoá mềm, như bước tạo);
// ORG_OWNER còn sống thiếu quyền tổ chức đã seed; vai mặc định có dấu mức vai còn quyền mặc định (đã seed) chưa có dấu; vai
// mang ORG_MEMBERS_MANAGE còn quyền tương thích (đã seed) chưa có dấu. Phải khớp đúng điều kiện EnsureOrgRolePermissions
// sẽ ghi, nếu không tổ chức bị chọn mãi (vẫn đúng, chỉ chậm) hoặc bị bỏ sót (sai).
func orgsNeedingRoleBackfill(db *gorm.DB) ([]uuid.UUID, error) {
	var specRows []string
	args := []any{}
	for _, spec := range defaultOrgRoles() {
		if spec.name == OrgOwnerRoleName {
			continue
		}
		for _, p := range spec.permissions {
			specRows = append(specRows, "(?, ?)")
			args = append(args, spec.name, p)
		}
	}
	defaults := DefaultOrgRoleNames()
	q := `WITH spec(role_name, perm_name) AS (VALUES ` + strings.Join(specRows, ", ") + `),
catalog AS (SELECT id, name FROM permissions WHERE deleted_at IS NULL AND name IN ?)
SELECT o.id FROM organizations o WHERE o.deleted_at IS NULL AND (
  (SELECT count(DISTINCT r.name) FROM roles r WHERE r.organization_id = o.id AND r.name IN ?) < ?
  OR EXISTS (SELECT 1 FROM roles r CROSS JOIN catalog c
    WHERE r.organization_id = o.id AND r.deleted_at IS NULL AND r.name = ?
      AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = c.id))
  OR EXISTS (SELECT 1 FROM roles r
    JOIN org_role_permission_seeds rm ON rm.role_id = r.id AND rm.permission_name = ? AND rm.kind = ?
    JOIN spec s ON s.role_name = r.name JOIN catalog c ON c.name = s.perm_name
    WHERE r.organization_id = o.id AND r.deleted_at IS NULL
      AND NOT EXISTS (SELECT 1 FROM org_role_permission_seeds m WHERE m.role_id = r.id AND m.permission_name = s.perm_name AND m.kind <> ?))
  OR EXISTS (SELECT 1 FROM roles r
    JOIN role_permissions rp ON rp.role_id = r.id JOIN permissions mm ON mm.id = rp.permission_id AND mm.name = 'ORG_MEMBERS_MANAGE'
    JOIN catalog c ON c.name IN ?
    WHERE r.organization_id = o.id AND r.deleted_at IS NULL
      AND NOT EXISTS (SELECT 1 FROM org_role_permission_seeds m WHERE m.role_id = r.id AND m.permission_name = c.name))
)`
	args = append(args, data.OrgPermissionNames(), defaults, len(defaults), OrgOwnerRoleName,
		model.OrgRoleSeedRoleMarker, model.OrgRoleSeedKindDefaultRole, model.OrgRoleSeedKindCompatExempt,
		orgMembersManageCompatPermissions)
	var ids []uuid.UUID
	if err := db.Raw(q, args...).Scan(&ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

// BackfillOrgRolePermissions chạy EnsureOrgRolePermissions cho các tổ chức còn việc (orgsNeedingRoleBackfill), lúc khởi
// động sau SeedAll (quyền mới trong data/permissions đã có trong bảng permissions). Mỗi tổ chức một transaction để một tổ
// chức lỗi không chặn các tổ chức khác; lỗi đầu tiên được trả về sau khi đã chạy hết. ctx hết hạn thì dừng.
func BackfillOrgRolePermissions(ctx context.Context, db *gorm.DB) (OrgRolePermissionsReport, error) {
	var total OrgRolePermissionsReport
	orgIDs, err := orgsNeedingRoleBackfill(db.WithContext(ctx))
	if err != nil {
		return total, err
	}
	var firstErr error
	for _, id := range orgIDs {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		var rep OrgRolePermissionsReport
		err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var err error
			rep, err = EnsureOrgRolePermissions(tx, id)
			return err
		})
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("organization %s: %w", id, err)
			}
			continue
		}
		total.add(rep)
	}
	return total, firstErr
}

// BackfillDefaultOrgRoles: như BackfillOrgRolePermissions, chỉ trả số vai vừa tạo (giữ cho caller cũ).
func BackfillDefaultOrgRoles(ctx context.Context, db *gorm.DB) (int, error) {
	rep, err := BackfillOrgRolePermissions(ctx, db)
	return rep.RolesCreated, err
}
