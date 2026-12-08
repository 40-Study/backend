package handler

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

// LivePollHandler: câu hỏi nhanh trong buổi live, dưới /livestream/:id/polls. Quyền xét trong LivePollService.
type LivePollHandler struct {
	svc *service.LivePollService
}

func NewLivePollHandler(svc *service.LivePollService) *LivePollHandler {
	return &LivePollHandler{svc: svc}
}

// respondLivePollError: lỗi uỷ quyền/không tìm thấy phiên hoặc lớp (người không xem được lớp nhận 404) đi theo đường chung của livestream (mã 403 cố định cho web);
// lỗi nghiệp vụ của câu hỏi (apperr) trả đúng status và mã; còn lại là 500 không lộ chi tiết nội bộ.
func respondLivePollError(c *fiber.Ctx, err error) error {
	if service.IsForbiddenErr(err) || errors.Is(err, service.ErrSessionNotFound) || errors.Is(err, service.ErrClassNotFound) || service.IsPlatformFeeLockError(err) {
		return respondForbiddenOrError(c, err)
	}
	return RespondServiceError(c, err, "Không xử lý được câu hỏi nhanh.")
}

// pollIDs đọc :id (phiên) và :pollId (câu hỏi, khi withPoll) và người gọi; ok=false khi đã ghi response lỗi.
func pollIDs(c *fiber.Ctx, withPoll bool) (userID, sessionID, pollID uuid.UUID, ok bool) {
	userID, done := callerOrUnauthorized(c)
	if done {
		return uuid.Nil, uuid.Nil, uuid.Nil, false
	}
	sessionID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		_ = invalidIDResponse(c, "Mã buổi học không hợp lệ.")
		return uuid.Nil, uuid.Nil, uuid.Nil, false
	}
	if withPoll {
		if pollID, err = uuid.Parse(c.Params("pollId")); err != nil {
			_ = invalidIDResponse(c, "Mã câu hỏi không hợp lệ.")
			return uuid.Nil, uuid.Nil, uuid.Nil, false
		}
	}
	return userID, sessionID, pollID, true
}

func (h *LivePollHandler) Create(c *fiber.Ctx) error {
	userID, sessionID, _, ok := pollIDs(c, false)
	if !ok {
		return nil
	}
	var req dto.CreateLivePollDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "POLL_INVALID", "message": "Nội dung câu hỏi không hợp lệ."})
	}
	poll, err := h.svc.Create(c.Context(), userID, sessionID, req)
	if err != nil {
		return respondLivePollError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"data": poll})
}

func (h *LivePollHandler) List(c *fiber.Ctx) error {
	userID, sessionID, _, ok := pollIDs(c, false)
	if !ok {
		return nil
	}
	polls, err := h.svc.List(c.Context(), userID, sessionID)
	if err != nil {
		return respondLivePollError(c, err)
	}
	return c.JSON(fiber.Map{"data": polls})
}

func (h *LivePollHandler) Vote(c *fiber.Ctx) error {
	userID, sessionID, pollID, ok := pollIDs(c, true)
	if !ok {
		return nil
	}
	var req dto.VoteLivePollDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "POLL_INVALID_OPTION", "message": "Lựa chọn không hợp lệ."})
	}
	poll, err := h.svc.Vote(c.Context(), userID, sessionID, pollID, req)
	if err != nil {
		return respondLivePollError(c, err)
	}
	return c.JSON(fiber.Map{"data": poll})
}

func (h *LivePollHandler) Results(c *fiber.Ctx) error {
	userID, sessionID, pollID, ok := pollIDs(c, true)
	if !ok {
		return nil
	}
	poll, err := h.svc.Results(c.Context(), userID, sessionID, pollID)
	if err != nil {
		return respondLivePollError(c, err)
	}
	return c.JSON(fiber.Map{"data": poll})
}

func (h *LivePollHandler) Close(c *fiber.Ctx) error {
	return h.manage(c, func(userID, sessionID, pollID uuid.UUID) (*dto.LivePollDTO, error) {
		return h.svc.Close(c.Context(), userID, sessionID, pollID)
	})
}

func (h *LivePollHandler) Reveal(c *fiber.Ctx) error {
	return h.manage(c, func(userID, sessionID, pollID uuid.UUID) (*dto.LivePollDTO, error) {
		return h.svc.Reveal(c.Context(), userID, sessionID, pollID)
	})
}

func (h *LivePollHandler) SetCorrect(c *fiber.Ctx) error {
	var req dto.SetLivePollCorrectDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "POLL_INVALID_OPTION", "message": "Lựa chọn không hợp lệ."})
	}
	return h.manage(c, func(userID, sessionID, pollID uuid.UUID) (*dto.LivePollDTO, error) {
		return h.svc.SetCorrect(c.Context(), userID, sessionID, pollID, req.CorrectOption)
	})
}

// manage: khung chung của các thao tác của người quản trị trên một câu hỏi.
func (h *LivePollHandler) manage(c *fiber.Ctx, do func(userID, sessionID, pollID uuid.UUID) (*dto.LivePollDTO, error)) error {
	userID, sessionID, pollID, ok := pollIDs(c, true)
	if !ok {
		return nil
	}
	poll, err := do(userID, sessionID, pollID)
	if err != nil {
		return respondLivePollError(c, err)
	}
	return c.JSON(fiber.Map{"data": poll})
}
