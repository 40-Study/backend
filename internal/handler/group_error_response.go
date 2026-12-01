package handler

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

// groupErrorCodes ánh xạ lỗi nghiệp vụ của nhóm sang `code` ổn định (contract-api.md §2) cho mọi thao tác ghi:
// sửa/xoá nhóm, xin vào, rời, mời, đổi vai, gỡ, cấm, bỏ cấm, xem/duyệt/từ chối yêu cầu xin vào.
var groupErrorCodes = []struct {
	err  error
	code string
}{
	{service.ErrGroupNotFound, dto.GroupNotFoundCode},
	{service.ErrGroupAlreadyMember, dto.GroupAlreadyMemberCode},
	{service.ErrGroupBanned, dto.GroupBannedCode},
	{service.ErrGroupFull, dto.GroupFullCode},
	{service.ErrGroupJoinRequestExists, dto.GroupJoinRequestExists},
	{service.ErrGroupForbidden, "ERR_FORBIDDEN"},
	{service.ErrGroupNotMember, dto.GroupNotMemberCode},
	{service.ErrGroupOwnerCannotLeave, dto.GroupOwnerCannotLeaveCode},
	{service.ErrGroupMemberNotFound, dto.GroupMemberNotFoundCode},
	{service.ErrGroupOwnerRoleLocked, dto.GroupOwnerRoleLockedCode},
	{service.ErrGroupCannotRemoveOwner, dto.GroupCannotRemoveOwnerCode},
	{service.ErrGroupCannotBanOwner, dto.GroupCannotBanOwnerCode},
	{service.ErrGroupMemberNotBanned, dto.GroupMemberNotBannedCode},
	{service.ErrGroupRequestNotFound, dto.GroupJoinRequestNotFoundCode},
	{service.ErrGroupRequestWrongGroup, dto.GroupJoinRequestNotFoundCode},
	{service.ErrGroupRequestNotPending, dto.GroupJoinRequestNotPendingCode},
}

// groupBadRequest: lỗi nghiệp vụ đã định danh -> 400 với message cũ kèm `code` (giữ status 400 như trước để client cũ
// không đổi hành vi). Lỗi không xác định (DB, cấu hình, ...) -> 500 ERR_INTERNAL chung, chi tiết chỉ ghi log.
func groupBadRequest(c *fiber.Ctx, err error) error {
	for _, m := range groupErrorCodes {
		if errors.Is(err, m.err) {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": err.Error(), "code": m.code})
		}
	}
	return RespondServiceError(c, err, internalErrorMessage)
}
