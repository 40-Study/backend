package service

// course_review_org.go: duyệt nội bộ khoá của tổ chức. Khoá có organization_id đi qua HAI cửa: tổ chức duyệt trước
// (COURSES_APPROVE_OWN_ORG, ở đây), rồi admin hệ thống duyệt công khai như thường (CourseReviewService.Approve / Reject, chỉ
// nhận khoá đã qua tổ chức). Duyệt đánh dấu org_approved_at, từ chối đưa khoá về rejected kèm lý do cho giảng viên sửa và nộp lại.
//
// Quyền kiểm theo ĐÚNG tổ chức trên URL (orgAllows: org role active, tổ chức còn hoạt động, không tính vai hệ thống); khoá phải
// thuộc tổ chức đó (kiểm trong transaction ở repository). Tổ chức hết hạn phí sàn là chỉ đọc nên không duyệt được.

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

// ErrOrgApprovalForbidden: người gọi không có COURSES_APPROVE_OWN_ORG trong tổ chức (admin hệ thống cũng không duyệt thay tổ chức).
var ErrOrgApprovalForbidden = apperr.ForbiddenCode("ORG_APPROVAL_FORBIDDEN",
	"Bạn không có quyền duyệt khoá học của tổ chức này.")

// WithOrgAccess nối tra cứu tổ chức và bộ kiểm quyền cho duyệt nội bộ. Không gắn thì không ai duyệt nội bộ được (fail-closed).
func (s *CourseReviewService) WithOrgAccess(orgs OrgLiveness, authz ClassAuthorizer) *CourseReviewService {
	s.orgs, s.authz = orgs, authz
	return s
}

func (s *CourseReviewService) orgLiveness() OrgLiveness {
	if s.orgs == nil {
		return nil
	}
	return s.orgs
}

// ensureCanReviewOrgCourses: người duyệt có COURSES_APPROVE_OWN_ORG trong tổ chức orgID và tổ chức không khoá phí sàn.
func (s *CourseReviewService) ensureCanReviewOrgCourses(ctx context.Context, actorID, orgID uuid.UUID) error {
	ok, err := orgAllows(ctx, s.orgLiveness(), s.authz, actorID, &orgID, orgCourseApprovePerms...)
	if err != nil {
		return err
	}
	if !ok {
		return ErrOrgApprovalForbidden
	}
	if orgFeeLocked(ctx, orgID) {
		return ErrPartnerFeeExpiredManage
	}
	return nil
}

// OrgApprove: tổ chức duyệt nội bộ, khoá vẫn pending_review và lên hàng chờ admin hệ thống.
func (s *CourseReviewService) OrgApprove(ctx context.Context, orgID, courseID, actorID uuid.UUID) (*dto.CourseReviewResultDTO, error) {
	if err := s.ensureCanReviewOrgCourses(ctx, actorID, orgID); err != nil {
		return nil, err
	}
	course, err := s.repo.ApplyReviewAction(ctx, courseID, repository.CourseActionOrgApprove, nil, &actorID, nil, repository.ForOrganization(orgID))
	if err != nil {
		return nil, err
	}
	s.notifyTeacher(course, "Khoá học đã được tổ chức duyệt",
		"Khoá học \""+course.Title+"\" của bạn đã được tổ chức duyệt và đang chờ quản trị viên hệ thống duyệt để xuất bản.")
	return toReviewResult(course), nil
}

// OrgReject: tổ chức từ chối nội bộ (bắt buộc ghi lý do), khoá về rejected để giảng viên sửa và nộp lại.
func (s *CourseReviewService) OrgReject(ctx context.Context, orgID, courseID, actorID uuid.UUID, rawReason string) (*dto.CourseReviewResultDTO, error) {
	if err := s.ensureCanReviewOrgCourses(ctx, actorID, orgID); err != nil {
		return nil, err
	}
	reason, err := NormalizeReviewReason(rawReason)
	if err != nil {
		return nil, err
	}
	course, err := s.repo.ApplyReviewAction(ctx, courseID, repository.CourseActionOrgReject, nil, &actorID, &reason, repository.ForOrganization(orgID))
	if err != nil {
		return nil, err
	}
	s.notifyTeacher(course, "Khoá học bị tổ chức từ chối",
		"Khoá học \""+course.Title+"\" chưa được tổ chức duyệt. Lý do: "+reason+". Bạn có thể chỉnh sửa và gửi duyệt lại.")
	return toReviewResult(course), nil
}
