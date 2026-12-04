package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

// OrgBranchRoomHandler (ORG-1.6): chi nhánh và phòng học của tổ chức. Route đã qua RequireOrgAnyPermission trên
// :organization_id; handler chỉ đọc id từ URL và để service giữ mọi truy vấn trong tổ chức đó.
type OrgBranchRoomHandler struct {
	svc *service.OrgBranchRoomService
}

func NewOrgBranchRoomHandler(svc *service.OrgBranchRoomService) *OrgBranchRoomHandler {
	return &OrgBranchRoomHandler{svc: svc}
}

// orgIDParam / idParam: id trên URL; sai định dạng -> 400 ERR_INVALID_ID (ok=false, đã trả lời).
func orgIDParam(c *fiber.Ctx) (uuid.UUID, bool, error) {
	return uuidParam(c, "organization_id", "Mã tổ chức không hợp lệ")
}

func uuidParam(c *fiber.Ctx, name, msg string) (uuid.UUID, bool, error) {
	id, err := uuid.Parse(c.Params(name))
	if err != nil || id == uuid.Nil {
		return uuid.Nil, false, invalidIDResponse(c, msg)
	}
	return id, true, nil
}

func orgInvalidBody(c *fiber.Ctx) error {
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_BODY", "message": "Dữ liệu gửi lên không hợp lệ"})
}

func (h *OrgBranchRoomHandler) ListBranches(c *fiber.Ctx) error {
	orgID, ok, err := orgIDParam(c)
	if !ok {
		return err
	}
	out, err := h.svc.ListBranches(c.UserContext(), orgID)
	if err != nil {
		return RespondServiceError(c, err, "Không tải được danh sách chi nhánh")
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}

func (h *OrgBranchRoomHandler) CreateBranch(c *fiber.Ctx) error {
	orgID, ok, err := orgIDParam(c)
	if !ok {
		return err
	}
	var req dto.CreateOrgBranchDTO
	if c.BodyParser(&req) != nil {
		return orgInvalidBody(c)
	}
	out, err := h.svc.CreateBranch(c.UserContext(), orgID, req)
	if err != nil {
		return RespondServiceError(c, err, "Không tạo được chi nhánh")
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"message": "success", "data": out})
}

func (h *OrgBranchRoomHandler) UpdateBranch(c *fiber.Ctx) error {
	orgID, ok, err := orgIDParam(c)
	if !ok {
		return err
	}
	branchID, ok, err := uuidParam(c, "branch_id", "Mã chi nhánh không hợp lệ")
	if !ok {
		return err
	}
	var req dto.UpdateOrgBranchDTO
	if c.BodyParser(&req) != nil {
		return orgInvalidBody(c)
	}
	out, err := h.svc.UpdateBranch(c.UserContext(), orgID, branchID, req)
	if err != nil {
		return RespondServiceError(c, err, "Không sửa được chi nhánh")
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}

func (h *OrgBranchRoomHandler) DeleteBranch(c *fiber.Ctx) error {
	orgID, ok, err := orgIDParam(c)
	if !ok {
		return err
	}
	branchID, ok, err := uuidParam(c, "branch_id", "Mã chi nhánh không hợp lệ")
	if !ok {
		return err
	}
	if err := h.svc.DeleteBranch(c.UserContext(), orgID, branchID); err != nil {
		return RespondServiceError(c, err, "Không xoá được chi nhánh")
	}
	return c.JSON(fiber.Map{"message": "success"})
}

func (h *OrgBranchRoomHandler) CreateRoom(c *fiber.Ctx) error {
	orgID, ok, err := orgIDParam(c)
	if !ok {
		return err
	}
	branchID, ok, err := uuidParam(c, "branch_id", "Mã chi nhánh không hợp lệ")
	if !ok {
		return err
	}
	var req dto.CreateOrgRoomDTO
	if c.BodyParser(&req) != nil {
		return orgInvalidBody(c)
	}
	out, err := h.svc.CreateRoom(c.UserContext(), orgID, branchID, req)
	if err != nil {
		return RespondServiceError(c, err, "Không tạo được phòng học")
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"message": "success", "data": out})
}

func (h *OrgBranchRoomHandler) UpdateRoom(c *fiber.Ctx) error {
	orgID, ok, err := orgIDParam(c)
	if !ok {
		return err
	}
	roomID, ok, err := uuidParam(c, "room_id", "Mã phòng học không hợp lệ")
	if !ok {
		return err
	}
	var req dto.UpdateOrgRoomDTO
	if c.BodyParser(&req) != nil {
		return orgInvalidBody(c)
	}
	out, err := h.svc.UpdateRoom(c.UserContext(), orgID, roomID, req)
	if err != nil {
		return RespondServiceError(c, err, "Không sửa được phòng học")
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}

func (h *OrgBranchRoomHandler) DeleteRoom(c *fiber.Ctx) error {
	orgID, ok, err := orgIDParam(c)
	if !ok {
		return err
	}
	roomID, ok, err := uuidParam(c, "room_id", "Mã phòng học không hợp lệ")
	if !ok {
		return err
	}
	if err := h.svc.DeleteRoom(c.UserContext(), orgID, roomID); err != nil {
		return RespondServiceError(c, err, "Không xoá được phòng học")
	}
	return c.JSON(fiber.Map{"message": "success"})
}
