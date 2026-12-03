package handler

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

type ParentDashboardHandler struct {
	svc service.ParentDashboardServiceInterface
	// child: các route chỉ-đọc mới (lớp, chi tiết bài tập, insight, gợi ý khoá) — parent_child_handler.go.
	child service.ParentChildServiceInterface
}

func NewParentDashboardHandler(svc service.ParentDashboardServiceInterface) *ParentDashboardHandler {
	return &ParentDashboardHandler{svc: svc}
}

// WithChildService gắn service cho các route ở parent_child_handler.go. Dùng setter thay vì đổi chữ ký constructor để
// không phải sửa mọi chỗ (và test) đang tạo handler chỉ với dashboard service.
func (h *ParentDashboardHandler) WithChildService(child service.ParentChildServiceInterface) *ParentDashboardHandler {
	h.child = child
	return h
}

// GetChildOverview GET /parent/children/:id/overview
func (h *ParentDashboardHandler) GetChildOverview(c *fiber.Ctx) error {
	parentID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || parentID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập để tiếp tục."})
	}

	childID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_ID", "message": "ID học sinh không hợp lệ."})
	}

	overview, err := h.svc.GetChildOverview(c.Context(), parentID, childID)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}

	return c.JSON(fiber.Map{
		"message": "success",
		"data":    overview,
	})
}

// GetChildCourses GET /parent/children/:id/courses
func (h *ParentDashboardHandler) GetChildCourses(c *fiber.Ctx) error {
	parentID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || parentID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập để tiếp tục."})
	}

	childID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_ID", "message": "ID học sinh không hợp lệ."})
	}

	page := c.QueryInt("page", 1)
	pageSize := c.QueryInt("page_size", 20)

	courses, err := h.svc.GetChildCourses(c.Context(), parentID, childID, page, pageSize)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}

	return c.JSON(fiber.Map{
		"message": "success",
		"data":    courses,
	})
}

// GetChildGrades GET /parent/children/:id/grades
func (h *ParentDashboardHandler) GetChildGrades(c *fiber.Ctx) error {
	parentID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || parentID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập để tiếp tục."})
	}

	childID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_ID", "message": "ID học sinh không hợp lệ."})
	}

	grades, err := h.svc.GetChildGrades(c.Context(), parentID, childID)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}

	return c.JSON(fiber.Map{
		"message": "success",
		"data":    grades,
	})
}

// GetChildSchedule GET /parent/children/:id/schedule
func (h *ParentDashboardHandler) GetChildSchedule(c *fiber.Ctx) error {
	parentID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || parentID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập để tiếp tục."})
	}

	childID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_ID", "message": "ID học sinh không hợp lệ."})
	}

	q := dto.ChildScheduleQuery{Page: c.QueryInt("page", 1), PageSize: c.QueryInt("page_size", 0)}
	for _, p := range []struct {
		name string
		dst  *time.Time
	}{{"from", &q.From}, {"to", &q.To}} {
		raw := c.Query(p.name)
		if raw == "" {
			continue
		}
		d, err := time.Parse("2006-01-02", raw)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VALIDATION", "message": "Ngày phải có dạng YYYY-MM-DD."})
		}
		*p.dst = d
	}

	schedule, err := h.svc.GetChildScheduleRange(c.Context(), parentID, childID, q)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}

	return c.JSON(fiber.Map{
		"message": "success",
		"data":    schedule,
	})
}

// GetChildTimetable GET /parent/children/:id/timetable
func (h *ParentDashboardHandler) GetChildTimetable(c *fiber.Ctx) error {
	parentID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || parentID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập để tiếp tục."})
	}

	childID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_ID", "message": "ID học sinh không hợp lệ."})
	}

	timetable, err := h.svc.GetChildTimetable(c.Context(), parentID, childID)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}

	return c.JSON(fiber.Map{
		"message": "success",
		"data":    timetable,
	})
}

// GetChildAttendance GET /parent/children/:id/attendance
func (h *ParentDashboardHandler) GetChildAttendance(c *fiber.Ctx) error {
	parentID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || parentID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập để tiếp tục."})
	}

	childID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_ID", "message": "ID học sinh không hợp lệ."})
	}

	page := c.QueryInt("page", 1)
	pageSize := c.QueryInt("page_size", 20)

	attendance, err := h.svc.GetChildAttendance(c.Context(), parentID, childID, page, pageSize)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}

	return c.JSON(fiber.Map{
		"message": "success",
		"data":    attendance,
	})
}

// GetChildAssignments GET /parent/children/:id/assignments
func (h *ParentDashboardHandler) GetChildAssignments(c *fiber.Ctx) error {
	parentID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || parentID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập để tiếp tục."})
	}

	childID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_ID", "message": "ID học sinh không hợp lệ."})
	}

	page := c.QueryInt("page", 1)
	pageSize := c.QueryInt("page_size", 20)

	// ?status= (#13): lọc theo trạng thái dòng; service trả 400 nếu giá trị lạ.
	assignments, err := h.svc.GetChildAssignments(c.Context(), parentID, childID, c.Query("status"), page, pageSize)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}

	return c.JSON(fiber.Map{
		"message": "success",
		"data":    assignments,
	})
}
