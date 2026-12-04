package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupOrgFacilityRoutes: chi nhánh, phòng học (ORG-1.6) và lịch tổng của tổ chức (ORG-1.7). Mọi route gắn auth rồi
// RequireOrgAnyPermission trên :organization_id: quản trị hệ thống theo vai đang chọn, hoặc org role active trong ĐÚNG tổ chức
// đó và đang chọn tổ chức đó. Gắn từng route (không group.Use trên prefix "/organizations", xem user_organization_role_router.go).
//
//   - Đọc chi nhánh/phòng: ORG_BRANCHES_MANAGE, ORG_CLASSES_VIEW, ORG_CLASSES_MANAGE hoặc ORG_SCHEDULE_MANAGE (người xếp lớp, xếp
//     lịch phải chọn được phòng).
//   - Ghi chi nhánh/phòng: ORG_BRANCHES_MANAGE.
//   - Lịch tổng: ORG_CLASSES_VIEW, ORG_CLASSES_MANAGE hoặc ORG_SCHEDULE_MANAGE.
//   - Giảng viên của tổ chức: các quyền trên hoặc ORG_LEAVE_APPROVE.
func SetupOrgFacilityRoutes(
	api fiber.Router,
	cfg *config.Config,
	facilities *handler.OrgBranchRoomHandler,
	schedule *handler.OrgScheduleHandler,
	redis *redis.Client,
	permChecker *middleware.PermissionChecker,
) {
	auth := middleware.AuthMiddleware(cfg, redis)
	read := permChecker.RequireOrgAnyPermission("organization_id", "ORG_BRANCHES_MANAGE", "ORG_CLASSES_VIEW", "ORG_CLASSES_MANAGE", "ORG_SCHEDULE_MANAGE")
	write := permChecker.RequireOrgPermission("organization_id", "ORG_BRANCHES_MANAGE")
	scheduleRead := permChecker.RequireOrgAnyPermission("organization_id", "ORG_CLASSES_VIEW", "ORG_CLASSES_MANAGE", "ORG_SCHEDULE_MANAGE")

	const org = "/organizations/:organization_id"
	api.Get(org+"/branches", auth, read, facilities.ListBranches)
	api.Post(org+"/branches", auth, write, facilities.CreateBranch)
	api.Put(org+"/branches/:branch_id", auth, write, facilities.UpdateBranch)
	api.Delete(org+"/branches/:branch_id", auth, write, facilities.DeleteBranch)
	api.Post(org+"/branches/:branch_id/rooms", auth, write, facilities.CreateRoom)
	api.Put(org+"/rooms/:room_id", auth, write, facilities.UpdateRoom)
	api.Delete(org+"/rooms/:room_id", auth, write, facilities.DeleteRoom)

	api.Get(org+"/schedule", auth, scheduleRead, schedule.List)
	// Giảng viên của tổ chức: bộ lọc lịch tổng và ô chọn người dạy thay (thêm ORG_LEAVE_APPROVE).
	teachersRead := permChecker.RequireOrgAnyPermission("organization_id", "ORG_CLASSES_VIEW", "ORG_CLASSES_MANAGE", "ORG_SCHEDULE_MANAGE", "ORG_LEAVE_APPROVE")
	api.Get(org+"/teachers", auth, teachersRead, schedule.Teachers)
}
