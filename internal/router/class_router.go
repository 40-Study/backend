package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
)

func SetupClassRoutes(
	api fiber.Router,
	cfg *config.Config,
	classHandler *handler.ClassHandler,
	attendanceHandler *handler.AttendanceHandler,
	redis *redis.Client,
	permChecker *middleware.PermissionChecker,
	auditRec middleware.AuditRecorder,
) {
	// B-02: danh sách lớp của một tổ chức. GD0 B0b: ORG_CLASSES_VIEW hoặc ORG_CLASSES_MANAGE (cùng tập quyền đọc lớp
	// orgClassReadPerms ở service/org_access.go); active_org_id phải khớp tổ chức trên URL.
	api.Get("/organizations/:organization_id/classes", middleware.AuthMiddleware(cfg, redis),
		permChecker.RequireOrgAnyPermission("organization_id", "ORG_CLASSES_VIEW", "ORG_CLASSES_MANAGE"), classHandler.GetOrganizationClasses)

	classes := api.Group("/classes", middleware.AuthMiddleware(cfg, redis))
	{
		// Nhật ký tổ chức: tạo / kích hoạt lớp, gán giảng viên, đổi vai, ghi danh. Handler gắn tổ chức của lớp (lớp cá nhân: bỏ qua).
		classes.Post("/", middleware.Audit(auditRec, model.AuditActionClassCreate, "class", ""), classHandler.CreateClass)
		classes.Get("/", classHandler.GetAllClasses)
		classes.Get("/me", classHandler.GetMyClasses)
		classes.Get("/:id", classHandler.GetClassByID)
		classes.Put("/:id", middleware.Audit(auditRec, model.AuditActionClassActivate, "class", "id"), classHandler.UpdateClass)
		classes.Delete("/:id", classHandler.DeleteClass)

		// Teacher-Class
		classes.Post("/:id/teachers", middleware.Audit(auditRec, model.AuditActionClassTeacherAssign, "class", "id"), classHandler.AssignTeacherToClass)
		classes.Put("/:id/teachers/:teacherId", middleware.Audit(auditRec, model.AuditActionClassTeacherChange, "class", "id"), classHandler.ChangeTeacherRole)
		classes.Delete("/:id/teachers/:teacherId", middleware.Audit(auditRec, model.AuditActionClassTeacherRemove, "class", "id"), classHandler.RemoveTeacherFromClass)
		classes.Get("/:id/teachers", classHandler.GetTeachersByClass)
		classes.Get("/:id/assignable-teachers", classHandler.SearchAssignableTeachers)

		// Student-Class
		classes.Post("/:id/students", middleware.Audit(auditRec, model.AuditActionClassStudentEnroll, "class", "id"), classHandler.EnrollStudentToClass)
		classes.Delete("/:id/students/:studentId", middleware.Audit(auditRec, model.AuditActionClassStudentRemove, "class", "id"), classHandler.RemoveStudentFromClass)
		classes.Get("/:id/students", classHandler.GetStudentsByClass)
		classes.Get("/:id/enrollable-students", classHandler.SearchEnrollableStudents)

		// Attendances
		attendances := classes.Group("/:classId/attendances")
		{
			attendances.Post("/", attendanceHandler.MarkAttendance)
			attendances.Get("/", attendanceHandler.GetAllAttendances)
			attendances.Get("/:id", attendanceHandler.GetAttendanceByID)
			attendances.Put("/:id", attendanceHandler.UpdateAttendance)
			attendances.Delete("/:id", attendanceHandler.DeleteAttendance)
		}
	}
}
