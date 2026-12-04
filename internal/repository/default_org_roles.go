package repository

import (
	"context"
	"database/sql"
	"fmt"
	"hash/fnv"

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
	RolesCreated  int // vai mặc định vừa tạo
	DefaultGrants int // dòng role_permissions vừa thêm cho vai mặc định
	CompatGrants  int // dòng role_permissions vừa thêm theo bước tương thích ORG_MEMBERS_MANAGE
}

func (r *OrgRolePermissionsReport) add(o OrgRolePermissionsReport) {
	r.RolesCreated += o.RolesCreated
	r.DefaultGrants += o.DefaultGrants
	r.CompatGrants += o.CompatGrants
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
//  1. Tạo vai mặc định còn THIẾU (ON CONFLICT DO NOTHING). Vai đã có cùng tên (kể cả đã xoá mềm, unique idx_role_name_org)
//     được giữ nguyên tên/trạng thái.
//  2. Vai mặc định còn sống: cấp quyền trong bộ mặc định CHƯA từng được cấp (chưa có dấu ở org_role_permission_seeds) rồi
//     đánh dấu. Quyền người quản trị đã gỡ (có dấu, không còn dòng role_permissions) được tôn trọng. Riêng ORG_OWNER luôn
//     có ĐỦ quyền tổ chức (vai này bị khoá sửa, xem RoleService).
//  3. Tương thích: vai còn sống nào đang mang ORG_MEMBERS_MANAGE được cấp các quyền tách khỏi nó (orgMembersManageCompat...)
//     mà cặp (vai, quyền) chưa có dấu, rồi đánh dấu. Vai tạo/sửa quyền bằng bản mới đã có dấu "compat_exempt" nên không bị
//     cấp thêm (MarkOrgRoleCompatHandled).
//
// Không gán vai cho ai. Chạy lại bao nhiêu lần cũng không đổi gì.
func EnsureOrgRolePermissions(tx *gorm.DB, orgID uuid.UUID) (OrgRolePermissionsReport, error) {
	var rep OrgRolePermissionsReport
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
		}
		if len(spec.permissions) == 0 {
			continue
		}
		// Vai còn sống (chưa xoá mềm) cùng tên; vai đã xoá mềm thì để nguyên.
		var live model.Role
		err := tx.Where("organization_id = ? AND name = ?", orgID, spec.name).Limit(1).Find(&live).Error
		if err != nil {
			return rep, err
		}
		if live.ID == uuid.Nil {
			continue
		}
		n, err := grantSeededPermissions(tx, live.ID, idsOf(permIDs, spec.permissions), OrgRoleSeedKindDefault, spec.name == OrgOwnerRoleName)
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
	compatIDs := idsOf(permIDs, orgMembersManageCompatPermissions)
	for _, roleID := range compatRoles {
		n, err := grantSeededPermissions(tx, roleID, compatIDs, OrgRoleSeedKindCompat, false)
		if err != nil {
			return rep, fmt.Errorf("grant compat permissions to role %s: %w", roleID, err)
		}
		rep.CompatGrants += n
	}
	return rep, nil
}

func idsOf(permIDs map[string]uuid.UUID, names []string) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(names))
	for _, n := range names {
		if id, ok := permIDs[n]; ok { // quyền chưa được seed vào bảng permissions thì bỏ qua
			out = append(out, id)
		}
	}
	return out
}

// grantSeededPermissions cấp cho roleID các quyền trong want mà cặp (vai, quyền) chưa có dấu (always=true: cấp mọi quyền
// trong want), rồi đánh dấu với kind. Dấu "compat_exempt" (chỉ chặn bước tương thích, chưa từng cấp gì) không chặn bước
// mặc định: cặp đó được cấp và dấu đổi sang kind mặc định. Trả số dòng role_permissions vừa thêm.
func grantSeededPermissions(tx *gorm.DB, roleID uuid.UUID, want []uuid.UUID, kind string, always bool) (int, error) {
	if len(want) == 0 {
		return 0, nil
	}
	var marks []model.OrgRolePermissionSeed
	if err := tx.Where("role_id = ? AND permission_id IN ?", roleID, want).Find(&marks).Error; err != nil {
		return 0, err
	}
	marked := make(map[uuid.UUID]string, len(marks))
	for _, m := range marks {
		marked[m.PermissionID] = m.Kind
	}
	var grants []model.RolePermission
	var newMarks []model.OrgRolePermissionSeed
	var upgrade []uuid.UUID
	for _, pid := range want {
		prev, has := marked[pid]
		grant := always || !has || (kind == OrgRoleSeedKindDefault && prev == OrgRoleSeedKindCompatExempt)
		if grant {
			grants = append(grants, model.RolePermission{RoleID: roleID, PermissionID: pid})
		}
		switch {
		case !has:
			newMarks = append(newMarks, model.OrgRolePermissionSeed{RoleID: roleID, PermissionID: pid, Kind: kind})
		case grant && prev == OrgRoleSeedKindCompatExempt:
			upgrade = append(upgrade, pid)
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
			Where("role_id = ? AND permission_id IN ? AND kind = ?", roleID, upgrade, OrgRoleSeedKindCompatExempt).
			Update("kind", kind).Error; err != nil {
			return added, err
		}
	}
	return added, nil
}

// MarkOrgRoleCompatHandled đánh dấu vai roleID đã theo nghĩa quyền mới (tạo hoặc sửa quyền bằng bản sau GD0): bước tương
// thích ORG_MEMBERS_MANAGE của backfill bỏ qua vai này. Không cấp quyền nào. Idempotent.
func MarkOrgRoleCompatHandled(tx *gorm.DB, roleID uuid.UUID) error {
	var ids []uuid.UUID
	if err := tx.Model(&model.Permission{}).Where("name IN ?", orgMembersManageCompatPermissions).Pluck("id", &ids).Error; err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	marks := make([]model.OrgRolePermissionSeed, len(ids))
	for i, id := range ids {
		marks[i] = model.OrgRolePermissionSeed{RoleID: roleID, PermissionID: id, Kind: OrgRoleSeedKindCompatExempt}
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&marks).Error
}

// Kind của dấu org_role_permission_seeds.
const (
	OrgRoleSeedKindDefault      = model.OrgRoleSeedKindDefault
	OrgRoleSeedKindCompat       = model.OrgRoleSeedKindCompat
	OrgRoleSeedKindCompatExempt = model.OrgRoleSeedKindCompatExempt
)

// BackfillOrgRolePermissions chạy EnsureOrgRolePermissions cho mọi tổ chức chưa xoá (lúc khởi động, sau SeedAll để quyền
// mới trong data/permissions đã có trong bảng permissions). Mỗi tổ chức một transaction để một tổ chức lỗi không chặn
// các tổ chức khác; lỗi đầu tiên được trả về sau khi đã chạy hết.
func BackfillOrgRolePermissions(ctx context.Context, db *gorm.DB) (OrgRolePermissionsReport, error) {
	var total OrgRolePermissionsReport
	var orgIDs []uuid.UUID
	if err := db.WithContext(ctx).Model(&model.Organization{}).Pluck("id", &orgIDs).Error; err != nil {
		return total, err
	}
	var firstErr error
	for _, id := range orgIDs {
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
