package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
)

// orgTimesheetBase: phần chung của handler bảng công: đọc người gọi + tổ chức trên URL. Quyền chi tiết kiểm ở service
// (router chỉ chặn sớm bằng RequireOrgAnyPermission cho route phía tổ chức).
type orgTimesheetBase struct{ permChecker *middleware.PermissionChecker }

// begin: ok=false nghĩa là đã ghi response (401 / 400).
func (b orgTimesheetBase) begin(c *fiber.Ctx) (service.OrgActor, uuid.UUID, bool) {
	userID, ok := getAuthUserID(c)
	if !ok {
		_ = insightUnauthorized(c)
		return service.OrgActor{}, uuid.Nil, false
	}
	orgID, err := uuid.Parse(c.Params("organization_id"))
	if err != nil {
		_ = invalidIDResponse(c, "ID tổ chức không hợp lệ.")
		return service.OrgActor{}, uuid.Nil, false
	}
	return service.OrgActor{UserID: userID, IsAdmin: isAdminActor(c, b.permChecker, userID)}, orgID, true
}

// orgRespondData: lỗi nghiệp vụ -> status/code của lỗi; thành công -> {message, data} với status cho trước.
func orgRespondData(c *fiber.Ctx, status int, data any, err error) error {
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return c.Status(status).JSON(fiber.Map{"message": "success", "data": data})
}
