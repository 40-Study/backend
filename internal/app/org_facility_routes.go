package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerOrgFacilityRoutes (ORG-1.6, ORG-1.7): chi nhánh, phòng học và lịch tổng của tổ chức. Dựng tại chỗ (cùng lý do
// registerParentTuitionAbsenceRoutes) và nối kiểm phòng + cảnh báo xung đột vào ClassService / ScheduleService đã dựng.
func registerOrgFacilityRoutes(fiberApp *fiber.App, res *Resources, services *Services, permChecker *middleware.PermissionChecker) {
	branchRooms := repository.NewOrgBranchRoomRepository(res.DB)
	schedule := service.NewOrgScheduleService(repository.NewOrgScheduleRepository(res.DB), repository.NewTeacherRepository(res.DB))
	services.Class.WithRoomLookup(branchRooms)
	services.Schedule.WithOrgRooms(branchRooms, schedule)
	router.SetupOrgFacilityRoutes(fiberApp.Group("/api"), res.Config,
		handler.NewOrgBranchRoomHandler(service.NewOrgBranchRoomService(branchRooms)),
		handler.NewOrgScheduleHandler(schedule), res.Redis, permChecker)
}
