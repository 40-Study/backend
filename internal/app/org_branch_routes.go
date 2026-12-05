package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerOrgBranchRoutes (GD1 B1d): chi nhánh, phòng học, lịch tổng của tổ chức; gắn kho phòng vào ClassService và
// ScheduleService đang phục vụ route lớp/buổi (cùng con trỏ handler đang giữ) để room_id của lớp/buổi được kiểm.
func registerOrgBranchRoutes(fiberApp *fiber.App, res *Resources, services *Services, pc *middleware.PermissionChecker) {
	repo := repository.NewOrgBranchRepository(res.DB)
	if services.Class != nil {
		services.Class.WithRooms(repo)
	}
	if services.Schedule != nil {
		services.Schedule.WithRooms(repo)
	}
	h := handler.NewOrgBranchHandler(service.NewOrgBranchService(repo), service.NewOrgScheduleService(repo))
	router.SetupOrgBranchRoutes(fiberApp.Group("/api"), res.Config, h, res.Redis, pc, services.AuditLog)
}
