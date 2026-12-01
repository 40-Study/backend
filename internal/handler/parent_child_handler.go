package handler

import (
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/utils"
)

// Route chỉ-đọc mới của phụ huynh (QA Discord #7, #10-#12, #14). Envelope giống các route /parent/children/:id/* cũ:
// {"message":"success","data":...}; lỗi nghiệp vụ qua RespondServiceError.

// parentChildIDs đọc phụ huynh đang đăng nhập + id con. ok=false nghĩa là response lỗi đã được ghi.
func parentChildIDs(c *fiber.Ctx) (parentID, childID uuid.UUID, ok bool, err error) {
	parentID, isUser := c.Locals("user_id").(uuid.UUID)
	if !isUser || parentID == uuid.Nil {
		return uuid.Nil, uuid.Nil, false, c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập để tiếp tục."})
	}
	childID, parseErr := uuid.Parse(c.Params("id"))
	if parseErr != nil {
		return uuid.Nil, uuid.Nil, false, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_ID", "message": "ID học sinh không hợp lệ."})
	}
	return parentID, childID, true, nil
}

// resourceID: id lớp/bài tập không phải UUID thì không thể trỏ tới tài nguyên nào -> 404 như id hợp lệ mà không có.
func resourceID(c *fiber.Ctx, param, notFoundMessage string) (uuid.UUID, bool, error) {
	id, err := uuid.Parse(c.Params(param))
	if err != nil {
		return uuid.Nil, false, c.Status(fiber.StatusNotFound).JSON(fiber.Map{"code": "ERR_NOT_FOUND", "message": notFoundMessage})
	}
	return id, true, nil
}

func respondParentChild(c *fiber.Ctx, data interface{}, err error) error {
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return c.JSON(fiber.Map{"message": "success", "data": data})
}

// GetChildClasses GET /parent/children/:id/classes?page=&page_size=
func (h *ParentDashboardHandler) GetChildClasses(c *fiber.Ctx) error {
	parentID, childID, ok, err := parentChildIDs(c)
	if !ok {
		return err
	}
	out, err := h.child.ListChildClasses(c.Context(), parentID, childID, c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	return respondParentChild(c, out, err)
}

// GetChildClass GET /parent/children/:id/classes/:classId
func (h *ParentDashboardHandler) GetChildClass(c *fiber.Ctx) error {
	parentID, childID, ok, err := parentChildIDs(c)
	if !ok {
		return err
	}
	classID, ok, err := resourceID(c, "classId", "Không tìm thấy lớp học của học sinh này.")
	if !ok {
		return err
	}
	out, err := h.child.GetChildClass(c.Context(), parentID, childID, classID)
	return respondParentChild(c, out, err)
}

// GetChildAssignment GET /parent/children/:id/assignments/:assignmentId
func (h *ParentDashboardHandler) GetChildAssignment(c *fiber.Ctx) error {
	parentID, childID, ok, err := parentChildIDs(c)
	if !ok {
		return err
	}
	assignmentID, ok, err := resourceID(c, "assignmentId", "Không tìm thấy bài tập của học sinh này.")
	if !ok {
		return err
	}
	out, err := h.child.GetChildAssignment(c.Context(), parentID, childID, assignmentID)
	return respondParentChild(c, out, err)
}

// GetChildInsights GET /parent/children/:id/insights?period=week|month
func (h *ParentDashboardHandler) GetChildInsights(c *fiber.Ctx) error {
	parentID, childID, ok, err := parentChildIDs(c)
	if !ok {
		return err
	}
	// strings.Clone: chuỗi Query của Fiber trỏ vào buffer được dùng lại sau request, mà period được giữ trong DTO trả về.
	out, err := h.child.GetChildInsights(c.Context(), parentID, childID, strings.Clone(c.Query("period")))
	return respondParentChild(c, out, err)
}

// GetChildRecommendedCourses GET /parent/children/:id/recommended-courses?limit=10 (tối đa 20)
func (h *ParentDashboardHandler) GetChildRecommendedCourses(c *fiber.Ctx) error {
	parentID, childID, ok, err := parentChildIDs(c)
	if !ok {
		return err
	}
	out, err := h.child.GetRecommendedCourses(c.Context(), parentID, childID, c.QueryInt("limit", 10))
	return respondParentChild(c, out, err)
}

// GetChildLiveSessions GET /parent/children/:id/live-sessions?status=&page=&page_size=. Envelope giống GET /livestream
// ({data, total, page, page_size}, không bọc {"message","data"}) để web dùng chung kiểu danh sách buổi live; lỗi như các
// route phụ huynh khác.
func (h *ParentDashboardHandler) GetChildLiveSessions(c *fiber.Ctx) error {
	parentID, childID, ok, err := parentChildIDs(c)
	if !ok {
		return err
	}
	var statuses []string
	if raw := c.Query("status"); raw != "" {
		statuses = utils.SplitAndTrim(raw, ",")
	}
	out, err := h.child.ListChildLiveSessions(c.Context(), parentID, childID, statuses, c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return c.JSON(out)
}
