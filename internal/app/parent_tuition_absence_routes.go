package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerParentTuitionAbsenceRoutes (Discord #8 học phí phụ huynh, #6 xin phép vắng): dựng service/handler tại chỗ,
// cùng lý do registerLessonAttachmentRoutes — không sửa Repositories/Services/Handlers mà các lane khác đang đụng.
func registerParentTuitionAbsenceRoutes(fiberApp *fiber.App, res *Resources, repos *Repositories, services *Services, permChecker *middleware.PermissionChecker) {
	tuition := service.NewParentTuitionService(repos.ParentStudent, repos.User, services.Order, services.Payment, repos.OrderStatusHistory)
	// Mua cho con: đơn tạo qua OrderService (người học = con), chọn lớp + kiểm trùng lịch của con.
	if services.ClassSelection != nil {
		tuition.SetPurchase(services.Order, services.ClassSelection, repository.NewStudentScheduleClashRepository(res.DB))
	}
	router.SetupParentTuitionRoutes(fiberApp.Group("/api"), res.Config, handler.NewParentTuitionHandler(tuition), res.Redis)

	absence := service.NewAbsenceRequestService(res.DB, repos.ParentStudent, repos.Schedule, repos.Class, repos.Course, permChecker, services.Notification)
	router.SetupAbsenceRequestRoutes(fiberApp.Group("/api"), res.Config, handler.NewAbsenceRequestHandler(absence, permChecker), res.Redis)

	// Đơn xin nghỉ của giảng viên (GET/POST /me/leave-requests).
	leave := service.NewTeacherLeaveRequestService(repository.NewTeacherLeaveRequestRepository(res.DB), repos.Schedule, repos.Class, repos.Teacher)
	router.SetupTeacherLeaveRequestRoutes(fiberApp.Group("/api"), res.Config, handler.NewTeacherLeaveRequestHandler(leave), res.Redis)
}
