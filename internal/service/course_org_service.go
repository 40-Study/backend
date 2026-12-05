package service

// course_org_service.go: khoá học thuộc tổ chức. Khoá có courses.organization_id = tổ chức; NULL là khoá cá nhân
// và giữ nguyên mọi hành vi cũ (chủ khoá hoặc admin). Mọi nâng quyền theo tổ chức đi qua org_access.go (orgManagesCourse,
// orgReadsCourse): đúng tổ chức sở hữu khoá, org role active, tổ chức còn sống, khoá phí sàn là chỉ đọc.
//
// Người tạo khoá vẫn là tác giả (instructor_id); chủ tổ chức quản lý khoá chứ không thành tác giả. Nội dung bài học (chương,
// bài, quiz) vẫn do giảng viên phụ trách chỉnh sửa; người quản lý tổ chức sửa thông tin, trạng thái và người phụ trách.

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// courseOrgStore: phần ClassRepository mà luồng khoá-tổ chức cần (ClassRepository có sẵn, không viết lại truy vấn).
type courseOrgStore interface {
	orgMembershipReader
	ActiveOrgMemberStrictExists(ctx context.Context, userID, orgID uuid.UUID) (bool, error)
	ActiveOrgRoleNamedExists(ctx context.Context, userID, orgID uuid.UUID, roleName string) (bool, error)
}

// ErrCourseOrgForbidden: tạo khoá dưới danh nghĩa tổ chức mà người gọi không có quyền (không phải ORG_COURSES_MANAGE,
// cũng không phải giảng viên ORG_TEACHER của tổ chức đó). Mã ổn định cho web.
var ErrCourseOrgForbidden = apperr.ForbiddenCode("COURSE_ORG_FORBIDDEN",
	"Bạn không có quyền tạo khoá học dưới danh nghĩa tổ chức này.")

// ErrCourseInstructorNotOrgMember: người phụ trách mới không phải thành viên active của tổ chức sở hữu khoá.
var ErrCourseInstructorNotOrgMember = apperr.BadRequestCode("COURSE_INSTRUCTOR_NOT_ORG_MEMBER",
	"Giảng viên phụ trách phải là thành viên đang hoạt động của tổ chức sở hữu khoá học.")

// ErrCourseInstructorNotTeacher: người phụ trách mới không phải giảng viên.
var ErrCourseInstructorNotTeacher = apperr.BadRequestCode("COURSE_INSTRUCTOR_NOT_TEACHER",
	"Người được giao phụ trách phải là giảng viên.")

// ErrCourseReassignNotAllowed: đổi người phụ trách chỉ dành cho khoá của tổ chức và người quản lý tổ chức đó (hoặc admin).
var ErrCourseReassignNotAllowed = apperr.ForbiddenCode("COURSE_REASSIGN_FORBIDDEN",
	"Chỉ người quản lý tổ chức mới đổi được giảng viên phụ trách của khoá học tổ chức.")

// ErrCoursePersonalReassign: khoá cá nhân thuộc về giảng viên, không có "người phụ trách" để đổi.
var ErrCoursePersonalReassign = apperr.BadRequestCode("COURSE_PERSONAL_REASSIGN",
	"Khoá học cá nhân không đổi được giảng viên phụ trách.")

// ErrCourseArchiveForbidden: lưu trữ (ẩn) khoá của tổ chức cần COURSES_DELETE_ORG.
var ErrCourseArchiveForbidden = apperr.ForbiddenCode("COURSE_ARCHIVE_FORBIDDEN",
	"Bạn không có quyền lưu trữ khoá học của tổ chức.")

// WithOrgAccess nối tra cứu tổ chức và bộ kiểm quyền để quản lý tổ chức nâng quyền trên khoá của tổ chức mình. Không gắn thì
// không ai được nâng quyền và không ai tạo được khoá tổ chức (fail-closed).
func (s *CourseService) WithOrgAccess(orgs courseOrgStore, authz ClassAuthorizer, teachers repository.TeacherRepositoryInterface) *CourseService {
	s.orgs, s.authz, s.teachers = orgs, authz, teachers
	return s
}

// orgLiveness: nil interface thật (không phải interface chứa con trỏ nil) khi chưa gắn, để orgAllows fail-closed.
func (s *CourseService) orgLiveness() OrgLiveness {
	if s.orgs == nil {
		return nil
	}
	return s.orgs
}

// ensureCanCreateOrgCourse: tạo khoá trong tổ chức orgID cần ORG_COURSES_MANAGE, hoặc (giảng viên có COURSES_CREATE) vai
// ORG_TEACHER active trong tổ chức còn sống và đang hoạt động (cùng luật tạo lớp), và tổ chức không đang khoá phí sàn.
func (s *CourseService) ensureCanCreateOrgCourse(ctx context.Context, actorID, orgID uuid.UUID, hasCoursesCreate bool) error {
	if s.orgs == nil || s.authz == nil {
		return ErrCourseOrgForbidden
	}
	ok, err := orgAllows(ctx, s.orgLiveness(), s.authz, actorID, &orgID, orgCourseWritePerms...)
	if err != nil {
		return err
	}
	// Vai ORG_TEACHER chỉ đủ khi người gọi đồng thời là giảng viên (COURSES_CREATE).
	if !ok && hasCoursesCreate {
		if ok, err = s.orgs.ActiveOrgRoleNamedExists(ctx, actorID, orgID, repository.OrgTeacherRoleName); err != nil {
			return err
		}
	}
	if !ok {
		return ErrCourseOrgForbidden
	}
	if orgFeeLocked(ctx, orgID) {
		return ErrPartnerFeeExpiredManage
	}
	return nil
}

// authorizeCourseWrite: ai được GHI vào khoá (sửa, xoá, đổi người phụ trách). Chủ khoá và admin như cũ; thêm người có một
// quyền trong perms ở tổ chức sở hữu khoá. byOrg = được cấp nhờ quyền tổ chức (không phải chủ khoá / admin). Người có quyền
// tổ chức nhưng tổ chức đang khoá phí sàn nhận 403 PLATFORM_FEE_EXPIRED; người khác nhận ErrNotCourseOwner.
func (s *CourseService) authorizeCourseWrite(ctx context.Context, course *model.Course, actorID uuid.UUID, isAdmin bool, perms ...string) (byOrg bool, err error) {
	if isAdmin || course.InstructorID == actorID {
		return false, nil
	}
	granted, locked, err := orgCourseGrant(ctx, s.orgLiveness(), s.authz, actorID, course, perms...)
	if err != nil {
		return false, err
	}
	if !granted {
		return false, ErrNotCourseOwner
	}
	if locked {
		return true, ErrPartnerFeeExpiredManage
	}
	return true, nil
}

// orgCourseReadable: người xem có quyền ĐỌC theo tổ chức trên khoá (khoá nháp / chờ duyệt / lưu trữ của tổ chức).
func (s *CourseService) orgCourseReadable(ctx context.Context, course *model.Course, viewerID uuid.UUID) (bool, error) {
	if course.OrganizationID == nil || viewerID == uuid.Nil {
		return false, nil
	}
	return orgReadsCourse(ctx, s.orgLiveness(), s.authz, viewerID, course)
}

// validateNewCourseInstructor: người phụ trách mới của khoá tổ chức: giảng viên và là thành viên active của tổ chức.
// Admin hệ thống được giao cho bất kỳ giảng viên nào (như gán giảng viên lớp).
func (s *CourseService) validateNewCourseInstructor(ctx context.Context, course *model.Course, newID uuid.UUID, isAdmin bool) error {
	if s.teachers == nil || s.orgs == nil {
		return ErrCourseInstructorNotTeacher
	}
	isTeacher, err := s.teachers.Exists(ctx, newID)
	if err != nil {
		return err
	}
	if !isTeacher {
		return ErrCourseInstructorNotTeacher
	}
	if isAdmin {
		return nil
	}
	member, err := s.orgs.ActiveOrgMemberStrictExists(ctx, newID, *course.OrganizationID)
	if err != nil {
		return err
	}
	if !member {
		return ErrCourseInstructorNotOrgMember
	}
	return nil
}

// applyOrgCourseChanges: phần của PUT /courses/:id chỉ có ý nghĩa với khoá của tổ chức, chạy SAU khi đã kiểm quyền sửa.
//   - đổi người phụ trách (instructor_id): chỉ khoá của tổ chức, bởi người quản lý tổ chức (byOrg) hoặc admin; tác giả không tự
//     chuyển khoá cho người khác. Gửi lại đúng người hiện tại không đổi gì. Trả reassigned = true khi đã đổi.
//   - lưu trữ (ẩn) khoá của tổ chức bởi người quản lý tổ chức cần COURSES_DELETE_ORG (giáo vụ sửa được thông tin, không lưu trữ).
//
// course.InstructorID được đặt tại đây; việc ghi vào DB do UpdateCourse làm cùng các trường khác.
func (s *CourseService) applyOrgCourseChanges(ctx context.Context, course *model.Course, actorID uuid.UUID, isAdmin, byOrg bool, req dto.UpdateCourseDTO) (reassigned bool, err error) {
	if byOrg && req.Status != nil && *req.Status == model.CourseStatusArchived && course.Status != model.CourseStatusArchived {
		ok, err := orgManagesCourse(ctx, s.orgLiveness(), s.authz, actorID, course, orgCourseDeletePerms...)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, ErrCourseArchiveForbidden
		}
	}
	if req.InstructorID == nil || *req.InstructorID == course.InstructorID {
		return false, nil
	}
	if course.OrganizationID == nil {
		return false, ErrCoursePersonalReassign
	}
	if !byOrg && !isAdmin {
		return false, ErrCourseReassignNotAllowed
	}
	if err := s.validateNewCourseInstructor(ctx, course, *req.InstructorID, isAdmin); err != nil {
		return false, err
	}
	course.InstructorID = *req.InstructorID
	return true, nil
}
