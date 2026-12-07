package handler

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

// LiveGameHandler (lane BE-LIVE-GAME, C3): ghi hình live, chuỗi ngày học + freeze, đổi xu lấy voucher.
type LiveGameHandler struct {
	recordings  *service.LivestreamRecordingService
	streaks     *service.StreakService
	rewards     *service.CoinRewardService
	permChecker *middleware.PermissionChecker
}

func NewLiveGameHandler(recordings *service.LivestreamRecordingService, streaks *service.StreakService, rewards *service.CoinRewardService, permChecker *middleware.PermissionChecker) *LiveGameHandler {
	return &LiveGameHandler{recordings: recordings, streaks: streaks, rewards: rewards, permChecker: permChecker}
}

const sessionNotFoundMsg = "Không tìm thấy buổi học."

// StartRecording handles POST /api/livestream/:id/recording/start
func (h *LiveGameHandler) StartRecording(c *fiber.Ctx) error {
	userID, ok := liveGameUser(c)
	if !ok {
		return nil
	}
	sessionID, ok := liveGameParamID(c, "id", sessionNotFoundMsg)
	if !ok {
		return nil
	}
	res, err := h.recordings.Start(c.Context(), userID, isAdminActor(c, h.permChecker, userID), sessionID)
	if err != nil {
		return respondLiveGameError(c, err)
	}
	return liveGameOK(c, res)
}

// StopRecording handles POST /api/livestream/:id/recording/stop
func (h *LiveGameHandler) StopRecording(c *fiber.Ctx) error {
	userID, ok := liveGameUser(c)
	if !ok {
		return nil
	}
	sessionID, ok := liveGameParamID(c, "id", sessionNotFoundMsg)
	if !ok {
		return nil
	}
	res, err := h.recordings.Stop(c.Context(), userID, isAdminActor(c, h.permChecker, userID), sessionID)
	if err != nil {
		return respondLiveGameError(c, err)
	}
	return liveGameOK(c, res)
}

// ListRecordings handles GET /api/livestream/:id/recordings
func (h *LiveGameHandler) ListRecordings(c *fiber.Ctx) error {
	userID, ok := liveGameUser(c)
	if !ok {
		return nil
	}
	sessionID, ok := liveGameParamID(c, "id", sessionNotFoundMsg)
	if !ok {
		return nil
	}
	isAdmin := isAdminActor(c, h.permChecker, userID)
	items, err := h.recordings.List(c.Context(), userID, isAdmin, sessionID)
	if err != nil {
		return respondLiveGameError(c, err)
	}
	// can_manage cạnh data (không đổi kiểu của data): người gọi thêm / lưu / xoá bản ghi của phiên này được không.
	body := fiber.Map{"message": "success", "data": items, "can_manage": h.recordings.CanManage(c.Context(), userID, isAdmin, sessionID)}
	// recording_available chỉ có với người quản lý phiên: máy chủ có ghi hình trong phòng (Egress) được không.
	if available := h.recordings.LiveRecordingAvailable(c.Context(), userID, isAdmin, sessionID); available != nil {
		body["recording_available"] = *available
	}
	return c.JSON(body)
}

// AddExternalRecording handles POST /api/livestream/:id/recordings/external
func (h *LiveGameHandler) AddExternalRecording(c *fiber.Ctx) error {
	userID, ok := liveGameUser(c)
	if !ok {
		return nil
	}
	sessionID, ok := liveGameParamID(c, "id", sessionNotFoundMsg)
	if !ok {
		return nil
	}
	var req dto.AddExternalRecordingRequest
	if err := c.BodyParser(&req); err != nil {
		return liveGameFail(c, fiber.StatusBadRequest, "ERR_VALIDATION", "Dữ liệu gửi lên không hợp lệ.")
	}
	item, err := h.recordings.AddExternal(c.Context(), userID, isAdminActor(c, h.permChecker, userID), sessionID, req)
	if err != nil {
		return respondRecordingWriteError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"message": "success", "data": item})
}

// ImportRecording handles POST /api/livestream/:id/recordings/:recId/import
func (h *LiveGameHandler) ImportRecording(c *fiber.Ctx) error {
	userID, ok := liveGameUser(c)
	if !ok {
		return nil
	}
	sessionID, ok := liveGameParamID(c, "id", sessionNotFoundMsg)
	if !ok {
		return nil
	}
	recID, ok := liveGameParamID(c, "recId", "Không tìm thấy bản ghi của buổi học này.")
	if !ok {
		return nil
	}
	res, err := h.recordings.StartImport(c.Context(), userID, isAdminActor(c, h.permChecker, userID), sessionID, recID)
	if err != nil {
		return respondRecordingWriteError(c, err)
	}
	status := fiber.StatusAccepted // đang sao ở nền
	if res.ImportStatus == "done" {
		status = fiber.StatusOK
	}
	return c.Status(status).JSON(fiber.Map{"message": "success", "data": res})
}

// DeleteExternalRecording handles DELETE /api/livestream/:id/recordings/:recId
func (h *LiveGameHandler) DeleteExternalRecording(c *fiber.Ctx) error {
	userID, ok := liveGameUser(c)
	if !ok {
		return nil
	}
	sessionID, ok := liveGameParamID(c, "id", sessionNotFoundMsg)
	if !ok {
		return nil
	}
	recID, ok := liveGameParamID(c, "recId", "Không tìm thấy bản ghi của buổi học này.")
	if !ok {
		return nil
	}
	if err := h.recordings.DeleteExternal(c.Context(), userID, isAdminActor(c, h.permChecker, userID), sessionID, recID); err != nil {
		return respondRecordingWriteError(c, err)
	}
	return liveGameOK(c, fiber.Map{"recording_id": recID})
}

// GetMyStreak handles GET /api/gamification/streak/me
func (h *LiveGameHandler) GetMyStreak(c *fiber.Ctx) error {
	userID, ok := liveGameUser(c)
	if !ok {
		return nil
	}
	res, err := h.streaks.GetMine(c.Context(), userID)
	if err != nil {
		return respondLiveGameError(c, err)
	}
	return liveGameOK(c, res)
}

// PurchaseStreakFreeze: POST /api/gamification/streak/freeze/purchase đã ngừng bán (chuỗi ngày học nay tính từ hoạt động
// học, không có đóng băng). Trả 410 để client cũ không trừ xu vào món không còn tác dụng.
func (h *LiveGameHandler) PurchaseStreakFreeze(c *fiber.Ctx) error {
	return liveGameFail(c, fiber.StatusGone, "STREAK_FREEZE_DISCONTINUED", "Thẻ bảo vệ chuỗi đã ngừng bán.")
}

// ListRewards handles GET /api/coins/rewards
func (h *LiveGameHandler) ListRewards(c *fiber.Ctx) error {
	items, err := h.rewards.List(c.Context(), true)
	if err != nil {
		return respondLiveGameError(c, err)
	}
	return liveGameOK(c, items)
}

// RedeemReward handles POST /api/coins/rewards/:id/redeem (Idempotency-Key ở router)
func (h *LiveGameHandler) RedeemReward(c *fiber.Ctx) error {
	userID, ok := liveGameUser(c)
	if !ok {
		return nil
	}
	rewardID, ok := liveGameParamID(c, "id", service.ErrCoinRewardNotFound.Message)
	if !ok {
		return nil
	}
	res, err := h.rewards.Redeem(c.Context(), userID, rewardID)
	if err != nil {
		return respondLiveGameError(c, err)
	}
	return liveGameOK(c, res)
}

// AdminListRewards handles GET /api/admin/coin-rewards (cả món đang tắt)
func (h *LiveGameHandler) AdminListRewards(c *fiber.Ctx) error {
	items, err := h.rewards.List(c.Context(), false)
	if err != nil {
		return respondLiveGameError(c, err)
	}
	return liveGameOK(c, items)
}

// AdminCreateReward handles POST /api/admin/coin-rewards
func (h *LiveGameHandler) AdminCreateReward(c *fiber.Ctx) error {
	var req dto.CreateCoinRewardRequest
	if !h.parseAndValidate(c, &req) {
		return nil
	}
	res, err := h.rewards.Create(c.Context(), req)
	if err != nil {
		return respondLiveGameError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"message": "success", "data": res})
}

// AdminUpdateReward handles PATCH /api/admin/coin-rewards/:id
func (h *LiveGameHandler) AdminUpdateReward(c *fiber.Ctx) error {
	id, ok := liveGameParamID(c, "id", service.ErrCoinRewardNotFound.Message)
	if !ok {
		return nil
	}
	var req dto.UpdateCoinRewardRequest
	if !h.parseAndValidate(c, &req) {
		return nil
	}
	res, err := h.rewards.Update(c.Context(), id, req)
	if err != nil {
		return respondLiveGameError(c, err)
	}
	return liveGameOK(c, res)
}

// AdminDeleteReward handles DELETE /api/admin/coin-rewards/:id
func (h *LiveGameHandler) AdminDeleteReward(c *fiber.Ctx) error {
	id, ok := liveGameParamID(c, "id", service.ErrCoinRewardNotFound.Message)
	if !ok {
		return nil
	}
	if err := h.rewards.Delete(c.Context(), id); err != nil {
		return respondLiveGameError(c, err)
	}
	return c.JSON(fiber.Map{"message": "success"})
}

// parseAndValidate: body sai JSON hoặc vi phạm validate -> 400 ERR_VALIDATION; ok=false nghĩa là đã ghi response.
func (h *LiveGameHandler) parseAndValidate(c *fiber.Ctx, out interface{}) bool {
	if err := c.BodyParser(out); err != nil {
		_ = liveGameFail(c, fiber.StatusBadRequest, "ERR_VALIDATION", "Dữ liệu gửi lên không hợp lệ.")
		return false
	}
	if errs := utils.ValidateStruct(out); len(errs) > 0 {
		_ = c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": errs[0].Message, "code": "ERR_VALIDATION", "error": "ERR_VALIDATION", "errors": errs})
		return false
	}
	return true
}
