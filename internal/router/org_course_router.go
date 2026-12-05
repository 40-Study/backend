package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupOrgCourseRoutes: khoá học của tổ chức. Quyền đọc theo đúng tổ chức trên URL (RequireOrgAnyPermission): xem, quản lý
// hoặc duyệt nội bộ khoá của tổ chức (cùng tập quyền orgCourseReadPerms ở service/org_access.go). Sửa khoá đi qua /courses như
// cũ (service nâng quyền cho người quản lý tổ chức).
func SetupOrgCourseRoutes(
	api fiber.Router,
	cfg *config.Config,
	courseHandler *handler.CourseHandler,
	redis *redis.Client,
	permChecker *middleware.PermissionChecker,
) {
	auth := middleware.AuthMiddleware(cfg, redis)
	api.Get("/organizations/:organization_id/courses", auth,
		permChecker.RequireOrgAnyPermission("organization_id", "ORG_COURSES_VIEW", "ORG_COURSES_MANAGE", "COURSES_APPROVE_OWN_ORG"),
		courseHandler.GetOrganizationCourses)
}
