package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// GetOrganizationCourses: GET /organizations/:organization_id/courses?status=&keyword=&instructor_id=&page=&page_size=.
// Router đã đòi ORG_COURSES_VIEW / ORG_COURSES_MANAGE / COURSES_APPROVE_OWN_ORG trên đúng tổ chức (RequireOrgAnyPermission), nên
// ở đây chỉ phân tích tham số. organization_id luôn lấy từ URL đã qua kiểm quyền, KHÔNG đọc từ query/body: người gọi không xem
// được khoá của tổ chức khác bằng cách gửi organization_id khác. Trả mọi trạng thái (nháp, chờ duyệt, đã xuất bản, từ chối, lưu trữ).
func (h *CourseHandler) GetOrganizationCourses(c *fiber.Ctx) error {
	orgID, err := uuid.Parse(c.Params("organization_id"))
	if err != nil {
		return invalidIDResponse(c, "ID tổ chức không hợp lệ.")
	}
	status := c.Query("status")
	if status != "" && !isCourseStatus(status) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VALIDATION", "message": "Trạng thái khoá học không hợp lệ."})
	}
	params := dto.CourseFilterParams{
		OrganizationID: &orgID,
		Status:         status,
		Keyword:        c.Query("keyword"),
		Page:           c.QueryInt("page", 1),
		PageSize:       c.QueryInt("page_size", 20),
	}
	if raw := c.Query("instructor_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return invalidIDResponse(c, "ID giảng viên không hợp lệ.")
		}
		params.InstructorID = &id
	}
	courses, err := h.service.GetAllCourses(c.Context(), params)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Organization courses retrieved successfully",
		"data":    courses,
	})
}

func isCourseStatus(v string) bool {
	for _, s := range model.CourseStatuses {
		if s == v {
			return true
		}
	}
	return false
}
