package app

import (
	"context"
	"log"
	"time"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	asynq_queue "study.com/v1/internal/queue/asynq"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerAssignmentManageRoutes: quản lý bài tập của giảng viên (việc cần làm, thống kê, nhắc nộp, chốt điểm, gia hạn,
// đóng/nhân bản, chấm lại khi đổi test case) + hai job nền: báo phụ huynh khi quá hạn (15 phút) và quét chấm lại (5 phút).
// Cả hai job chạy được trên nhiều instance (dấu ON CONFLICT cho phụ huynh, khoá Redis theo bài cho chấm lại).
func registerAssignmentManageRoutes(fiberApp *fiber.App, res *Resources, services *Services, permChecker *middleware.PermissionChecker,
	assignmentHandler *handler.AssignmentHandler) {
	if services.Assignment == nil || services.Submission == nil || services.Grade == nil {
		return
	}
	var locker service.SweepLocker
	if res.Redis != nil {
		locker = service.NewRedisSweepLocker(res.Redis)
	}
	svc := service.NewAssignmentManageService(repository.NewAssignmentManageRepository(res.DB), services.Assignment,
		repository.NewTestCaseRepository(res.DB), services.Grade, services.Notification, services.Submission, locker)
	svc.SetCache(res.Redis)
	services.Assignment.SetTestCasesChangedHook(svc.OnTestCasesChanged)
	services.Assignment.SetExtensionLookup(svc) // hạn riêng đã duyệt trong danh sách bài của học viên
	services.Assignment.SetPublishedHook(svc.OnAssignmentPublished)
	// Nhóm sửa bài /assignments/:id theo cùng luật ghi (chủ tổ chức sửa được, quyết định PO 04/12).
	if assignmentHandler != nil {
		assignmentHandler.SetEditAuthorizer(svc)
		assignmentHandler.SetExtensionReader(svc) // hạn riêng đã duyệt trong GET /assignments/:id
	}
	services.Submission.SetExtensionLookup(svc)
	if services.MCPActions != nil {
		services.MCPActions.AssignmentEdit = svc // dời hạn qua MCP theo đúng luật sửa bài của PUT /assignments/:id
	}
	router.SetupAssignmentManageRoutes(fiberApp.Group("/api"), res.Config, handler.NewAssignmentManageHandler(svc, permChecker), res.Redis)
	if res.Queue == nil {
		return
	}
	if err := res.Queue.Schedule("assignment_overdue_parent_sweep", asynq_queue.EveryInterval(15*time.Minute), func(ctx context.Context, _ []byte) error {
		_, err := svc.RunOverdueParentSweep(ctx, time.Now())
		return err
	}, "notifications"); err != nil {
		log.Printf("Warning: register assignment overdue parent sweep: %v", err)
	}
	if err := res.Queue.Schedule("assignment_regrade_sweep", asynq_queue.EveryInterval(5*time.Minute), func(ctx context.Context, _ []byte) error {
		return svc.RunRegradeSweep(ctx)
	}, "low"); err != nil {
		log.Printf("Warning: register assignment regrade sweep: %v", err)
	}
}
