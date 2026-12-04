package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupAssignmentManageRoutes: quản lý bài tập của giảng viên (xem API_DOCUMENTATION.md, mục "Quản lý bài tập của giảng
// viên"). Quyền kiểm ở service theo từng bài/lớp, không theo vai trong token: ghi = CanManage / admin / ORG_ASSIGNMENTS_MANAGE
// ở tổ chức của lớp; đọc thêm ORG_CLASSES_VIEW / ORG_CLASSES_MANAGE; chốt điểm / cho 0 điểm thêm quyền chấm sổ điểm lớp.
// scope=org của việc cần làm / danh sách kiểm người gọi có quyền đọc bài tập ở tổ chức đang chọn (service/org_access.go).
func SetupAssignmentManageRoutes(api fiber.Router, cfg *config.Config, h *handler.AssignmentManageHandler, rdb *redis.Client) {
	auth := middleware.AuthMiddleware(cfg, rdb)

	api.Get("/teacher/assignments/todo/count", auth, h.TodoCount)
	api.Get("/teacher/assignments/todo", auth, h.Todo)
	api.Get("/teacher/assignments", auth, h.List)

	api.Get("/assignments/:id/stats", auth, h.Stats)
	api.Get("/assignments/:id/roster", auth, h.Roster)
	api.Get("/assignments/:id/reminders", auth, h.Reminders)
	api.Post("/assignments/:id/reminders", auth, h.Remind)
	api.Post("/assignments/:id/finalize-grades", auth, h.FinalizeGrades)
	api.Post("/assignments/:id/zero-grades", auth, h.ZeroGrades)
	api.Post("/assignments/:id/zero-grades/undo", auth, h.UndoZeroGrades)
	api.Post("/assignments/:id/extend", auth, h.Extend)
	api.Post("/assignments/:id/close", auth, h.Close)
	api.Post("/assignments/:id/reopen", auth, h.Reopen)
	api.Post("/assignments/:id/duplicate", auth, h.Duplicate)
	api.Post("/assignments/:id/regrade", auth, h.Regrade)
	api.Post("/assignments/:id/extension-requests", auth, h.CreateExtensionRequest)
	api.Get("/assignments/:id/extension-requests", auth, h.ListExtensionRequests)
	api.Post("/extension-requests/:requestId/approve", auth, h.ApproveExtension)
	api.Post("/extension-requests/:requestId/reject", auth, h.RejectExtension)
}
