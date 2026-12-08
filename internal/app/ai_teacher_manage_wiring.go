package app

import (
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
)

// newAITeacherManageDeps nối các service chỉ-đọc cho công cụ quản lý của giảng viên (đơn xin nghỉ, ví, phí sàn, cuộc thi,
// thống kê). Đơn xin nghỉ và phí sàn dựng riêng một bản không gắn notifier/ngân hàng vì AI chỉ ĐỌC qua chúng.
func newAITeacherManageDeps(res *Resources, services *Services, permChecker *middleware.PermissionChecker) service.AITeacherManageDeps {
	deps := service.AITeacherManageDeps{}
	deps.Absences = service.NewAbsenceRequestService(res.DB, repository.NewParentStudentRepository(res.DB), repository.NewScheduleRepository(res.DB),
		repository.NewClassRepository(res.DB), repository.NewCourseRepository(res.DB), permChecker, nil)
	feeRepo := repository.NewPlatformFeeRepository(res.DB)
	deps.Fees = service.NewPlatformFeeService(feeRepo, service.NewPlatformFeeLock(feeRepo), nil, nil)
	if services.Wallet != nil {
		deps.Wallet = services.Wallet
	}
	if services.Contest != nil {
		deps.Contests = services.Contest
	}
	if services.Analytics != nil {
		deps.Analytics = services.Analytics
	}
	if services.LiveRadar != nil {
		deps.LiveRadar = services.LiveRadar
	}
	deps.Contacts = service.NewTeacherContactService(repository.NewTeacherReachRepository(res.DB), nil)
	return deps
}
