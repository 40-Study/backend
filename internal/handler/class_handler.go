package handler

import (
	"errors"
	"strings"
	"time"

	"study.com/v1/internal/apperr"
	"study.com/v1/internal/utils"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
)

type ClassHandlerInterface interface {
	CreateClass(c *fiber.Ctx) error
	GetAllClasses(c *fiber.Ctx) error
	GetMyClasses(c *fiber.Ctx) error
	GetClassByID(c *fiber.Ctx) error
	UpdateClass(c *fiber.Ctx) error
	DeleteClass(c *fiber.Ctx) error
	GetClassesByCourseID(c *fiber.Ctx) error
	CreateClassForCourse(c *fiber.Ctx) error
	AssignTeacherToClass(c *fiber.Ctx) error
	RemoveTeacherFromClass(c *fiber.Ctx) error
	GetTeachersByClass(c *fiber.Ctx) error
	EnrollStudentToClass(c *fiber.Ctx) error
	RemoveStudentFromClass(c *fiber.Ctx) error
	GetStudentsByClass(c *fiber.Ctx) error
}

type ClassHandler struct {
	service     service.ClassServiceInterface
	permChecker *middleware.PermissionChecker
}

func NewClassHandler(service service.ClassServiceInterface, permChecker *middleware.PermissionChecker) *ClassHandler {
	return &ClassHandler{service: service, permChecker: permChecker}
}

// classErrorStatus ánh xạ lỗi phân quyền (H-11) sang HTTP status phù hợp; trả 0 khi không
// nhận diện được (để caller giữ nguyên xử lý 400/500 hiện có) — cùng pattern gradeErrorStatus.
func classErrorStatus(err error) int {
	switch {
	case errors.Is(err, service.ErrClassNotFound):
		// S4: lớp không tồn tại hoặc người gọi không xem được lớp — không phân biệt để không dò được id.
		return fiber.StatusNotFound
	case service.IsPlatformFeeLockError(err):
		// Phí sàn: lớp của đối tác hết hạn (PARTNER_FEE_EXPIRED cho học viên, PLATFORM_FEE_EXPIRED cho người quản lý).
		return fiber.StatusForbidden
	case errors.Is(err, service.ErrNotClassTeacher),
		errors.Is(err, service.ErrNotClassOwner),
		errors.Is(err, service.ErrNotCourseInstructor),
		errors.Is(err, service.ErrNotOrgMember),
		errors.Is(err, service.ErrNotTeacher),
		errors.Is(err, service.ErrPrimaryTeacherForbidden),
		errors.Is(err, service.ErrClassDeleteAdminOnly),
		errors.Is(err, service.ErrClassStudentRemoveForbidden):
		return fiber.StatusForbidden
	case errors.Is(err, service.ErrTeacherNotOrgMember), errors.Is(err, service.ErrStudentNotEnrolledInCourse),
		errors.Is(err, service.ErrInvalidPrimaryTeacher), errors.Is(err, service.ErrOrgNotFound),
		service.IsCourseNotFoundForClass(err):
		// ErrOrgNotFound / khoá không tồn tại giữ 400 như trước (client cũ), chỉ thêm mã ORG_NOT_FOUND / COURSE_NOT_FOUND.
		// 400 kèm mã ổn định (classErrorBody): lỗi dữ liệu đầu vào của người gọi, không phải vi phạm luật nghiệp vụ của lớp.
		return fiber.StatusBadRequest
	case errors.Is(err, service.ErrClassArchived), errors.Is(err, service.ErrClassStudentPaid),
		errors.Is(err, service.ErrClassHasStudents), errors.Is(err, service.ErrClassHasPaidStudents),
		errors.Is(err, service.ErrClassEndDatePastWithStudents):
		// W3-BE: ghi vào lớp đã lưu trữ. Học viên đã thanh toán khoá thì không gỡ khỏi lớp được.
		return fiber.StatusConflict
	case errors.Is(err, service.ErrCourseNotCohort), errors.Is(err, service.ErrClassCapacityBelowEnrolled),
		errors.Is(err, service.ErrClassInvalidDateRange):
		// 422 kèm mã ổn định (classErrorBody): khoá tự học không có lớp, sĩ số thấp hơn số học viên, khoảng ngày ngược.
		return fiber.StatusUnprocessableEntity
	default:
		// GD1 B1d: gắn phòng học (ERR_ROOM_INVALID / ERR_ROOM_ORG_CLASS_ONLY 400, ERR_ROOM_BUSY 409).
		if known, ok := service.IsOrgBranchError(err); ok {
			return known.Status
		}
		return 0
	}
}

// assignmentWriteFail: lỗi của thao tác ghi bài tập. Lớp đã lưu trữ là 409 CLASS_ARCHIVED (cùng hợp đồng với các
// route ghi khác của lớp); lỗi khác là 500 ERR_INTERNAL chung.
func assignmentWriteFail(c *fiber.Ctx, err error) error {
	if errors.Is(err, service.ErrClassArchived) {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"code": "CLASS_ARCHIVED", "message": err.Error(), "error": err.Error()})
	}
	if errors.Is(err, service.ErrAssignmentHasSubmissions) {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"code": "ERR_ASSIGNMENT_HAS_SUBMISSIONS", "message": err.Error(), "error": err.Error()})
	}
	if errors.Is(err, service.ErrDueDateInPast) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_DUE_DATE_IN_PAST", "message": err.Error(), "error": err.Error()})
	}
	// Lỗi nghiệp vụ có mã (ASSIGNMENT_NO_TEST_CASES, ...) trả đúng status/code/message của nó.
	var coded *service.ContestError
	var invalid *service.ContestValidationError
	if errors.As(err, &coded) || errors.As(err, &invalid) {
		return respondContestError(c, err)
	}
	// QA7 review M2: lỗi không xác định (DB, ...) log phía server + 500 ERR_INTERNAL chung, không đưa err.Error() ra body.
	return RespondServiceError(c, err, internalErrorMessage)
}

// classErrorBody: thân JSON của lỗi đã ánh xạ. Hai lỗi nghiệp vụ mới mang mã ổn định để web hiện câu tiếng Việt
// mà không so khớp chuỗi tiếng Anh (cùng kiểu ROLE_IN_USE ở role_handler).
func classErrorBody(err error) fiber.Map {
	if known, ok := service.IsOrgBranchError(err); ok {
		return knownErrorBody(known)
	}
	body := fiber.Map{"message": err.Error()}
	var known *apperr.KnownError
	if service.IsPlatformFeeLockError(err) && errors.As(err, &known) {
		body["code"] = known.Code
	}
	switch {
	case errors.Is(err, service.ErrTeacherNotOrgMember):
		body["code"] = "TEACHER_NOT_ORG_MEMBER"
	case errors.Is(err, service.ErrStudentNotEnrolledInCourse):
		body["code"] = "STUDENT_NOT_ENROLLED_IN_COURSE"
	case errors.Is(err, service.ErrClassDeleteAdminOnly):
		body["code"] = "CLASS_DELETE_ADMIN_ONLY"
	case errors.Is(err, service.ErrClassArchived):
		body["code"] = "CLASS_ARCHIVED"
	case errors.Is(err, service.ErrCourseNotCohort):
		body["code"] = service.CourseNotCohortCode
	case errors.Is(err, service.ErrClassCapacityBelowEnrolled):
		body["code"] = service.ClassCapacityBelowEnrolledCode
	case errors.Is(err, service.ErrClassInvalidDateRange):
		body["code"] = service.ClassInvalidDateRangeCode
	case errors.Is(err, service.ErrNotTeacher):
		body["code"] = "NOT_TEACHER"
	case errors.Is(err, service.ErrNotOrgMember):
		body["code"] = "NOT_ORG_MEMBER"
	case errors.Is(err, service.ErrInvalidPrimaryTeacher):
		body["code"] = "INVALID_PRIMARY_TEACHER"
	case errors.Is(err, service.ErrPrimaryTeacherForbidden):
		body["code"] = "PRIMARY_TEACHER_FORBIDDEN"
	case errors.Is(err, service.ErrOrgNotFound):
		body["code"] = "ORG_NOT_FOUND"
		body["error"] = err.Error() // giữ trường error của phản hồi 400 cũ
	case service.IsCourseNotFoundForClass(err):
		body["code"] = "COURSE_NOT_FOUND"
		body["error"] = err.Error()
	case errors.Is(err, service.ErrClassStudentRemoveForbidden):
		body["code"] = service.ClassStudentRemoveForbiddenCode
	case errors.Is(err, service.ErrClassStudentPaid):
		body["code"] = service.ClassStudentPaidCode
	case errors.Is(err, service.ErrClassHasStudents):
		body["code"] = service.ClassHasStudentsCode
	case errors.Is(err, service.ErrClassHasPaidStudents):
		body["code"] = service.ClassHasPaidStudentsCode
	case errors.Is(err, service.ErrClassEndDatePastWithStudents):
		body["code"] = service.ClassEndDatePastWithStudentsCode
	}
	return body
}

// validateCreateClass (GD1 B1c): tên lớp (bỏ khoảng trắng hai đầu) 2–255 ký tự và các luật khác khai trên CreateClassDTO
// -> 400 ERR_VALIDATION. ok=false thì đã ghi phản hồi.
func validateCreateClass(c *fiber.Ctx, req *dto.CreateClassDTO) (bool, error) {
	req.Name = strings.TrimSpace(req.Name)
	errs := utils.ValidateStruct(req)
	start, startOK := parseClassDate(req.StartDate)
	end, endOK := parseClassDate(req.EndDate)
	if !startOK {
		errs = append(errs, utils.ValidationError{Field: "start_date", Tag: "date", Message: "Ngày bắt đầu phải có dạng YYYY-MM-DD."})
	}
	if !endOK {
		errs = append(errs, utils.ValidationError{Field: "end_date", Tag: "date", Message: "Ngày kết thúc phải có dạng YYYY-MM-DD."})
	}
	if start != nil && end != nil && end.Before(*start) {
		errs = append(errs, utils.ValidationError{Field: "end_date", Tag: "gtefield", Message: "Ngày kết thúc không được trước ngày bắt đầu."})
	}
	if len(errs) > 0 {
		return false, fieldValidationFailed(c, errs...)
	}
	return true, nil
}

// parseClassDate: ngày YYYY-MM-DD của lớp; nil = không gửi (hợp lệ). ok=false khi sai định dạng.
func parseClassDate(v *string) (*time.Time, bool) {
	if v == nil {
		return nil, true
	}
	t, err := time.Parse("2006-01-02", *v)
	if err != nil {
		return nil, false
	}
	return &t, true
}

func (h *ClassHandler) CreateClass(c *fiber.Ctx) error {
	var req dto.CreateClassDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body",
			"error":   err.Error(),
		})
	}

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}
	if ok, err := validateCreateClass(c, &req); !ok {
		return err
	}

	class, err := h.service.CreateClass(c.Context(), actorUserID, isAdminActor(c, h.permChecker, actorUserID), req)
	if err != nil {
		if status := classErrorStatus(err); status != 0 {
			return c.Status(status).JSON(classErrorBody(err))
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to create class",
			"error":   err.Error(),
		})
	}

	auditClassResult(c, class, nil)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message": "Class created successfully",
		"data":    class,
	})
}

func (h *ClassHandler) CreateClassForCourse(c *fiber.Ctx) error {
	courseID, err := uuid.Parse(c.Params("course_id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid course ID",
			"error":   err.Error(),
		})
	}

	var req dto.CreateClassDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body",
			"error":   err.Error(),
		})
	}
	req.CourseID = &courseID

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}
	if ok, err := validateCreateClass(c, &req); !ok {
		return err
	}

	class, err := h.service.CreateClass(c.Context(), actorUserID, isAdminActor(c, h.permChecker, actorUserID), req)
	if err != nil {
		if status := classErrorStatus(err); status != 0 {
			return c.Status(status).JSON(classErrorBody(err))
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to create class",
			"error":   err.Error(),
		})
	}

	auditClassResult(c, class, nil)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message": "Class created successfully",
		"data":    class,
	})
}

func (h *ClassHandler) GetAllClasses(c *fiber.Ctx) error {
	page := c.QueryInt("page", 1)
	pageSize := c.QueryInt("page_size", 20)
	keyword := c.Query("keyword")
	status := c.Query("status")

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}
	classes, err := h.service.GetAllClasses(c.Context(), actorUserID, isAdminActor(c, h.permChecker, actorUserID), page, pageSize, keyword, status)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve classes",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Classes retrieved successfully",
		"data":    classes,
	})
}

// GetOrganizationClasses: GET /organizations/:organization_id/classes. Router đã đòi ORG_CLASSES_VIEW/MANAGE trên đúng tổ chức
// (RequireOrgAnyPermission), nên ở đây chỉ phân tích tham số.
func (h *ClassHandler) GetOrganizationClasses(c *fiber.Ctx) error {
	orgID, err := uuid.Parse(c.Params("organization_id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Invalid organization ID"})
	}
	classes, err := h.service.GetOrganizationClasses(c.Context(), orgID, c.QueryInt("page", 1), c.QueryInt("page_size", 20), c.Query("keyword"), c.Query("status"))
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve organization classes",
			"error":   err.Error(),
		})
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Classes retrieved successfully",
		"data":    classes,
	})
}

// SearchEnrollableStudents: GET /classes/:id/enrollable-students?keyword= — ô chọn học viên để ghi danh (B-12).
func (h *ClassHandler) SearchEnrollableStudents(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Invalid class ID"})
	}
	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}
	students, err := h.service.SearchEnrollableStudents(c.Context(), classID, actorUserID, isAdminActor(c, h.permChecker, actorUserID), c.Query("keyword"))
	if err != nil {
		status := fiber.StatusInternalServerError
		switch {
		case errors.Is(err, service.ErrClassNotFound):
			status = fiber.StatusNotFound
		case errors.Is(err, service.ErrNotClassTeacher):
			status = fiber.StatusForbidden
		}
		return c.Status(status).JSON(fiber.Map{"message": "Failed to search students", "error": err.Error()})
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Students retrieved successfully",
		"data":    fiber.Map{"students": students},
	})
}

// SearchAssignableTeachers: GET /classes/:id/assignable-teachers?keyword= — ô chọn giảng viên để gán vào lớp (W2-A).
func (h *ClassHandler) SearchAssignableTeachers(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Invalid class ID"})
	}
	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}
	teachers, err := h.service.SearchAssignableTeachers(c.Context(), classID, actorUserID, isAdminActor(c, h.permChecker, actorUserID), c.Query("keyword"))
	if err != nil {
		if status := classErrorStatus(err); status != 0 {
			return c.Status(status).JSON(classErrorBody(err))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"message": "Failed to search teachers", "error": err.Error()})
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Teachers retrieved successfully",
		"data":    fiber.Map{"teachers": teachers},
	})
}

func (h *ClassHandler) GetClassesByCourseID(c *fiber.Ctx) error {
	courseID, err := uuid.Parse(c.Params("course_id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid course ID",
			"error":   err.Error(),
		})
	}

	classes, err := h.service.GetClassesByCourseID(c.Context(), courseID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to get classes",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Classes retrieved successfully",
		"data":    classes,
	})
}

func (h *ClassHandler) GetMyClasses(c *fiber.Ctx) error {
	teacherID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || teacherID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	classes, err := h.service.GetMyClasses(c.Context(), teacherID, isAdminActor(c, h.permChecker, teacherID))
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve classes",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Classes retrieved successfully",
		"data": fiber.Map{
			"classes": classes,
		},
	})
}

func (h *ClassHandler) GetClassByID(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		// QA T13: id không phải UUID thì không thể trỏ tới lớp nào => 404 như id hợp lệ nhưng không có.
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"message": "Class not found",
			"error":   err.Error(),
		})
	}

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}

	class, err := h.service.GetClassByID(c.Context(), id, actorUserID, isAdminActor(c, h.permChecker, actorUserID))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"message": "Class not found",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Class retrieved successfully",
		"data":    class,
	})
}

func (h *ClassHandler) UpdateClass(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	// H-11: chỉ giáo viên của lớp hoặc admin mới sửa được.
	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	var req dto.UpdateClassDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body",
			"error":   err.Error(),
		})
	}

	isAdmin := isAdminActor(c, h.permChecker, actorUserID)
	activating := h.isActivation(c, id, actorUserID, req)
	class, err := h.service.UpdateClass(c.Context(), id, actorUserID, isAdmin, req)
	if err != nil {
		if status := classErrorStatus(err); status != 0 {
			return c.Status(status).JSON(classErrorBody(err))
		}
		var known *apperr.KnownError
		if errors.As(err, &known) {
			return RespondServiceError(c, err, "Failed to update class")
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to update class",
			"error":   err.Error(),
		})
	}

	if activating {
		auditClassResult(c, class, nil)
	} else {
		middleware.SkipAudit(c) // PUT chỉ ghi nhật ký khi kích hoạt lớp (class.activate)
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Class updated successfully",
		"data":    class,
	})
}

func (h *ClassHandler) DeleteClass(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	// H-11: chỉ giáo viên của lớp hoặc admin mới xóa được.
	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	hardDelete := c.QueryBool("hard_delete", false)

	isAdmin := isAdminActor(c, h.permChecker, actorUserID)
	if err := h.service.DeleteClass(c.Context(), id, actorUserID, isAdmin, hardDelete); err != nil {
		if status := classErrorStatus(err); status != 0 {
			return c.Status(status).JSON(classErrorBody(err))
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to delete class",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Class deleted successfully",
	})
}

// Teacher-Class

func (h *ClassHandler) AssignTeacherToClass(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	var req dto.AssignTeacherDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body",
			"error":   err.Error(),
		})
	}

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}

	tc, err := h.service.AssignTeacherToClass(c.Context(), classID, actorUserID, isAdminActor(c, h.permChecker, actorUserID), req)
	if err != nil {
		if status := classErrorStatus(err); status != 0 {
			return c.Status(status).JSON(classErrorBody(err))
		}
		// Một giảng viên chính mỗi lớp, lớp cá nhân chỉ thêm trợ giảng: 409 kèm mã ổn định.
		if handled, sendErr := respondIfKnownError(c, err); handled {
			return sendErr
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to assign teacher",
			"error":   err.Error(),
		})
	}

	h.auditClassByID(c, classID, actorUserID, map[string]any{"teacher_id": req.TeacherID.String(), "role": tc.Role})
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message": "Teacher assigned successfully",
		"data":    tc,
	})
}

func (h *ClassHandler) RemoveTeacherFromClass(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	teacherID, err := uuid.Parse(c.Params("teacherId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid teacher ID",
			"error":   err.Error(),
		})
	}

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}

	if err := h.service.RemoveTeacherFromClass(c.Context(), classID, teacherID, actorUserID, isAdminActor(c, h.permChecker, actorUserID)); err != nil {
		if status := classErrorStatus(err); status != 0 {
			return c.Status(status).JSON(classErrorBody(err))
		}
		// Discord #5: tự gỡ mình khỏi lớp cá nhân là 403 PERSONAL_CLASS_SELF_REMOVAL.
		if handled, sendErr := respondIfKnownError(c, err); handled {
			return sendErr
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to remove teacher",
			"error":   err.Error(),
		})
	}

	h.auditClassByID(c, classID, actorUserID, map[string]any{"teacher_id": teacherID.String()})
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Teacher removed successfully",
	})
}

func (h *ClassHandler) GetTeachersByClass(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	page := c.QueryInt("page", 1)
	pageSize := c.QueryInt("page_size", 20)

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}
	teachers, err := h.service.GetTeachersByClass(c.Context(), classID, actorUserID, isAdminActor(c, h.permChecker, actorUserID), page, pageSize)
	if err != nil {
		if status := classErrorStatus(err); status != 0 {
			return c.Status(status).JSON(classErrorBody(err))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve teachers",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Teachers retrieved successfully",
		"data":    teachers,
	})
}

// Student-Class

func (h *ClassHandler) EnrollStudentToClass(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	// H-11: chỉ giáo viên của lớp hoặc admin mới thêm học sinh được.
	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	var req dto.EnrollStudentDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body",
			"error":   err.Error(),
		})
	}

	isAdmin := isAdminActor(c, h.permChecker, actorUserID)
	sc, err := h.service.EnrollStudentToClass(c.Context(), classID, actorUserID, isAdmin, req)
	if err != nil {
		if status := classErrorStatus(err); status != 0 {
			return c.Status(status).JSON(classErrorBody(err))
		}
		var known *apperr.KnownError
		if errors.As(err, &known) {
			return RespondServiceError(c, err, "Failed to enroll student")
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to enroll student",
			"error":   err.Error(),
		})
	}

	h.auditClassByID(c, classID, actorUserID, map[string]any{"student_id": req.StudentID.String()})
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message": "Student enrolled successfully",
		"data":    sc,
	})
}

func (h *ClassHandler) RemoveStudentFromClass(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	studentID, err := uuid.Parse(c.Params("studentId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid student ID",
			"error":   err.Error(),
		})
	}

	// H-11: chỉ giáo viên của lớp hoặc admin mới xóa học sinh được.
	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	isAdmin := isAdminActor(c, h.permChecker, actorUserID)
	if err := h.service.RemoveStudentFromClass(c.Context(), classID, studentID, actorUserID, isAdmin); err != nil {
		if status := classErrorStatus(err); status != 0 {
			return c.Status(status).JSON(classErrorBody(err))
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to remove student",
			"error":   err.Error(),
		})
	}

	h.auditClassByID(c, classID, actorUserID, map[string]any{"student_id": studentID.String()})
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Student removed successfully",
	})
}

func (h *ClassHandler) GetStudentsByClass(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	// H-11: danh sách học sinh (email/tên/avatar) chỉ cho giáo viên của lớp hoặc admin xem.
	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	page := c.QueryInt("page", 1)
	pageSize := c.QueryInt("page_size", 20)

	isAdmin := isAdminActor(c, h.permChecker, actorUserID)
	students, err := h.service.GetStudentsByClass(c.Context(), classID, actorUserID, isAdmin, page, pageSize)
	if err != nil {
		if status := classErrorStatus(err); status != 0 {
			return c.Status(status).JSON(classErrorBody(err))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve students",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Students retrieved successfully",
		"data":    students,
	})
}
