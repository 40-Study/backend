package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
)

// Quyền của chi nhánh / phòng / lịch tổng (GD1 B1d). Đọc chi nhánh/phòng: người quản lý chi nhánh và người làm việc với lớp,
// lịch (cần chọn phòng). Ghi: ORG_BRANCHES_MANAGE. Lịch tổng: quyền đọc lịch của lớp tổ chức (mục 2.2b).
var (
	orgBranchReadPerms   = []string{"ORG_BRANCHES_MANAGE", "ORG_CLASSES_VIEW", "ORG_CLASSES_MANAGE", "ORG_SCHEDULE_MANAGE"}
	orgScheduleViewPerms = []string{"ORG_CLASSES_VIEW", "ORG_CLASSES_MANAGE", "ORG_SCHEDULE_MANAGE"}
)

const orgBranchWritePerm = "ORG_BRANCHES_MANAGE"

// SetupOrgBranchRoutes: /organizations/:organization_id/branches, /rooms, /schedule (GD1 B1d). RequireOrgAnyPermission kiểm org
// role trong ĐÚNG tổ chức trên URL và tổ chức đó là active_org_id (quản trị hệ thống qua theo vai đang chọn). Khoá phí sàn
// (middleware cấp app, theo tổ chức đang chọn) chặn ghi với vai tổ chức, đọc vẫn được. Ghi nhật ký kèm tổ chức (AuditOrg).
func SetupOrgBranchRoutes(api fiber.Router, cfg *config.Config, h *handler.OrgBranchHandler, rdb *redis.Client, pc *middleware.PermissionChecker, rec middleware.AuditRecorder) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	org := api.Group("/organizations")

	org.Get("/:organization_id/branches", auth, pc.RequireOrgAnyPermission("organization_id", orgBranchReadPerms...), h.ListBranches)
	org.Post("/:organization_id/branches", auth, pc.RequireOrgAnyPermission("organization_id", orgBranchWritePerm),
		middleware.AuditOrg(rec, model.AuditActionOrgBranchCreate, "org_branch", "", "organization_id"), h.CreateBranch)
	org.Get("/:organization_id/branches/:branch_id", auth, pc.RequireOrgAnyPermission("organization_id", orgBranchReadPerms...), h.GetBranch)
	org.Put("/:organization_id/branches/:branch_id", auth, pc.RequireOrgAnyPermission("organization_id", orgBranchWritePerm),
		middleware.AuditOrg(rec, model.AuditActionOrgBranchUpdate, "org_branch", "branch_id", "organization_id"), h.UpdateBranch)
	org.Delete("/:organization_id/branches/:branch_id", auth, pc.RequireOrgAnyPermission("organization_id", orgBranchWritePerm),
		middleware.AuditOrg(rec, model.AuditActionOrgBranchDelete, "org_branch", "branch_id", "organization_id"), h.DeleteBranch)

	org.Get("/:organization_id/rooms", auth, pc.RequireOrgAnyPermission("organization_id", orgBranchReadPerms...), h.ListRooms)
	org.Post("/:organization_id/rooms", auth, pc.RequireOrgAnyPermission("organization_id", orgBranchWritePerm),
		middleware.AuditOrg(rec, model.AuditActionOrgRoomCreate, "org_room", "", "organization_id"), h.CreateRoom)
	org.Get("/:organization_id/rooms/:room_id", auth, pc.RequireOrgAnyPermission("organization_id", orgBranchReadPerms...), h.GetRoom)
	org.Put("/:organization_id/rooms/:room_id", auth, pc.RequireOrgAnyPermission("organization_id", orgBranchWritePerm),
		middleware.AuditOrg(rec, model.AuditActionOrgRoomUpdate, "org_room", "room_id", "organization_id"), h.UpdateRoom)
	org.Delete("/:organization_id/rooms/:room_id", auth, pc.RequireOrgAnyPermission("organization_id", orgBranchWritePerm),
		middleware.AuditOrg(rec, model.AuditActionOrgRoomDelete, "org_room", "room_id", "organization_id"), h.DeleteRoom)

	org.Get("/:organization_id/schedule", auth, pc.RequireOrgAnyPermission("organization_id", orgScheduleViewPerms...), h.Schedule)
}
