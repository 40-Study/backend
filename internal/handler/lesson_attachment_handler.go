package handler

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
)

const lessonNotFoundMessage = "Không tìm thấy bài học."

// LessonAttachmentHandler (Discord #9): /api/lessons/:lessonId/attachments.
type LessonAttachmentHandler struct {
	service     *service.LessonAttachmentService
	permChecker *middleware.PermissionChecker
}

func NewLessonAttachmentHandler(svc *service.LessonAttachmentService, permChecker *middleware.PermissionChecker) *LessonAttachmentHandler {
	return &LessonAttachmentHandler{service: svc, permChecker: permChecker}
}

// respondAttachmentError: cùng shape với nội dung bài (403 LESSON_LOCKED, 404 khi không được thấy khoá/bài),
// 403 khi thấy bài nhưng không phải chủ khoá, 409 khoá đang chờ duyệt; còn lại qua RespondServiceError
// (KnownError giữ status/code, lỗi hạ tầng 500 không lộ err.Error()).
func respondAttachmentError(c *fiber.Ctx, err error) error {
	if handled, resp := respondPartnerLocked(c, err); handled {
		return resp
	}
	switch {
	case errors.Is(err, service.ErrLessonLocked):
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "LESSON_LOCKED", "code": "LESSON_LOCKED"})
	case errors.Is(err, service.ErrCourseHidden), errors.Is(err, service.ErrLessonNotInCourse):
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"code": apperr.NotFoundCode, "message": lessonNotFoundMessage})
	case errors.Is(err, service.ErrNotLessonCourseOwner):
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"code":    "NOT_COURSE_OWNER",
			"message": "Chỉ giảng viên sở hữu khoá học hoặc admin được thay đổi tài liệu đính kèm.",
		})
	}
	if writeCourseLocked(c, err) {
		return nil
	}
	return RespondServiceError(c, err, internalErrorMessage)
}

// actor đọc user_id (route nằm sau AuthMiddleware) và lessonId; ok=false nghĩa là đã ghi response.
func (h *LessonAttachmentHandler) actor(c *fiber.Ctx) (lessonID, userID uuid.UUID, isAdmin bool, ok bool) {
	userID, isUser := c.Locals("user_id").(uuid.UUID)
	if !isUser || userID == uuid.Nil {
		_ = c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
		return uuid.Nil, uuid.Nil, false, false
	}
	lessonID, err := uuid.Parse(c.Params("lessonId"))
	if err != nil {
		// id không phải UUID thì không trỏ tới bài nào: 404 như id hợp lệ mà không có (cùng GetCourseByID).
		_ = c.Status(fiber.StatusNotFound).JSON(fiber.Map{"code": apperr.NotFoundCode, "message": lessonNotFoundMessage})
		return uuid.Nil, uuid.Nil, false, false
	}
	return lessonID, userID, isAdminActor(c, h.permChecker, userID), true
}

// List handles GET /api/lessons/:lessonId/attachments
func (h *LessonAttachmentHandler) List(c *fiber.Ctx) error {
	lessonID, userID, isAdmin, ok := h.actor(c)
	if !ok {
		return nil
	}
	items, err := h.service.List(c.Context(), lessonID, userID, isAdmin)
	if err != nil {
		return respondAttachmentError(c, err)
	}
	return c.JSON(fiber.Map{"message": "Attachments retrieved successfully", "data": fiber.Map{"items": items}})
}

// Upload handles POST /api/lessons/:lessonId/attachments (multipart, field "file")
func (h *LessonAttachmentHandler) Upload(c *fiber.Ctx) error {
	lessonID, userID, isAdmin, ok := h.actor(c)
	if !ok {
		return nil
	}
	// Thiếu file không trả 400 ngay: service kiểm quyền trước, người lạ nhận 403 chứ không biết gì về form.
	file, _ := c.FormFile("file")
	item, err := h.service.Upload(c.Context(), lessonID, userID, isAdmin, file)
	if err != nil {
		return respondAttachmentError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"message": "Attachment uploaded successfully", "data": item})
}

// Delete handles DELETE /api/lessons/:lessonId/attachments/:attachmentId
func (h *LessonAttachmentHandler) Delete(c *fiber.Ctx) error {
	lessonID, userID, isAdmin, ok := h.actor(c)
	if !ok {
		return nil
	}
	attachmentID, err := uuid.Parse(c.Params("attachmentId"))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"code": apperr.NotFoundCode, "message": "Không tìm thấy tài liệu đính kèm."})
	}
	if err := h.service.Delete(c.Context(), lessonID, attachmentID, userID, isAdmin); err != nil {
		return respondAttachmentError(c, err)
	}
	return c.JSON(fiber.Map{"message": "Attachment deleted successfully"})
}
