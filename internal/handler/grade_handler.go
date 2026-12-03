package handler

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

type GradeHandler struct {
	service service.GradeServiceInterface
}

func NewGradeHandler(service service.GradeServiceInterface) *GradeHandler {
	return &GradeHandler{service: service}
}

// gradeErrorStatus ánh xạ lỗi phân quyền (C-13) sang HTTP status phù hợp; trả 0 khi không
// nhận diện được (để caller giữ nguyên xử lý 400/500 hiện có).
func gradeErrorStatus(err error) int {
	if service.IsPlatformFeeLockError(err) {
		return fiber.StatusForbidden
	}
	if _, status := gradebookErrorCode(err); status != 0 {
		return status
	}
	switch err {
	case service.ErrNotClassTeacher:
		return fiber.StatusForbidden
	case service.ErrClassArchived:
		// W3-BE: ghi vào lớp đã lưu trữ.
		return fiber.StatusConflict
	case service.ErrClassNotFound:
		// Người không xem được lớp: 404 để không dò được id lớp (ensureClassGrade).
		return fiber.StatusNotFound
	default:
		return 0
	}
}

// gradebookErrorCode: mã lỗi + HTTP status của các lỗi sổ điểm theo cột / khoá sau chốt (errors.Is vì lô điểm
// bọc lỗi kèm số dòng). Trả ("", 0) khi không phải các lỗi này.
func gradebookErrorCode(err error) (string, int) {
	switch {
	case errors.Is(err, service.ErrGradesFinalized):
		return service.GradesFinalizedCode, fiber.StatusConflict
	case errors.Is(err, service.ErrGradeAlreadyInColumn):
		return service.GradeAlreadyInColumnCode, fiber.StatusConflict
	case errors.Is(err, service.ErrGradeColumnNotFound):
		return service.GradeColumnNotFoundCode, fiber.StatusBadRequest
	case errors.Is(err, service.ErrGradeColumnAmbiguous):
		return service.GradeColumnAmbiguousCode, fiber.StatusBadRequest
	case errors.Is(err, service.ErrGradeColumnMaxBelowScores):
		return service.GradeColumnMaxBelowScoresCode, fiber.StatusBadRequest
	case errors.Is(err, service.ErrGradeColumnMaxChangeHasGrades), errors.Is(err, service.ErrGradeColumnDeleteHasGrades):
		return service.GradeColumnHasGradesCode, fiber.StatusConflict
	case errors.Is(err, service.ErrNoGradesToFinalize):
		return service.NoGradesToFinalizeCode, fiber.StatusConflict
	case errors.Is(err, service.ErrGradeColumnWeightOutOfRange):
		return service.GradeColumnWeightInvalidCode, fiber.StatusBadRequest
	case errors.Is(err, service.ErrFinalGradeOverrideInvalid):
		return service.FinalGradeOverrideInvalidCode, fiber.StatusBadRequest
	}
	return "", 0
}

// gradeColumnValidationBody: lỗi validate của cột điểm. Trọng số sai (không thuộc (0, 1]) trả câu tiếng Việt + mã
// GRADE_COLUMN_WEIGHT_INVALID như lỗi của service; lỗi trường khác giữ dạng "Validation failed" cũ.
func gradeColumnValidationBody(errs []utils.ValidationError) fiber.Map {
	for _, e := range errs {
		if e.Field == "weight" {
			return fiber.Map{"message": service.ErrGradeColumnWeightOutOfRange.Error(), "code": service.GradeColumnWeightInvalidCode, "errors": errs}
		}
	}
	return fiber.Map{"message": "Validation failed", "errors": errs}
}

// gradeErrorBody = classErrorBody + mã lỗi sổ điểm.
func gradeErrorBody(err error) fiber.Map {
	body := classErrorBody(err)
	if code, _ := gradebookErrorCode(err); code != "" {
		body["code"] = code
	}
	return body
}

// ============================================================================
// GRADE COLUMN
// ============================================================================

func (h *GradeHandler) CreateGradeColumn(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	var req dto.CreateGradeColumnDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body",
			"error":   err.Error(),
		})
	}

	if errs := utils.ValidateStruct(req); errs != nil {
		return c.Status(fiber.StatusBadRequest).JSON(gradeColumnValidationBody(errs))
	}

	column, err := h.service.CreateGradeColumn(c.Context(), classID, actorUserID, req)
	if err != nil {
		if status := gradeErrorStatus(err); status != 0 {
			return c.Status(status).JSON(gradeErrorBody(err))
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to create grade column",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message": "Grade column created successfully",
		"data":    column,
	})
}

func (h *GradeHandler) GetGradeColumns(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}

	columns, err := h.service.GetGradeColumns(c.Context(), classID, actorUserID)
	if err != nil {
		if status := gradeErrorStatus(err); status != 0 {
			return c.Status(status).JSON(fiber.Map{"message": "Forbidden", "error": err.Error()})
		}
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve grade columns",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Grade columns retrieved successfully",
		"data":    columns,
	})
}

func (h *GradeHandler) UpdateGradeColumn(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid grade column ID",
			"error":   err.Error(),
		})
	}

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	var req dto.UpdateGradeColumnDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body",
			"error":   err.Error(),
		})
	}

	if errs := utils.ValidateStruct(req); errs != nil {
		return c.Status(fiber.StatusBadRequest).JSON(gradeColumnValidationBody(errs))
	}

	column, err := h.service.UpdateGradeColumn(c.Context(), classID, id, actorUserID, req)
	if err != nil {
		if status := gradeErrorStatus(err); status != 0 {
			return c.Status(status).JSON(gradeErrorBody(err))
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to update grade column",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Grade column updated successfully",
		"data":    column,
	})
}

func (h *GradeHandler) DeleteGradeColumn(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid grade column ID",
			"error":   err.Error(),
		})
	}

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	if err := h.service.DeleteGradeColumn(c.Context(), classID, id, actorUserID); err != nil {
		if status := gradeErrorStatus(err); status != 0 {
			return c.Status(status).JSON(gradeErrorBody(err))
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to delete grade column",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Grade column deleted successfully",
	})
}

func (h *GradeHandler) ReorderGradeColumns(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	var req dto.ReorderGradeColumnsDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body",
			"error":   err.Error(),
		})
	}

	if errs := utils.ValidateStruct(req); errs != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Validation failed",
			"errors":  errs,
		})
	}

	if err := h.service.ReorderGradeColumns(c.Context(), classID, actorUserID, req); err != nil {
		if status := gradeErrorStatus(err); status != 0 {
			return c.Status(status).JSON(gradeErrorBody(err))
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to reorder grade columns",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Grade columns reordered successfully",
	})
}

// ============================================================================
// GRADE
// ============================================================================

func (h *GradeHandler) CreateGrade(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	gradedBy, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	var req dto.CreateGradeDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body",
			"error":   err.Error(),
		})
	}

	if errs := utils.ValidateStruct(req); errs != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Validation failed",
			"errors":  errs,
		})
	}

	grade, err := h.service.CreateGrade(c.Context(), classID, gradedBy, req)
	if err != nil {
		if status := gradeErrorStatus(err); status != 0 {
			return c.Status(status).JSON(gradeErrorBody(err))
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to create grade",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message": "Grade created successfully",
		"data":    grade,
	})
}

func (h *GradeHandler) GetGradesByClass(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	gradeBook, err := h.service.GetGradesByClass(c.Context(), classID, actorUserID)
	if err != nil {
		if status := gradeErrorStatus(err); status != 0 {
			return c.Status(status).JSON(gradeErrorBody(err))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve grades",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Grades retrieved successfully",
		"data":    gradeBook,
	})
}

func (h *GradeHandler) GetStudentGrades(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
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

	requesterID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	grades, err := h.service.GetStudentGrades(c.Context(), classID, studentID, requesterID)
	if err != nil {
		if status := gradeErrorStatus(err); status != 0 {
			return c.Status(status).JSON(gradeErrorBody(err))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve student grades",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Student grades retrieved successfully",
		"data":    grades,
	})
}

func (h *GradeHandler) UpdateGrade(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid grade ID",
			"error":   err.Error(),
		})
	}

	gradedBy, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	var req dto.UpdateGradeDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body",
			"error":   err.Error(),
		})
	}

	grade, err := h.service.UpdateGrade(c.Context(), id, gradedBy, req)
	if err != nil {
		if status := gradeErrorStatus(err); status != 0 {
			return c.Status(status).JSON(gradeErrorBody(err))
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to update grade",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Grade updated successfully",
		"data":    grade,
	})
}

func (h *GradeHandler) DeleteGrade(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid grade ID",
			"error":   err.Error(),
		})
	}

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	if err := h.service.DeleteGrade(c.Context(), id, actorUserID); err != nil {
		if status := gradeErrorStatus(err); status != 0 {
			return c.Status(status).JSON(gradeErrorBody(err))
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to delete grade",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Grade deleted successfully",
	})
}

func (h *GradeHandler) BulkCreateGrades(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	gradedBy, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	var req dto.BulkCreateGradesDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body",
			"error":   err.Error(),
		})
	}

	if errs := utils.ValidateStruct(req); errs != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Validation failed",
			"errors":  errs,
		})
	}

	grades, err := h.service.BulkCreateGrades(c.Context(), classID, gradedBy, req)
	if err != nil {
		if status := gradeErrorStatus(err); status != 0 {
			return c.Status(status).JSON(gradeErrorBody(err))
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to create grades",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message": "Grades created successfully",
		"data":    grades,
	})
}

// ============================================================================
// FINAL GRADE
// ============================================================================

func (h *GradeHandler) CalculateFinalGrades(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	finalGrades, err := h.service.CalculateFinalGrades(c.Context(), classID, actorUserID)
	if err != nil {
		if status := gradeErrorStatus(err); status != 0 {
			return c.Status(status).JSON(gradeErrorBody(err))
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to calculate final grades",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message": "Final grades calculated successfully",
		"data":    finalGrades,
	})
}

func (h *GradeHandler) GetFinalGrades(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}

	finalGrades, err := h.service.GetFinalGrades(c.Context(), classID, actorUserID)
	if err != nil {
		if status := gradeErrorStatus(err); status != 0 {
			return c.Status(status).JSON(fiber.Map{"message": "Forbidden", "error": err.Error()})
		}
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve final grades",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Final grades retrieved successfully",
		"data":    finalGrades,
	})
}

func (h *GradeHandler) UpdateFinalGrade(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid final grade ID",
			"error":   err.Error(),
		})
	}

	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	var req dto.UpdateFinalGradeDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body",
			"error":   err.Error(),
		})
	}

	finalGrade, err := h.service.UpdateFinalGrade(c.Context(), classID, id, actorUserID, req)
	if err != nil {
		if status := gradeErrorStatus(err); status != 0 {
			return c.Status(status).JSON(gradeErrorBody(err))
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to update final grade",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Final grade updated successfully",
		"data":    finalGrade,
	})
}

func (h *GradeHandler) FinalizeFinalGrades(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	if err := h.service.FinalizeFinalGrades(c.Context(), classID, userID); err != nil {
		if status := gradeErrorStatus(err); status != 0 {
			return c.Status(status).JSON(gradeErrorBody(err))
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to finalize grades",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Final grades finalized successfully",
	})
}

// ============================================================================
// MY GRADES
// ============================================================================

func (h *GradeHandler) GetMyGrades(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	grades, err := h.service.GetMyGrades(c.Context(), userID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve grades",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Grades retrieved successfully",
		"data":    grades,
	})
}

func (h *GradeHandler) GetMyGradesByClass(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid class ID",
			"error":   err.Error(),
		})
	}

	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	grades, err := h.service.GetMyGradesByClass(c.Context(), userID, classID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve grades",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Grades retrieved successfully",
		"data":    grades,
	})
}
