package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

type EnrollmentHandler struct {
	service service.EnrollmentServiceInterface
	// permChecker (F3, audit 260917-live): can de tinh isAdmin qua isAdminActor, truyen xuong
	// EnrollmentService.UpdateLessonProgress lam bypass luat khoa tuan tu — co the nil (test
	// khong truyen), isAdminActor fail-closed.
	permChecker *middleware.PermissionChecker
	// classSelection: chọn lớp khi ghi danh khoá miễn phí (nil = bỏ qua class_id). Xem WithClassSelection.
	classSelection EnrollClassSelection
}

// EnrollClassSelection: phần của ClassSelectionService mà ghi danh miễn phí cần.
type EnrollClassSelection interface {
	service.ClassPickResolver
	// EnsureCourseOpen: khoá có nhận ghi danh không (404 ẩn / ngừng bán), kiểm TRƯỚC khi nhìn tới lớp.
	EnsureCourseOpen(ctx context.Context, courseID uuid.UUID) error
	AssignAfterEnroll(ctx context.Context, userID, courseID uuid.UUID, classID *uuid.UUID)
}

func NewEnrollmentHandler(service service.EnrollmentServiceInterface, permChecker *middleware.PermissionChecker) *EnrollmentHandler {
	return &EnrollmentHandler{service: service, permChecker: permChecker}
}

// WithClassSelection nối luồng chọn lớp cho POST /courses/:courseId/enroll (setter, không đổi chữ ký constructor).
func (h *EnrollmentHandler) WithClassSelection(cs EnrollClassSelection) *EnrollmentHandler {
	h.classSelection = cs
	return h
}

func (h *EnrollmentHandler) Enroll(c *fiber.Ctx) error {
	courseID, err := uuid.Parse(c.Params("courseId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid course ID", "error": err.Error(),
		})
	}

	userID, err := extractUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized", "error": err.Error(),
		})
	}

	// Body tuỳ chọn {"class_id"}: body rỗng (client cũ) vẫn hợp lệ.
	var body dto.EnrollCourseRequestDTO
	if len(c.Body()) > 0 {
		if err := json.Unmarshal(c.Body(), &body); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_REQUEST", "message": "Invalid request body"})
		}
	}
	// Kiểm lớp TRƯỚC khi ghi danh: lớp đầy/đóng trả 409/400 ngay, chưa ghi danh gì (web tải lại danh sách lớp để chọn lại).
	if body.ClassID != nil && h.classSelection != nil {
		// Khoá phải mở TRƯỚC khi nhìn tới lớp: khoá nháp/ngừng bán trả đúng lỗi của ghi danh, không lộ tên lớp/khoá/chỗ.
		if err := h.classSelection.EnsureCourseOpen(c.Context(), courseID); err != nil {
			return h.respondEnrollError(c, err)
		}
		picked, err := h.classSelection.ResolveClassPick(c.Context(), courseID, *body.ClassID)
		if err != nil {
			return RespondServiceError(c, err, "Failed to validate class")
		}
		if picked == nil { // khoá tự học không có lớp: bỏ qua class_id cũ, không xếp lớp
			body.ClassID = nil
		}
	}

	enrollment, err := h.service.Enroll(c.Context(), userID, courseID)
	if err != nil {
		return h.respondEnrollError(c, err)
	}

	// Xếp lớp SAU khi đã ghi danh: lỗi lớp không làm hỏng ghi danh (được log + báo giáo viên/học viên).
	if h.classSelection != nil {
		h.classSelection.AssignAfterEnroll(c.Context(), userID, courseID, body.ClassID)
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message": "Enrolled successfully", "data": enrollment,
	})
}

// respondEnrollError: ánh xạ lỗi ghi danh miễn phí sang HTTP (dùng chung cho bước kiểm khoá trước khi chọn lớp và Enroll).
func (h *EnrollmentHandler) respondEnrollError(c *fiber.Ctx, err error) error {
	if err == service.ErrCourseHidden {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "Course not found"})
	}
	if err == service.ErrPaymentRequired {
		return c.Status(fiber.StatusPaymentRequired).JSON(fiber.Map{
			"message": "Khoá học trả phí, vui lòng thanh toán qua đơn hàng",
		})
	}
	// Review QA2 H2: khoá ngừng bán (archived) không nhận ghi danh mới.
	if errors.Is(err, service.ErrCourseNotForSale) {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			"code": "COURSE_NOT_FOR_SALE", "message": service.ErrCourseNotForSale.Message,
		})
	}
	// Discord #2: lỗi nghiệp vụ đã biết (vd ALREADY_ENROLLED -> 409) trả đúng status/code của nó trước
	// nhánh 400 mặc định.
	if handled, sendErr := respondIfKnownError(c, err); handled {
		return sendErr
	}
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
		"message": "Failed to enroll", "error": err.Error(),
	})
}

func (h *EnrollmentHandler) Unenroll(c *fiber.Ctx) error {
	courseID, err := uuid.Parse(c.Params("courseId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid course ID", "error": err.Error(),
		})
	}

	userID, err := extractUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized", "error": err.Error(),
		})
	}

	if err := h.service.Unenroll(c.Context(), userID, courseID); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to unenroll", "error": err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Unenrolled successfully",
	})
}

func (h *EnrollmentHandler) GetMyEnrollments(c *fiber.Ctx) error {
	userID, err := extractUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized", "error": err.Error(),
		})
	}

	page := c.QueryInt("page", 1)
	pageSize := c.QueryInt("page_size", 20)

	enrollments, err := h.service.GetMyEnrollments(c.Context(), userID, page, pageSize)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve enrollments", "error": err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Enrollments retrieved successfully", "data": enrollments,
	})
}

func (h *EnrollmentHandler) GetEnrollmentDetail(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid enrollment ID", "error": err.Error(),
		})
	}

	userID, err := extractUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized", "error": err.Error(),
		})
	}

	detail, err := h.service.GetEnrollmentDetail(c.Context(), id, userID)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"message": "Enrollment not found", "error": err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Enrollment retrieved successfully", "data": detail,
	})
}

func (h *EnrollmentHandler) UpdateLessonProgress(c *fiber.Ctx) error {
	lessonID, err := uuid.Parse(c.Params("lessonId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid lesson ID", "error": err.Error(),
		})
	}

	userID, err := extractUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized", "error": err.Error(),
		})
	}

	var req dto.UpdateLessonProgressDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body", "error": err.Error(),
		})
	}

	if errors := utils.ValidateStruct(req); len(errors) > 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Validation failed",
			"errors":  errors,
		})
	}

	isAdmin := isAdminActor(c, h.permChecker, userID)
	progress, err := h.service.UpdateLessonProgress(c.Context(), userID, lessonID, req, isAdmin)
	if err != nil {
		// F3 (audit 260917-live): bai dang bi khoa boi luat hoc tuan tu -> 403, giong het cach
		// LessonContentHandler.GetContent map ErrLessonLocked (xem lesson_content_handler.go).
		if handled, resp := respondPartnerLocked(c, err); handled {
			return resp
		}
		if err == service.ErrLessonLocked {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
				"message": "LESSON_LOCKED",
			})
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to update progress", "error": err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Progress updated successfully", "data": progress,
	})
}

// TrackProgressBeacon nhan tien do do trinh phat gui bang
// `navigator.sendBeacon("/api/progress", ...)` khi nguoi hoc dong tab hoac roi trang
// (web: app/courses/[slug]/learn/player-client.tsx, handler beforeunload).
//
// Truoc ban va nay backend khong co route `/progress` nao ca (progress_router.go bi
// comment toan bo vi ProgressHandler chua duoc viet), nen moi beacon nhan 404 va
// tien do cua giay phut cuoi truoc khi dong tab bi mat am tham.
//
// Khong viet lai ProgressHandler cho viec nay: luong ghi da co san va da duoc lam
// chi-tang trong service.UpdateLessonProgress, nen o day chi can mot adapter mong
// dich body camelCase cua beacon sang DTO snake_case roi goi dung service do.
// Mot ProgressHandler rieng se la ban sao thu hai cua cung mot logic ghi.
func (h *EnrollmentHandler) TrackProgressBeacon(c *fiber.Ctx) error {
	userID, err := extractUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized", "error": err.Error(),
		})
	}

	// KHONG dung c.BodyParser o day: sendBeacon gui Content-Type
	// "text/plain;charset=UTF-8" va KHONG cho doi header, con BodyParser cua Fiber
	// tu choi content-type do voi 422 Unprocessable Entity. Unmarshal body truc tiep.
	var req dto.BeaconProgressDTO
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body", "error": err.Error(),
		})
	}

	if errors := utils.ValidateStruct(req); len(errors) > 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Validation failed", "errors": errors,
		})
	}

	// Kiem tra CO MAT cua lesson id o tang handler chu khong dung `validate:"required,uuid"`:
	// beacon Phase 1 gui `lesson_id` (snake_case) con ban truoc Phase 1 gui `lessonId`
	// (camelCase) — hai truong khac ten nen khong the danh dau required cho tung truong, va
	// danh dau required cho CA HAI se tu choi chinh nhung request hop le cua ban con lai.
	//
	// Thieu ca hai KHONG duoc coi la "khong doi gi": do la mot client hong, phai tra 400 de
	// khong am tham danh roi tien do cua nguoi hoc.
	rawLessonID := req.ResolvedLessonID()
	if rawLessonID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Validation failed",
			"errors":  []string{"lesson_id là bắt buộc"},
		})
	}
	lessonID, err := uuid.Parse(rawLessonID)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid lesson ID", "error": err.Error(),
		})
	}

	isAdmin := isAdminActor(c, h.permChecker, userID)
	progress, err := h.service.UpdateLessonProgress(c.Context(), userID, lessonID, req.ToUpdateDTO(), isAdmin)
	if err != nil {
		// F3 (audit 260917-live): beacon di qua CUNG mot service, phai map loi khoa giong het
		// nhanh PUT /lessons/:lessonId/progress o tren.
		if handled, resp := respondPartnerLocked(c, err); handled {
			return resp
		}
		if err == service.ErrLessonLocked {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
				"message": "LESSON_LOCKED",
			})
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Failed to update progress", "error": err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Progress updated successfully", "data": progress,
	})
}

// GetCourseEnrollments returns enrollments for a course (instructor view)
func (h *EnrollmentHandler) GetCourseEnrollments(c *fiber.Ctx) error {
	courseID, err := uuid.Parse(c.Params("courseId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid course ID", "error": err.Error(),
		})
	}

	page := c.QueryInt("page", 1)
	pageSize := c.QueryInt("page_size", 20)

	actor, err := extractUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized", "error": err.Error(),
		})
	}
	enrollments, err := h.service.GetCourseEnrollments(c.Context(), courseID, actor, isAdminActor(c, h.permChecker, actor), page, pageSize)
	if err != nil {
		if errors.Is(err, service.ErrCourseHidden) {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": err.Error()})
		}
		if errors.Is(err, service.ErrNotCourseOwner) {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": err.Error()})
		}
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve enrollments", "error": err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Enrollments retrieved successfully", "data": enrollments,
	})
}

// DebugCourseEnrollments returns all enrollments including soft-deleted (for debugging)
func (h *EnrollmentHandler) DebugCourseEnrollments(c *fiber.Ctx) error {
	courseID, err := uuid.Parse(c.Params("courseId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid course ID", "error": err.Error(),
		})
	}

	enrollments, err := h.service.DebugGetCourseEnrollments(c.Context(), courseID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve enrollments", "error": err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Debug enrollments retrieved", "data": enrollments,
	})
}

func extractUserID(c *fiber.Ctx) (uuid.UUID, error) {
	if userID, ok := c.Locals("user_id").(uuid.UUID); ok {
		return userID, nil
	}
	if userIDStr, ok := c.Locals("user_id").(string); ok {
		return uuid.Parse(userIDStr)
	}
	return uuid.Nil, fmt.Errorf("user ID not found in context")
}
