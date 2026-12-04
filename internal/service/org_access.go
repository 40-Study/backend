package service

// org_access.go (GD0 B0b, 04/12/2026): NGUỒN SỰ THẬT DUY NHẤT cho câu hỏi "người này có được làm việc X trên tài nguyên
// của tổ chức không". Trước B0b mỗi service tự hỏi PermissionChecker.HasOrgRolePermission với ORG_MEMBERS_MANAGE (quyền
// quản lý THÀNH VIÊN) như cổng quản lý lớp, còn trang bài tập lại tra tên vai ORG_OWNER bằng SQL riêng. Nay mọi đường
// nâng quyền theo tổ chức đi qua các hàm ở đây, với quyền tách riêng (ORG_CLASSES_*, ORG_ASSIGNMENTS_MANAGE, ...).
//
// Luật (fail-closed):
//   - Chỉ tính ORG ROLE đang active, role còn active, trong ĐÚNG tổ chức sở hữu tài nguyên (không theo active_org_id của
//     token: người dạy ở hai tổ chức được xét theo tổ chức của lớp). System role (kể cả system role tên ORG_OWNER) không
//     bao giờ được tính.
//   - Tổ chức đã xoá mềm hoặc không còn hoạt động (status khác active) không cấp quyền nào.
//   - authz nil, tài nguyên nil, organization_id NULL, không truyền quyền nào: false.
//   - Lỗi đọc dữ liệu: trả lỗi, không bao giờ thành "cho phép".
//   - Quyền là any-of: MANAGE ngụ ý VIEW nên tập đọc luôn gồm cả quyền ghi tương ứng.
//   - Lớp của đối tác hết hạn phí sàn: không nâng quyền (orgManagesClass), caller kế thừa mà không phải tự kiểm.
//
// Việc chỉ CHỦ tổ chức được làm (chuyển quyền sở hữu, xoá tổ chức, sửa vai ORG_OWNER) kiểm theo TÊN vai: isOrgOwner.
//
// Không gọi HasOrgRolePermission ở chỗ nào khác ngoài file này và middleware (test org_access_guard_test.go chặn).

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Tên quyền tổ chức dùng ở tầng service (SSOT danh mục: data/permissions/org_owner_permissions.json).
const (
	permOrgClassesView         = "ORG_CLASSES_VIEW"
	permOrgClassesManage       = "ORG_CLASSES_MANAGE"
	permOrgAssignmentsManage   = "ORG_ASSIGNMENTS_MANAGE"
	permOrgScheduleManage      = "ORG_SCHEDULE_MANAGE"
	permOrgLeaveApprove        = "ORG_LEAVE_APPROVE"
	permOrgStudentsView        = "ORG_STUDENTS_VIEW"
	permTrackingOrgStudents    = "TRACKING_VIEW_ORG_STUDENTS"
	permOrgStudentAlertsManage = "ORG_STUDENT_ALERTS_MANAGE"
)

// Tập quyền (any-of) cho từng loại thao tác.
var (
	// orgClassReadPerms: xem lớp, học viên, giảng viên, buổi học, thời khoá biểu, điểm danh của lớp tổ chức.
	orgClassReadPerms = []string{permOrgClassesView, permOrgClassesManage}
	// orgClassWritePerms: ghi vào lớp (sửa lớp, kích hoạt, gán giảng viên, ghi danh, chấm điểm, nội dung lớp).
	orgClassWritePerms = []string{permOrgClassesManage}
	// orgScheduleWritePerms: lịch, buổi học và điểm danh của lớp tổ chức.
	orgScheduleWritePerms = []string{permOrgClassesManage, permOrgScheduleManage}
	// orgScheduleReadPerms: đọc buổi học / điểm danh (người quản lý lịch cũng phải đọc được thứ mình ghi).
	orgScheduleReadPerms = []string{permOrgClassesView, permOrgClassesManage, permOrgScheduleManage}
	// orgAssignmentReadPerms: xem bài tập (cả bản nháp, đáp án) và bài nộp của lớp tổ chức để chấm.
	orgAssignmentReadPerms = []string{permOrgClassesView, permOrgClassesManage, permOrgAssignmentsManage}
	// orgAssignmentWritePerms: sửa / công bố / nhắc / gia hạn / đóng / nhân bản / chốt điểm bài tập.
	orgAssignmentWritePerms = []string{permOrgAssignmentsManage}
	// orgLeaveApprovePerms: duyệt / từ chối đơn nghỉ của giảng viên dạy lớp tổ chức.
	orgLeaveApprovePerms = []string{permOrgLeaveApprove}
	// orgInsightReadPerms: danh sách học viên, hồ sơ học tập, cảnh báo, ngưỡng (đọc). Người quản lý cảnh báo cũng đọc được.
	orgInsightReadPerms = []string{permTrackingOrgStudents, permOrgStudentsView, permOrgStudentAlertsManage}
	// orgAlertWritePerms: bỏ qua cảnh báo, tính lại, sửa ngưỡng cảnh báo của lớp tổ chức.
	orgAlertWritePerms = []string{permOrgStudentAlertsManage}
)

// ClassAuthorizer: phần PermissionChecker mà tầng service cần (interface ở đây để service không import middleware).
// Nil = không ai được nâng quyền (fail-closed, như isAdminActor khi permChecker nil). HasOrgRolePermission chỉ tính org role
// active của đúng tổ chức (PermissionChecker thật còn loại tổ chức đã xoá / không hoạt động ngay trong truy vấn).
type ClassAuthorizer interface {
	IsSystemAdmin(ctx context.Context, userID uuid.UUID) (bool, error)
	HasOrgRolePermission(ctx context.Context, userID, orgID uuid.UUID, permission string) (bool, error)
}

// OrgLiveness: tổ chức còn sống (chưa xoá mềm). ClassRepository có sẵn.
type OrgLiveness interface {
	OrganizationExists(ctx context.Context, orgID uuid.UUID) (bool, error)
}

// knownOrgLive: OrgLiveness từ dữ kiện đã đọc theo lô (ClassAccessFacts.OrgLive), không truy vấn lại.
type knownOrgLive bool

func (k knownOrgLive) OrganizationExists(context.Context, uuid.UUID) (bool, error) {
	return bool(k), nil
}

// orgAllows: userID có ÍT NHẤT MỘT quyền trong perms qua org role active trong tổ chức orgID còn sống. Không bao giờ tính
// system role. orgID nil / uuid.Nil, authz nil, orgs nil, perms rỗng: false.
func orgAllows(ctx context.Context, orgs OrgLiveness, authz ClassAuthorizer, userID uuid.UUID, orgID *uuid.UUID, perms ...string) (bool, error) {
	if authz == nil || orgs == nil || orgID == nil || *orgID == uuid.Nil || userID == uuid.Nil || len(perms) == 0 {
		return false, nil
	}
	live, err := orgs.OrganizationExists(ctx, *orgID)
	if err != nil {
		return false, fmt.Errorf("failed to verify organization: %w", err)
	}
	if !live {
		return false, nil
	}
	for _, p := range perms {
		ok, err := authz.HasOrgRolePermission(ctx, userID, *orgID, p)
		if err != nil {
			return false, fmt.Errorf("failed to verify organization role: %w", err)
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

// orgClassGrant: quyền theo tổ chức trên lớp, tách khỏi khoá phí sàn. granted = userID có một quyền trong perms ở tổ chức
// sở hữu lớp (lớp cá nhân không bao giờ thuộc tổ chức nào: thêm giảng viên vào tổ chức không kéo lớp cá nhân của họ vào).
// locked = lớp đang khoá phí sàn (chỉ tính khi granted). Dùng trực tiếp khi caller cần trả 403 PLATFORM_FEE_EXPIRED sau khi
// đã xác nhận quyền (trang quản lý bài tập); còn lại dùng orgManagesClass.
func orgClassGrant(ctx context.Context, orgs OrgLiveness, authz ClassAuthorizer, userID uuid.UUID, class *model.Class, perms ...string) (granted, locked bool, err error) {
	if class == nil {
		return false, false, nil
	}
	granted, err = orgAllows(ctx, orgs, authz, userID, class.OrganizationID, perms...)
	if err != nil || !granted {
		return false, false, err
	}
	return true, classPartnerLocked(ctx, class.ID), nil
}

// orgManagesClass: lớp thuộc một tổ chức, userID có một quyền trong perms TRONG CHÍNH tổ chức đó, và lớp không đang khoá phí
// sàn. Tổ chức đã xoá MỀM thì không còn ai quản lý lớp của nó (lớp vẫn giữ organization_id vì FK SET NULL chỉ chạy khi xoá
// cứng, user_organization_roles không bị gỡ), nên orgAllows kiểm tường minh.
func orgManagesClass(ctx context.Context, classRepo repository.ClassRepositoryInterface, authz ClassAuthorizer, userID uuid.UUID, class *model.Class, perms ...string) (bool, error) {
	if classRepo == nil {
		return false, nil
	}
	granted, locked, err := orgClassGrant(ctx, classRepo, authz, userID, class, perms...)
	return granted && !locked, err
}

// orgMembershipReader: tổ chức còn sống mà user đang có bản gán org role active (ClassRepository có sẵn).
type orgMembershipReader interface {
	OrgLiveness
	ActiveOrgIDsOfUser(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)
}

// managedOrgIDsOf: tổ chức mà userID có một quyền trong perms (orgAllows từng tổ chức). onlyOrg khác nil: chỉ xét đúng tổ chức
// đó (lọc theo tổ chức). authz nil = không tổ chức nào.
func managedOrgIDsOf(ctx context.Context, repo orgMembershipReader, authz ClassAuthorizer, userID uuid.UUID, onlyOrg *uuid.UUID, perms ...string) ([]uuid.UUID, error) {
	if authz == nil || repo == nil || len(perms) == 0 {
		return nil, nil
	}
	candidates := []uuid.UUID{}
	if onlyOrg != nil {
		candidates = append(candidates, *onlyOrg)
	} else {
		ids, err := repo.ActiveOrgIDsOfUser(ctx, userID)
		if err != nil {
			return nil, err
		}
		candidates = ids
	}
	var managed []uuid.UUID
	for i := range candidates {
		ok, err := orgAllows(ctx, repo, authz, userID, &candidates[i], perms...)
		if err != nil {
			return nil, err
		}
		if ok {
			managed = append(managed, candidates[i])
		}
	}
	return managed, nil
}

// OrgOwnerReader: userID đang giữ vai TÊN ORG_OWNER (active) trong tổ chức orgID còn sống và đang hoạt động.
type OrgOwnerReader interface {
	IsLiveOrgOwner(ctx context.Context, orgID, userID uuid.UUID) (bool, error)
}

// isOrgOwner: dành cho việc CHỈ chủ tổ chức được làm (chuyển quyền sở hữu, sửa vai ORG_OWNER): kiểm theo tên vai, không
// theo quyền (ORG_ADMIN có đủ 30 quyền nhưng không phải chủ). Không bao giờ tính system role ORG_OWNER.
func isOrgOwner(ctx context.Context, owners OrgOwnerReader, userID, orgID uuid.UUID) (bool, error) {
	if owners == nil || userID == uuid.Nil || orgID == uuid.Nil {
		return false, nil
	}
	ok, err := owners.IsLiveOrgOwner(ctx, orgID, userID)
	if err != nil {
		return false, fmt.Errorf("failed to verify organization owner: %w", err)
	}
	return ok, nil
}
