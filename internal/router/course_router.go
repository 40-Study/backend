package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
)

func SetupCourseRoutes(
	api fiber.Router,
	cfg *config.Config,
	courseHandler *handler.CourseHandler,
	sectionHandler *handler.SectionHandler,
	lessonHandler *handler.LessonHandler,
	lessonContentHandler *handler.LessonContentHandler,
	lessonPreviewHandler *handler.LessonPreviewHandler,
	classHandler *handler.ClassHandler,
	classLessonContentHandler *handler.ClassLessonContentHandler,
	attendanceHandler *handler.AttendanceHandler,
	redis *redis.Client,
	auditRec middleware.AuditRecorder,
) {
	auth := middleware.AuthMiddleware(cfg, redis)

	// Courses - public read, auth required for write
	courses := api.Group("/courses")
	{
		// Public routes
		courses.Get("/", courseHandler.GetAllCourses)
		courses.Get("/slug/:slug", middleware.OptionalAuth(cfg, redis), courseHandler.GetCourseBySlug)
		// F1 (QA vòng 2 260929): công khai, KHÔNG qua `auth` — khách xem thử bài is_preview của
		// khoá đã published. Điều kiện published/preview tự kiểm trong service, xem
		// lesson_preview_handler.go.
		courses.Get("/:slug/preview-lessons/:lesson_id/contents", lessonPreviewHandler.GetPreviewContents)
		// "/mine" phải đăng ký TRƯỚC "/:id" — segment tĩnh cần thắng segment tham số cùng cấp
		// (P1 QA 260927 teacher: xem GetMyCourses).
		courses.Get("/mine", auth, courseHandler.GetMyCourses)
		courses.Get("/:id", auth, courseHandler.GetCourseByID)

		// Protected routes - require authentication
		courses.Post("/", auth, courseHandler.CreateCourse)
		courses.Put("/:id", auth, courseHandler.UpdateCourse)
		// QA4-A09: admin xoá khoá học được ghi nhật ký quản trị; giảng viên tự xoá khoá của mình thì
		// handler gọi middleware.SkipAudit (không phải hành động quản trị).
		courses.Delete("/:id", auth, middleware.Audit(auditRec, model.AuditActionCourseDelete, "course", "id"), courseHandler.DeleteCourse)

		// Classes under courses
		classes := courses.Group("/:course_id/classes", auth)
		{
			classes.Get("/", classHandler.GetClassesByCourseID)
			classes.Post("/", middleware.Audit(auditRec, model.AuditActionClassCreate, "class", ""), classHandler.CreateClassForCourse)
			classes.Get("/:id", classHandler.GetClassByID)
			classes.Put("/:id", middleware.Audit(auditRec, model.AuditActionClassActivate, "class", "id"), classHandler.UpdateClass)
			classes.Delete("/:id", classHandler.DeleteClass)

			// Teacher-Class
			classes.Post("/:id/teachers", middleware.Audit(auditRec, model.AuditActionClassTeacherAssign, "class", "id"), classHandler.AssignTeacherToClass)
			classes.Delete("/:id/teachers/:teacherId", classHandler.RemoveTeacherFromClass)
			classes.Get("/:id/teachers", classHandler.GetTeachersByClass)

			// Student-Class
			classes.Post("/:id/students", middleware.Audit(auditRec, model.AuditActionClassStudentEnroll, "class", "id"), classHandler.EnrollStudentToClass)
			classes.Delete("/:id/students/:studentId", classHandler.RemoveStudentFromClass)
			classes.Get("/:id/students", classHandler.GetStudentsByClass)

			// Content schedule for class
			classes.Get("/:id/contents", classLessonContentHandler.GetContentScheduleForClass)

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

		// Sections under courses
		sections := courses.Group("/:course_id/sections", auth)
		{
			sections.Post("/", sectionHandler.CreateSection)
			sections.Get("/", sectionHandler.GetAllSections)
			sections.Get("/:id", sectionHandler.GetSectionByID)
			sections.Put("/reorder", sectionHandler.ReorderSections)
			sections.Put("/:id", sectionHandler.UpdateSection)
			sections.Delete("/:id", sectionHandler.DeleteSection)
		}
	}

	// Sections - flattened routes for lessons
	sectionLessons := api.Group("/sections/:section_id/lessons", auth)
	{
		sectionLessons.Post("/", lessonHandler.CreateLesson)
		sectionLessons.Get("/", lessonHandler.GetAllLessons)
		sectionLessons.Put("/reorder", lessonHandler.ReorderLessons)
	}

	// Lessons - flattened routes
	lessons := api.Group("/lessons", auth)
	{
		lessons.Get("/:id", lessonHandler.GetLessonByID)
		lessons.Put("/:id", lessonHandler.UpdateLesson)
		lessons.Delete("/:id", lessonHandler.DeleteLesson)

		// Contents under lessons
		contents := lessons.Group("/:lesson_id/contents")
		{
			contents.Post("/", lessonContentHandler.CreateContent)
			contents.Get("/", lessonContentHandler.GetContent)
			contents.Put("/reorder", lessonContentHandler.ReorderContents)
			contents.Put("/:id", lessonContentHandler.UpdateContent)
			contents.Delete("/:id", lessonContentHandler.DeleteContent)
		}
	}

	// ClassLessonContent routes - assign classes to lesson contents with scheduling
	lessonContents := api.Group("/lesson-contents", auth)
	{
		lessonContents.Post("/:id/classes/bulk", classLessonContentHandler.BulkAssignClassesToContent)
		lessonContents.Post("/:id/classes", classLessonContentHandler.AssignClassToContent)
		lessonContents.Get("/:id/classes", classLessonContentHandler.GetClassesForContent)
		lessonContents.Put("/:id/classes/:class_id", classLessonContentHandler.UpdateClassContentSchedule)
		lessonContents.Delete("/:id/classes/:class_id", classLessonContentHandler.RemoveClassFromContent)
	}
}
