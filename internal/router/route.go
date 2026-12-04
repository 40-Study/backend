package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/minio/minio-go/v7"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	asynq_queue "study.com/v1/internal/queue/asynq"
)

func SetupAllRoutes(
	app *fiber.App,
	cfg *config.Config,
	permChecker *middleware.PermissionChecker,
	authHandler *handler.AuthHandler,
	oauthHandler *handler.OAuthHandler,
	roleHandler *handler.RoleHandler,
	systemRoleHandler *handler.SystemRoleHandler,
	userSystemRoleHandler *handler.UserSystemRoleHandler,
	userOrgRoleHandler *handler.UserOrganizationRoleHandler,
	permissionHandler *handler.PermissionHandler,
	userAdminHandler *handler.UserAdminHandler,
	organizationHandler *handler.OrganizationHandler,
	profileHandler *handler.ProfileHandler,
	teacherHandler *handler.TeacherHandler,
	teacherProfileHandler *handler.TeacherProfileHandler,
	approvalHandler *handler.ApprovalHandler,
	classHandler *handler.ClassHandler,
	classLessonContentHandler *handler.ClassLessonContentHandler,
	attendanceHandler *handler.AttendanceHandler,
	categoryHandler *handler.CategoryHandler,
	tagHandler *handler.TagHandler,
	cartHandler *handler.CartHandler,
	courseHandler *handler.CourseHandler,
	sectionHandler *handler.SectionHandler,
	lessonHandler *handler.LessonHandler,
	lessonContentHandler *handler.LessonContentHandler,
	lessonPreviewHandler *handler.LessonPreviewHandler,
	enrollmentHandler *handler.EnrollmentHandler,
	uploadHandler *handler.UploadHandler,
	videoHandler *handler.VideoUploadHandler,
	hlsHandler *handler.HLSHandler,
	livestreamHandler *handler.LivestreamHandler,
	assignmentHandler *handler.AssignmentHandler,
	submissionHandler *handler.SubmissionHandler,
	chatHandler *handler.ChatHandler,
	whiteboardHandler *handler.WhiteboardHandler,
	analyticsHandler *handler.AnalyticsHandler,
	orderHandler *handler.OrderHandler,
	adminOrderHandler *handler.AdminOrderHandler,
	voucherHandler *handler.VoucherHandler,
	achievementHandler *handler.AchievementHandler,
	leaderboardHandler *handler.LeaderboardHandler,
	userStatsHandler *handler.UserStatsHandler,
	walletHandler *handler.WalletHandler,
	parentInvitationHandler *handler.ParentInvitationHandler,
	parentDashboardHandler *handler.ParentDashboardHandler,
	discussionHandler *handler.DiscussionHandler,
	noteHandler *handler.NoteHandler,
	notificationHandler *handler.NotificationHandler,
	userPreferenceHandler *handler.UserPreferenceHandler,
	scheduleHandler *handler.ScheduleHandler,
	quizHandler *handler.QuizHandler,
	gradeHandler *handler.GradeHandler,
	exerciseHandler *handler.ExerciseHandler,
	reviewHandler *handler.ReviewHandler,
	certificateHandler *handler.CertificateHandler,
	reportHandler *handler.ReportHandler,
	coinHandler *handler.CoinHandler,
	groupHandler *handler.GroupHandler,
	messageHandler *handler.MessageHandler,
	contestHandler *handler.ContestHandler,
	personalEventHandler *handler.PersonalEventHandler,
	redis *redis.Client,
	minio *minio.Client,
	aq *asynq_queue.Queue,
	auditRec middleware.AuditRecorder,
) {
	api := app.Group("/api")
	// AI Studio (open-design) đăng ký ở app/open_design_routes.go (cần socket notifier + service quiz/bài giảng).

	// Health check
	api.Get("/health", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{
			"status":  "ok",
			"message": "Server is running",
		})
	})

	SetupAuthRoutes(api, cfg, authHandler, oauthHandler, redis, permChecker)
	SetupOrgRoleRoutes(api, cfg, roleHandler, redis, permChecker, auditRec)
	SetupSystemRoleRoutes(api, cfg, systemRoleHandler, redis, permChecker, auditRec)
	SetupUserSystemRoleRoutes(api, cfg, userSystemRoleHandler, redis, permChecker, auditRec)
	SetupUserOrganizationRoleRoutes(api, cfg, userOrgRoleHandler, redis, permChecker, auditRec)
	SetupUserAdminRoutes(api, cfg, userAdminHandler, redis, permChecker, auditRec)
	SetupPermissionRoutes(api, cfg, permissionHandler, redis, permChecker, auditRec)
	SetupOrganizationRoutes(api, cfg, organizationHandler, redis, permChecker, auditRec)
	SetupProfileRoutes(api, cfg, profileHandler, redis)
	SetupTeacherRoutes(api, cfg, teacherHandler, redis, permChecker)
	// Phase 3: PHẢI trước SetupTeacherProfileRoutes — "/teacher-profiles/me" tĩnh phải thắng "/:id".
	SetupApprovalRoutes(api, cfg, approvalHandler, redis, permChecker, auditRec)
	SetupTeacherProfileRoutes(api, cfg, teacherProfileHandler, redis)
	SetupClassRoutes(api, cfg, classHandler, attendanceHandler, redis, permChecker)
	SetupCategoryRoutes(api, cfg, categoryHandler, tagHandler, redis, permChecker, auditRec)
	SetupCartRoutes(api, cfg, cartHandler, redis)
	SetupCourseRoutes(api, cfg, courseHandler, sectionHandler, lessonHandler, lessonContentHandler, lessonPreviewHandler, classHandler, classLessonContentHandler, attendanceHandler, redis, auditRec)
	SetupOrgCourseRoutes(api, cfg, courseHandler, approvalHandler, redis, permChecker, auditRec)
	SetupEnrollmentRoutes(api, cfg, enrollmentHandler, redis)
	SetupUploadRoutes(api, cfg, uploadHandler, redis, permChecker)
	SetupVideoUploadRoutes(api, videoHandler, cfg, redis)
	SetupHLSRoutes(api, hlsHandler)
	// New livestream learning platform routes
	SetupLivestreamRoutes(api, cfg, livestreamHandler, redis)
	SetupAssignmentRoutes(api, cfg, assignmentHandler, redis)
	SetupSubmissionRoutes(api, cfg, submissionHandler, redis)
	SetupChatRoutes(api, cfg, chatHandler, redis)
	SetupWhiteboardRoutes(api, cfg, whiteboardHandler, redis)
	SetupAnalyticsRoutes(api, cfg, analyticsHandler, redis)

	// Order & Payment routes
	SetupOrderRoutes(api, cfg, orderHandler, adminOrderHandler, redis, permChecker, auditRec)
	SetupVoucherRoutes(api, cfg, voucherHandler, redis, permChecker, auditRec)

	// Gamification routes
	SetupAchievementRoutes(api, cfg, achievementHandler, redis, permChecker)
	SetupLeaderboardRoutes(api, cfg, leaderboardHandler, redis)
	SetupUserStatsRoutes(api, cfg, userStatsHandler, redis)
	// Wallet routes
	SetupWalletRoutes(api, cfg, walletHandler, redis)

	// Parent Invitation routes
	SetupParentInvitationRoutes(api, cfg, parentInvitationHandler, redis)
	// Parent Dashboard routes
	SetupParentDashboardRoutes(api, cfg, parentDashboardHandler, redis)
	// Discussion forum routes
	SetupDiscussionRoutes(api, cfg, discussionHandler, redis)

	// Note routes (Phase 1 §3)
	SetupNoteRoutes(api, cfg, noteHandler, redis)

	// Notification routes
	SetupNotificationRoutes(api, cfg, notificationHandler, redis, permChecker)

	// User Preference routes
	SetupUserPreferenceRoutes(api, cfg, userPreferenceHandler, redis)

	// Schedule routes (Asynq reminders)
	SetupScheduleRoutes(api, cfg, scheduleHandler, redis)

	// Quiz routes
	SetupQuizRoutes(api, cfg, quizHandler, redis)

	// Grade routes
	SetupGradeRoutes(api, cfg, gradeHandler, redis)

	// Exercise routes (RabbitMQ code execution)
	SetupExerciseRoutes(api, cfg, exerciseHandler, redis)

	// Review routes
	SetupReviewRoutes(api, cfg, reviewHandler, redis)

	// Certificate routes (RabbitMQ PDF generation)
	SetupCertificateRoutes(api, cfg, certificateHandler, redis)

	// Report routes
	SetupReportRoutes(api, cfg, reportHandler, redis, permChecker, auditRec)

	// Coin routes
	SetupCoinRoutes(api, cfg, coinHandler, redis, permChecker)

	// Group routes
	SetupGroupRoutes(api, cfg, groupHandler, redis)

	// Message routes
	SetupMessageRoutes(api, cfg, messageHandler, redis)

	// Contest routes
	SetupContestRoutes(api, cfg, contestHandler, redis, permChecker, auditRec)

	// Personal Event routes
	SetupPersonalEventRoutes(api, cfg, personalEventHandler, redis)
}
