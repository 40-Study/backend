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
//   - Tổ chức đã xoá mềm hoặc không còn hoạt động (status khác active) không cấp quyền nào (OrgLiveness.OrganizationActive
//     kiểm tường minh, không dựa vào bộ lọc bên trong PermissionChecker).
//   - authz nil, tài nguyên nil, organization_id NULL, không truyền quyền nào: false.
//   - Lỗi đọc dữ liệu: trả lỗi, không bao giờ thành "cho phép".
//   - Quyền là any-of: MANAGE ngụ ý VIEW nên tập đọc luôn gồm cả quyền ghi tương ứng.
//   - Khoá phí sàn (quyết định 04/12): với vai tổ chức, lớp của đối tác hết hạn là CHỈ ĐỌC. Tập quyền ĐỌC (orgReadsClass,
//     classReadAccessAsAdmin) vẫn cấp quyền trên lớp khoá; tập quyền GHI (orgManagesClass, classAccessAsAdmin) không nâng
//     quyền, caller rơi về ensureClass* và nhận 403 PLATFORM_FEE_EXPIRED. Giảng viên (system TEACHER, teacher_classes,
//     chủ khoá, người tạo lớp) vẫn bị khoá toàn bộ như B0e.
//
// Không gọi HasOrgRolePermission / HasAnyOrgRolePermission ở chỗ nào khác ngoài file này và middleware (test
// org_access_guard_test.go chặn).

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
	permOrgStudentsManage      = "ORG_STUDENTS_MANAGE"
	permOrgFinanceView         = "ORG_FINANCE_VIEW"
	permTrackingOrgStudents    = "TRACKING_VIEW_ORG_STUDENTS"
	permOrgStudentAlertsManage = "ORG_STUDENT_ALERTS_MANAGE"
	// Khoá học và danh mục của tổ chức.
	permOrgCoursesView       = "ORG_COURSES_VIEW"
	permOrgCoursesManage     = "ORG_COURSES_MANAGE"
	permCoursesApproveOwnOrg = "COURSES_APPROVE_OWN_ORG"
	permCoursesDeleteOrg     = "COURSES_DELETE_ORG"
	permOrgCategoriesManage  = "ORG_CATEGORIES_MANAGE"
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
	// orgInsightReadPerms: danh sách học viên, hồ sơ học tập, cảnh báo, ngưỡng (đọc). Người quản lý học viên / quản lý cảnh báo
	// cũng đọc được (MANAGE ngụ ý VIEW).
	orgInsightReadPerms = []string{permTrackingOrgStudents, permOrgStudentsView, permOrgStudentsManage, permOrgStudentAlertsManage}
	// orgFeesPerms: khối học phí trong hồ sơ học viên của tổ chức: quyền tài chính hoặc quản lý học viên. Người CHỈ có
	// ORG_FINANCE_VIEW (không có quyền đọc học viên) chỉ nhận học phí + thông tin nhận diện cơ bản.
	orgFeesPerms = []string{permOrgFinanceView, permOrgStudentsManage}
	// orgAlertWritePerms: bỏ qua cảnh báo, tính lại, sửa ngưỡng cảnh báo của lớp tổ chức.
	orgAlertWritePerms = []string{permOrgStudentAlertsManage}
	// orgAssignmentGradePerms: chốt điểm / ghi điểm 0 của BÀI TẬP vào sổ điểm lớp (trang quản lý bài tập). Người có
	// ORG_ASSIGNMENTS_MANAGE thấy can_write = true nên phải ghi được điểm của bài; chấm sổ điểm khác vẫn đòi ORG_CLASSES_MANAGE.
	orgAssignmentGradePerms = []string{permOrgClassesManage, permOrgAssignmentsManage}
	// orgCourseReadPerms: xem khoá của tổ chức (kể cả bản nháp, chờ duyệt). Người duyệt nội bộ cũng phải xem được thứ mình duyệt.
	orgCourseReadPerms = []string{permOrgCoursesView, permOrgCoursesManage, permCoursesApproveOwnOrg}
	// orgCourseWritePerms: sửa thông tin khoá, mở lại khoá lưu trữ, đổi giảng viên phụ trách, tạo khoá dưới danh nghĩa tổ chức.
	orgCourseWritePerms = []string{permOrgCoursesManage}
	// orgCourseDeletePerms: xoá hoặc lưu trữ (ẩn) khoá của tổ chức.
	orgCourseDeletePerms = []string{permCoursesDeleteOrg}
	// orgCourseApprovePerms: duyệt / từ chối nội bộ khoá của tổ chức trước khi lên hàng chờ admin hệ thống.
	orgCourseApprovePerms = []string{permCoursesApproveOwnOrg}
)

// ClassAuthorizer: phần PermissionChecker mà tầng service cần (interface ở đây để service không import middleware).
// Nil = không ai được nâng quyền (fail-closed, như isAdminActor khi permChecker nil). HasAnyOrgRolePermission chỉ tính org
// role active của đúng tổ chức, đọc tập quyền MỘT lần cho cả danh sách any-of.
type ClassAuthorizer interface {
	IsSystemAdmin(ctx context.Context, userID uuid.UUID) (bool, error)
	HasAnyOrgRolePermission(ctx context.Context, userID, orgID uuid.UUID, permissions ...string) (bool, error)
}

// OrgLiveness: tổ chức chưa xoá mềm VÀ đang hoạt động (status = active). ClassRepository có sẵn.
type OrgLiveness interface {
	OrganizationActive(ctx context.Context, orgID uuid.UUID) (bool, error)
}

// knownOrgLive: OrgLiveness từ dữ kiện đã đọc theo lô (ClassAccessFacts.OrgLive: chưa xoá và active), không truy vấn lại.
type knownOrgLive bool

func (k knownOrgLive) OrganizationActive(context.Context, uuid.UUID) (bool, error) {
	return bool(k), nil
}

// orgAllows: userID có ÍT NHẤT MỘT quyền trong perms qua org role active trong tổ chức orgID chưa xoá và đang hoạt động.
// Không bao giờ tính system role. orgID nil / uuid.Nil, authz nil, orgs nil, perms rỗng: false.
func orgAllows(ctx context.Context, orgs OrgLiveness, authz ClassAuthorizer, userID uuid.UUID, orgID *uuid.UUID, perms ...string) (bool, error) {
	if authz == nil || orgs == nil || orgID == nil || *orgID == uuid.Nil || userID == uuid.Nil || len(perms) == 0 {
		return false, nil
	}
	live, err := orgs.OrganizationActive(ctx, *orgID)
	if err != nil {
		return false, fmt.Errorf("failed to verify organization: %w", err)
	}
	if !live {
		return false, nil
	}
	ok, err := authz.HasAnyOrgRolePermission(ctx, userID, *orgID, perms...)
	if err != nil {
		return false, fmt.Errorf("failed to verify organization role: %w", err)
	}
	return ok, nil
}

// orgRights: quyền đọc / ghi theo tổ chức trên một tổ chức trong một lượt. Ghi ngụ ý đọc (MANAGE ngụ ý VIEW), nên có ghi
// thì không hỏi thêm quyền đọc.
func orgRights(ctx context.Context, orgs OrgLiveness, authz ClassAuthorizer, userID uuid.UUID, orgID *uuid.UUID, readPerms, writePerms []string) (read, write bool, err error) {
	if write, err = orgAllows(ctx, orgs, authz, userID, orgID, writePerms...); err != nil || write {
		return write, write, err
	}
	read, err = orgAllows(ctx, orgs, authz, userID, orgID, readPerms...)
	return read, false, err
}

// orgClassGrant: quyền theo tổ chức trên lớp, tách khỏi khoá phí sàn. granted = userID có một quyền trong perms ở tổ chức
// sở hữu lớp (lớp cá nhân không bao giờ thuộc tổ chức nào: thêm giảng viên vào tổ chức không kéo lớp cá nhân của họ vào).
// locked = lớp đang khoá phí sàn (chỉ tính khi granted). Dùng trực tiếp khi caller cần trả 403 PLATFORM_FEE_EXPIRED sau khi
// đã xác nhận quyền ghi (trang quản lý bài tập); còn lại dùng orgManagesClass / orgReadsClass.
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

// orgManagesClass: quyền GHI theo tổ chức trên lớp: lớp thuộc một tổ chức, userID có một quyền trong perms TRONG CHÍNH tổ
// chức đó, và lớp không đang khoá phí sàn. Tổ chức đã xoá MỀM thì không còn ai quản lý lớp của nó (lớp vẫn giữ
// organization_id vì FK SET NULL chỉ chạy khi xoá cứng, user_organization_roles không bị gỡ), nên orgAllows kiểm tường minh.
func orgManagesClass(ctx context.Context, classRepo repository.ClassRepositoryInterface, authz ClassAuthorizer, userID uuid.UUID, class *model.Class, perms ...string) (bool, error) {
	if classRepo == nil {
		return false, nil
	}
	granted, locked, err := orgClassGrant(ctx, classRepo, authz, userID, class, perms...)
	return granted && !locked, err
}

// orgReadsClass: quyền ĐỌC theo tổ chức trên lớp. Khoá phí sàn không chặn (với vai tổ chức lớp khoá là chỉ đọc).
func orgReadsClass(ctx context.Context, classRepo repository.ClassRepositoryInterface, authz ClassAuthorizer, userID uuid.UUID, class *model.Class, perms ...string) (bool, error) {
	if classRepo == nil || class == nil {
		return false, nil
	}
	return orgAllows(ctx, classRepo, authz, userID, class.OrganizationID, perms...)
}

// orgMembershipReader: tổ chức còn sống mà user đang có bản gán org role active (ClassRepository có sẵn).
type orgMembershipReader interface {
	OrgLiveness
	ActiveOrgIDsOfUser(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)
}

// managedOrgIDsOf: tổ chức mà userID có một quyền trong perms (orgAllows từng tổ chức). onlyOrg khác nil: chỉ xét đúng tổ chức
// đó (lọc theo tổ chức). authz nil = không tổ chức nào. Không xét khoá phí sàn (caller lọc lớp khoá theo thao tác).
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

// orgCourseGrant: quyền theo tổ chức trên khoá, tách khỏi khoá phí sàn (như orgClassGrant). granted = userID có một quyền
// trong perms ở tổ chức sở hữu khoá; khoá cá nhân (organization_id NULL) không bao giờ được nâng quyền. locked = tổ chức đang
// hết hạn phí sàn (chỉ tính khi granted).
func orgCourseGrant(ctx context.Context, orgs OrgLiveness, authz ClassAuthorizer, userID uuid.UUID, course *model.Course, perms ...string) (granted, locked bool, err error) {
	if course == nil {
		return false, false, nil
	}
	granted, err = orgAllows(ctx, orgs, authz, userID, course.OrganizationID, perms...)
	if err != nil || !granted {
		return false, false, err
	}
	return true, orgFeeLocked(ctx, *course.OrganizationID), nil
}

// orgManagesCourse: quyền GHI theo tổ chức trên khoá: khoá thuộc một tổ chức, userID có một quyền trong perms TRONG CHÍNH tổ
// chức đó và tổ chức không đang khoá phí sàn (khoá hết hạn là chỉ đọc, như orgManagesClass).
func orgManagesCourse(ctx context.Context, orgs OrgLiveness, authz ClassAuthorizer, userID uuid.UUID, course *model.Course, perms ...string) (bool, error) {
	granted, locked, err := orgCourseGrant(ctx, orgs, authz, userID, course, perms...)
	return granted && !locked, err
}

// orgReadsCourse: quyền ĐỌC theo tổ chức trên khoá (orgCourseReadPerms). Khoá phí sàn không chặn đọc.
func orgReadsCourse(ctx context.Context, orgs OrgLiveness, authz ClassAuthorizer, userID uuid.UUID, course *model.Course) (bool, error) {
	if course == nil {
		return false, nil
	}
	return orgAllows(ctx, orgs, authz, userID, course.OrganizationID, orgCourseReadPerms...)
}
