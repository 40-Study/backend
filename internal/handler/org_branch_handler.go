package handler

// org_branch_handler.go (GD1 B1d): chi nhánh, phòng học, lịch tổng của tổ chức. Router đã đòi quyền tổ chức trên đúng
// :organization_id (RequireOrgAnyPermission), nên handler chỉ phân tích tham số và trả lỗi nghiệp vụ có mã.

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

type OrgBranchHandler struct {
	branches *service.OrgBranchService
	schedule *service.OrgScheduleService
}

func NewOrgBranchHandler(branches *service.OrgBranchService, schedule *service.OrgScheduleService) *OrgBranchHandler {
	return &OrgBranchHandler{branches: branches, schedule: schedule}
}

func orgBranchParam(c *fiber.Ctx, name, what string) (uuid.UUID, error) {
	id, err := uuid.Parse(c.Params(name))
	if err != nil || id == uuid.Nil {
		return uuid.Nil, invalidIDResponse(c, what+" không hợp lệ")
	}
	return id, nil
}

// optionalQueryID: id tuỳ chọn trên query; ok=false (đã trả 400) khi có mà sai định dạng.
func optionalQueryID(c *fiber.Ctx, name, what string) (*uuid.UUID, bool, error) {
	raw := c.Query(name)
	if raw == "" {
		return nil, true, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		return nil, false, invalidIDResponse(c, what+" không hợp lệ")
	}
	return &id, true, nil
}

func orgStatusQuery(c *fiber.Ctx) (string, bool, error) {
	st := c.Query("status")
	if st != "" && st != "active" && st != "inactive" {
		return "", false, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VALIDATION", "message": "status phải là active hoặc inactive"})
	}
	return st, true, nil
}

func parseOrgBody(c *fiber.Ctx, out any) (bool, error) {
	if err := c.BodyParser(out); err != nil {
		return false, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VALIDATION", "message": "Dữ liệu gửi lên không hợp lệ"})
	}
	if errs := utils.ValidateStruct(out); len(errs) > 0 {
		return false, fieldValidationFailed(c, errs...)
	}
	return true, nil
}

func orgBranchFail(c *fiber.Ctx, err error) error {
	return RespondServiceError(c, err, internalErrorMessage)
}

// ---------------------------------------------------------------------------- branches

func (h *OrgBranchHandler) ListBranches(c *fiber.Ctx) error {
	orgID, err := orgBranchParam(c, "organization_id", "Mã tổ chức")
	if orgID == uuid.Nil {
		return err
	}
	status, ok, err := orgStatusQuery(c)
	if !ok {
		return err
	}
	out, err := h.branches.ListBranches(c.Context(), orgID, status, c.Query("keyword"))
	if err != nil {
		return orgBranchFail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

func (h *OrgBranchHandler) GetBranch(c *fiber.Ctx) error {
	orgID, err := orgBranchParam(c, "organization_id", "Mã tổ chức")
	if orgID == uuid.Nil {
		return err
	}
	id, err := orgBranchParam(c, "branch_id", "Mã chi nhánh")
	if id == uuid.Nil {
		return err
	}
	out, err := h.branches.GetBranch(c.Context(), orgID, id)
	if err != nil {
		return orgBranchFail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

func (h *OrgBranchHandler) CreateBranch(c *fiber.Ctx) error {
	orgID, err := orgBranchParam(c, "organization_id", "Mã tổ chức")
	if orgID == uuid.Nil {
		return err
	}
	var req dto.CreateOrgBranchDTO
	if ok, err := parseOrgBody(c, &req); !ok {
		return err
	}
	out, err := h.branches.CreateBranch(c.Context(), orgID, req)
	if err != nil {
		return orgBranchFail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"data": out})
}

func (h *OrgBranchHandler) UpdateBranch(c *fiber.Ctx) error {
	orgID, err := orgBranchParam(c, "organization_id", "Mã tổ chức")
	if orgID == uuid.Nil {
		return err
	}
	id, err := orgBranchParam(c, "branch_id", "Mã chi nhánh")
	if id == uuid.Nil {
		return err
	}
	var req dto.UpdateOrgBranchDTO
	if ok, err := parseOrgBody(c, &req); !ok {
		return err
	}
	out, err := h.branches.UpdateBranch(c.Context(), orgID, id, req)
	if err != nil {
		return orgBranchFail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

func (h *OrgBranchHandler) DeleteBranch(c *fiber.Ctx) error {
	orgID, err := orgBranchParam(c, "organization_id", "Mã tổ chức")
	if orgID == uuid.Nil {
		return err
	}
	id, err := orgBranchParam(c, "branch_id", "Mã chi nhánh")
	if id == uuid.Nil {
		return err
	}
	if err := h.branches.DeleteBranch(c.Context(), orgID, id); err != nil {
		return orgBranchFail(c, err)
	}
	return c.JSON(fiber.Map{"message": "Đã xoá chi nhánh"})
}

// ---------------------------------------------------------------------------- rooms

func (h *OrgBranchHandler) ListRooms(c *fiber.Ctx) error {
	orgID, err := orgBranchParam(c, "organization_id", "Mã tổ chức")
	if orgID == uuid.Nil {
		return err
	}
	branchID, ok, err := optionalQueryID(c, "branch_id", "Mã chi nhánh")
	if !ok {
		return err
	}
	status, ok, err := orgStatusQuery(c)
	if !ok {
		return err
	}
	out, err := h.branches.ListRooms(c.Context(), orgID, branchID, status, c.Query("keyword"))
	if err != nil {
		return orgBranchFail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

func (h *OrgBranchHandler) GetRoom(c *fiber.Ctx) error {
	orgID, err := orgBranchParam(c, "organization_id", "Mã tổ chức")
	if orgID == uuid.Nil {
		return err
	}
	id, err := orgBranchParam(c, "room_id", "Mã phòng")
	if id == uuid.Nil {
		return err
	}
	out, err := h.branches.GetRoom(c.Context(), orgID, id)
	if err != nil {
		return orgBranchFail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

func (h *OrgBranchHandler) CreateRoom(c *fiber.Ctx) error {
	orgID, err := orgBranchParam(c, "organization_id", "Mã tổ chức")
	if orgID == uuid.Nil {
		return err
	}
	var req dto.CreateOrgRoomDTO
	if ok, err := parseOrgBody(c, &req); !ok {
		return err
	}
	out, err := h.branches.CreateRoom(c.Context(), orgID, req)
	if err != nil {
		return orgBranchFail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"data": out})
}

func (h *OrgBranchHandler) UpdateRoom(c *fiber.Ctx) error {
	orgID, err := orgBranchParam(c, "organization_id", "Mã tổ chức")
	if orgID == uuid.Nil {
		return err
	}
	id, err := orgBranchParam(c, "room_id", "Mã phòng")
	if id == uuid.Nil {
		return err
	}
	var req dto.UpdateOrgRoomDTO
	if ok, err := parseOrgBody(c, &req); !ok {
		return err
	}
	out, err := h.branches.UpdateRoom(c.Context(), orgID, id, req)
	if err != nil {
		return orgBranchFail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

func (h *OrgBranchHandler) DeleteRoom(c *fiber.Ctx) error {
	orgID, err := orgBranchParam(c, "organization_id", "Mã tổ chức")
	if orgID == uuid.Nil {
		return err
	}
	id, err := orgBranchParam(c, "room_id", "Mã phòng")
	if id == uuid.Nil {
		return err
	}
	if err := h.branches.DeleteRoom(c.Context(), orgID, id); err != nil {
		return orgBranchFail(c, err)
	}
	return c.JSON(fiber.Map{"message": "Đã xoá phòng học"})
}

// ---------------------------------------------------------------------------- lịch tổng

// Schedule: GET /organizations/:organization_id/schedule?from&to&branch_id&room_id&teacher_id.
func (h *OrgBranchHandler) Schedule(c *fiber.Ctx) error {
	orgID, err := orgBranchParam(c, "organization_id", "Mã tổ chức")
	if orgID == uuid.Nil {
		return err
	}
	q := dto.OrgScheduleQuery{From: c.Query("from"), To: c.Query("to")}
	var ok bool
	if q.BranchID, ok, err = optionalQueryID(c, "branch_id", "Mã chi nhánh"); !ok {
		return err
	}
	if q.RoomID, ok, err = optionalQueryID(c, "room_id", "Mã phòng"); !ok {
		return err
	}
	if q.TeacherID, ok, err = optionalQueryID(c, "teacher_id", "Mã giảng viên"); !ok {
		return err
	}
	out, err := h.schedule.Overview(c.Context(), orgID, q)
	if err != nil {
		return orgBranchFail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}
