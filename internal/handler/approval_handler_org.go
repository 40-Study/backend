package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// OrgApproveCourse — POST /api/organizations/:organization_id/courses/:id/approve (COURSES_APPROVE_OWN_ORG của tổ chức đó).
// Duyệt nội bộ: khoá vẫn pending_review và lên hàng chờ admin hệ thống. Router đã kiểm quyền theo tổ chức trên URL; service kiểm
// lại bằng chính organization_id trên URL và khoá phải thuộc tổ chức đó (khoá tổ chức khác trả 404).
func (h *ApprovalHandler) OrgApproveCourse(c *fiber.Ctx) error {
	orgID, courseID, actorID, ok := orgCourseReviewParams(c)
	if !ok {
		return nil
	}
	result, err := h.courseReview.OrgApprove(c.Context(), orgID, courseID, actorID)
	if err != nil {
		return courseReviewError(c, err, "Course is not pending organization review")
	}
	return c.JSON(fiber.Map{"message": "Course approved by organization", "data": result})
}

// OrgRejectCourse — POST /api/organizations/:organization_id/courses/:id/reject  body {"reason": "..."}.
func (h *ApprovalHandler) OrgRejectCourse(c *fiber.Ctx) error {
	orgID, courseID, actorID, ok := orgCourseReviewParams(c)
	if !ok {
		return nil
	}
	reason, err := parseRejectReason(c)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Invalid request body", "error": err.Error()})
	}
	result, err := h.courseReview.OrgReject(c.Context(), orgID, courseID, actorID, reason)
	if err != nil {
		return courseReviewError(c, err, "Course is not pending organization review")
	}
	return c.JSON(fiber.Map{"message": "Course rejected by organization", "data": result})
}

// orgCourseReviewParams: organization_id và id khoá trên URL, người gọi. Trả ok=false khi đã ghi phản hồi lỗi.
func orgCourseReviewParams(c *fiber.Ctx) (orgID, courseID, actorID uuid.UUID, ok bool) {
	orgID, err := uuid.Parse(c.Params("organization_id"))
	if err != nil {
		_ = invalidIDResponse(c, "ID tổ chức không hợp lệ.")
		return
	}
	courseID, err = uuid.Parse(c.Params("id"))
	if err != nil {
		_ = invalidIDResponse(c, "ID khoá học không hợp lệ.")
		return
	}
	actorID, ok = actorFromLocals(c)
	if !ok {
		_ = unauthorized(c)
	}
	return
}
