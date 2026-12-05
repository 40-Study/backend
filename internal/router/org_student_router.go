package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// Quyền đọc học viên của tổ chức: cùng tập orgInsightReadPerms ở service/org_access.go.
var orgStudentReadPerms = []string{"TRACKING_VIEW_ORG_STUDENTS", "ORG_STUDENTS_VIEW", "ORG_STUDENT_ALERTS_MANAGE"}

// SetupOrgStudentRoutes: danh bạ, hồ sơ, cảnh báo học viên của tổ chức (ORG-2.x). Cổng RequireOrgAnyPermission đòi org role
// active trong ĐÚNG tổ chức trên URL và tổ chức đó là active_org_id; service kiểm lại quyền theo tổ chức.
func SetupOrgStudentRoutes(api fiber.Router, cfg *config.Config, h *handler.OrgStudentHandler, rdb *redis.Client, permChecker *middleware.PermissionChecker) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	read := permChecker.RequireOrgAnyPermission("organization_id", orgStudentReadPerms...)

	students := api.Group("/organizations/:organization_id/students", auth, read)
	students.Get("/", h.ListStudents)
	students.Get("/classes", h.ListClasses)
}
