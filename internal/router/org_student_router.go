package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
)

// Quyền đọc học viên của tổ chức: cùng tập orgInsightReadPerms ở service/org_access.go (ORG_STUDENTS_MANAGE ngụ ý VIEW).
var orgStudentReadPerms = []string{"TRACKING_VIEW_ORG_STUDENTS", "ORG_STUDENTS_VIEW", "ORG_STUDENTS_MANAGE", "ORG_STUDENT_ALERTS_MANAGE"}

// orgAlertManagePerm: ghi cảnh báo / ngưỡng / tính lại của tổ chức.
const orgAlertManagePerm = "ORG_STUDENT_ALERTS_MANAGE"

// orgStudentProfilePerms: cổng hồ sơ tổng quan = quyền đọc học viên + ORG_FINANCE_VIEW. Người CHỈ có quyền tài chính chỉ nhận
// khối học phí + thông tin nhận diện cơ bản (service.OrgStudentService.GetProfile), không có lớp, điểm, điểm danh, phụ huynh.
var orgStudentProfilePerms = append(append([]string{}, orgStudentReadPerms...), "ORG_FINANCE_VIEW")

// SetupOrgStudentRoutes: danh bạ, hồ sơ, cảnh báo học viên của tổ chức (ORG-2.x). Cổng RequireOrgAnyPermission đòi org role
// active trong ĐÚNG tổ chức trên URL và tổ chức đó là active_org_id; service kiểm lại quyền theo tổ chức.
func SetupOrgStudentRoutes(api fiber.Router, cfg *config.Config, h *handler.OrgStudentHandler, ih *handler.StudentInsightHandler, rdb *redis.Client, permChecker *middleware.PermissionChecker) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	read := permChecker.RequireOrgAnyPermission("organization_id", orgStudentReadPerms...)
	profile := permChecker.RequireOrgAnyPermission("organization_id", orgStudentProfilePerms...)

	students := api.Group("/organizations/:organization_id/students", auth)
	students.Get("/", read, h.ListStudents)
	students.Get("/classes", read, h.ListClasses)
	students.Get("/:studentId", profile, h.GetProfile)

	// Các tab chi tiết của hồ sơ: cùng handler với /teachers/me/student-insights nhưng phạm vi tổ chức (handler đọc
	// organization_id trên URL), nên chỉ thấy dữ liệu của lớp thuộc tổ chức.
	insights := api.Group("/organizations/:organization_id/student-insights", auth, read)
	insights.Get("/:studentId/assignments", ih.GetAssignments)
	insights.Get("/:studentId/attendance", ih.GetAttendance)
	insights.Get("/:studentId/grades", ih.GetGrades)
	insights.Get("/:studentId/progress", ih.GetProgress)
	insights.Get("/:studentId/ai-evaluations", ih.GetEvaluations)
}

// SetupOrgStudentAlertRoutes: cảnh báo sớm và ngưỡng cảnh báo của tổ chức (ORG-2.3), cùng handler với /teachers/me/... nhưng
// phạm vi tổ chức (handler đọc organization_id trên URL). Đọc: một trong các quyền đọc học viên; ghi (bỏ qua cảnh báo, tính lại,
// sửa ngưỡng): ORG_STUDENT_ALERTS_MANAGE. Sửa / bỏ ngưỡng (student_alert_threshold.update) và tính lại cảnh báo
// (student_alert.recompute) ghi nhật ký gắn tổ chức trên URL (AuditOrg, sau cổng quyền tổ chức).
func SetupOrgStudentAlertRoutes(api fiber.Router, cfg *config.Config, ih *handler.StudentInsightHandler, rdb *redis.Client, permChecker *middleware.PermissionChecker, auditRec middleware.AuditRecorder) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	read := permChecker.RequireOrgAnyPermission("organization_id", orgStudentReadPerms...)
	write := permChecker.RequireOrgAnyPermission("organization_id", orgAlertManagePerm)
	// Route ghi có nhật ký: cổng quyền và AuditOrg viết thẳng trong lời đăng ký (audit_org_guard_test kiểm AuditOrg đứng sau
	// RequireOrgAnyPermission cùng param).
	const upd = model.AuditActionStudentAlertThresholdUpdate

	alerts := api.Group("/organizations/:organization_id/student-alerts", auth)
	alerts.Get("/", read, ih.ListAlerts)
	alerts.Post("/recompute", permChecker.RequireOrgAnyPermission("organization_id", orgAlertManagePerm),
		middleware.AuditOrg(auditRec, model.AuditActionStudentAlertRecompute, "organization", "organization_id", "organization_id"), ih.RecomputeAlerts)
	alerts.Post("/:id/dismiss", write, ih.DismissAlert)

	th := api.Group("/organizations/:organization_id/alert-thresholds", auth)
	th.Get("/", read, ih.GetMyThresholds)
	th.Put("/", permChecker.RequireOrgAnyPermission("organization_id", orgAlertManagePerm),
		middleware.AuditOrg(auditRec, upd, "organization", "organization_id", "organization_id"), ih.PutMyThresholds)
	th.Get("/classes/:classId", read, ih.GetClassThresholds)
	th.Put("/classes/:classId", permChecker.RequireOrgAnyPermission("organization_id", orgAlertManagePerm),
		middleware.AuditOrg(auditRec, upd, "class", "classId", "organization_id"), ih.PutClassThresholds)
	th.Delete("/classes/:classId", permChecker.RequireOrgAnyPermission("organization_id", orgAlertManagePerm),
		middleware.AuditOrg(auditRec, upd, "class", "classId", "organization_id"), ih.DeleteClassThresholds)
	th.Get("/classes/:classId/students/:studentId", read, ih.GetStudentThresholds)
	th.Put("/classes/:classId/students/:studentId", permChecker.RequireOrgAnyPermission("organization_id", orgAlertManagePerm),
		middleware.AuditOrg(auditRec, upd, "user", "studentId", "organization_id"), ih.PutStudentThresholds)
	th.Delete("/classes/:classId/students/:studentId", permChecker.RequireOrgAnyPermission("organization_id", orgAlertManagePerm),
		middleware.AuditOrg(auditRec, upd, "user", "studentId", "organization_id"), ih.DeleteStudentThresholds)
}
