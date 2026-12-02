package handler

import (
	"context"
	"encoding/json"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/service"
)

// QuizCourseEditLocker — Q5 cho quiz (review PR #79): quiz/câu hỏi của khoá đang chờ duyệt không
// tạo/sửa/xoá được. Tách thành middleware ở router thay vì chèn vào từng handler/service ghi quiz
// để không đổi QuizServiceInterface/constructor (PR #80 đang sửa chính các hàm đó).
type QuizCourseEditLocker interface {
	EnsureQuizCourseEditable(ctx context.Context, quizID uuid.UUID, isAdmin bool) error
	EnsureNewQuizCourseEditable(ctx context.Context, userID uuid.UUID, isAdmin bool, lessonID, courseID *uuid.UUID) error
}

// Service thật luôn phải có guard — nếu method bị đổi tên thì vỡ lúc biên dịch, không âm thầm
// mất khoá.
var _ QuizCourseEditLocker = (*service.QuizService)(nil)

// quizLocker — nil khi service là fake trong test handler/router cũ (không cài guard).
// QuizService phải khớp QuizCourseEditLocker: middleware tìm nó bằng type assertion lúc chạy, lệch chữ ký thì khoá sửa
// quiz tắt âm thầm.
var _ QuizCourseEditLocker = (*service.QuizService)(nil)

func (h *QuizHandler) quizLocker() QuizCourseEditLocker {
	l, _ := h.service.(QuizCourseEditLocker)
	return l
}

func respondQuizLockCheck(c *fiber.Ctx, err error) error {
	if err == nil {
		return c.Next()
	}
	if writeCourseLocked(c, err) {
		return nil
	}
	// Phí sàn của chủ khoá hết hạn: 403 PLATFORM_FEE_EXPIRED.
	if handled, sendErr := respondIfKnownError(c, err); handled {
		return sendErr
	}
	switch err {
	case service.ErrQuizCourseMismatch:
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
	case service.ErrQuizCourseNotOwner:
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": err.Error()})
	case service.ErrCourseHidden:
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "Course not found"})
	}
	return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
		"message": "Failed to check course status", "error": err.Error(),
	})
}

// quizEditAccessChecker — PR #80: ai được sửa quiz (khoá cuộc thi, chủ sở hữu). Interface riêng,
// không gộp vào QuizCourseEditLocker, để fake cũ chỉ cài guard khoá học vẫn dùng được.
type quizEditAccessChecker interface {
	CheckQuizEditAccess(ctx context.Context, quizID, userID uuid.UUID, isAdmin bool) error
}

var _ quizEditAccessChecker = (*service.QuizService)(nil)

// CourseEditLock — middleware cho route ghi quiz/câu hỏi đã có; param là tên tham số route chứa
// quiz id ("id" hoặc "quizId"). Id sai định dạng: để handler phía sau trả 400 như cũ.
//
// PR #80 (merge với #79): kiểm "ai được sửa" (403) TRƯỚC khoá "khoá học đang chờ duyệt" (409), cùng
// thứ tự checkQuizMutable dùng cho khoá cuộc thi. Nếu không, người lạ sửa quiz của khoá đang chờ
// duyệt nhận 409 COURSE_PENDING_REVIEW còn ở khoá khác nhận 403 QUIZ_FORBIDDEN: hai lớp cho hai mã
// trên cùng một route, và mã 409 để lộ trạng thái khoá. Lỗi không thuộc nhóm quyền (quiz không tồn
// tại...) để handler phía sau trả như cũ.
func (h *QuizHandler) CourseEditLock(param string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		locker := h.quizLocker()
		quizID, err := uuid.Parse(c.Params(param))
		if locker == nil || err != nil {
			return c.Next()
		}
		userID, hasUser := c.Locals("user_id").(uuid.UUID)
		isAdmin := hasUser && isAdminActor(c, h.permChecker, userID)
		if checker, ok := h.service.(quizEditAccessChecker); ok && hasUser {
			if resp, handled := respondQuizGateError(c, checker.CheckQuizEditAccess(c.Context(), quizID, userID, isAdmin)); handled {
				return resp
			}
		}
		return respondQuizLockCheck(c, locker.EnsureQuizCourseEditable(c.Context(), quizID, isAdmin))
	}
}

// NewQuizCourseEditLock — middleware cho POST /quizzes: đọc course_id/lesson_id từ body, kiểm
// khoá nhất quán + người tạo là chủ khoá/admin + khoá không chờ duyệt (re-review vòng 2).
// Body/uuid sai: để CreateQuiz tự validate như cũ.
func (h *QuizHandler) NewQuizCourseEditLock() fiber.Handler {
	return func(c *fiber.Ctx) error {
		locker := h.quizLocker()
		if locker == nil {
			return c.Next()
		}
		userID, ok := c.Locals("user_id").(uuid.UUID)
		if !ok {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
		}
		var body struct {
			LessonID string `json:"lesson_id"`
			CourseID string `json:"course_id"`
		}
		if json.Unmarshal(c.Body(), &body) != nil {
			return c.Next()
		}
		var lessonID, courseID *uuid.UUID
		if id, err := uuid.Parse(body.LessonID); err == nil {
			lessonID = &id
		}
		if id, err := uuid.Parse(body.CourseID); err == nil {
			courseID = &id
		}
		isAdmin := isAdminActor(c, h.permChecker, userID)
		return respondQuizLockCheck(c, locker.EnsureNewQuizCourseEditable(c.Context(), userID, isAdmin, lessonID, courseID))
	}
}
