package app

import (
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/storage"
)

type Handlers struct {
	// ===== Auth & Role =====
	Auth                 *handler.AuthHandler
	Role                 *handler.RoleHandler
	SystemRole           *handler.SystemRoleHandler
	UserSystemRole       *handler.UserSystemRoleHandler
	UserOrganizationRole *handler.UserOrganizationRoleHandler
	Permission           *handler.PermissionHandler
	UserAdmin            *handler.UserAdminHandler

	// ===== Organization & Profile =====
	Organization *handler.OrganizationHandler
	Profile      *handler.ProfileHandler

	// ===== Teacher =====
	Teacher        *handler.TeacherHandler
	TeacherProfile *handler.TeacherProfileHandler
	Approval       *handler.ApprovalHandler // Phase 3 duyệt khoá học + duyệt giáo viên

	// ===== Class =====
	Class              *handler.ClassHandler
	ClassLessonContent *handler.ClassLessonContentHandler
	Attendance         *handler.AttendanceHandler

	// ===== Course Management =====
	Category      *handler.CategoryHandler
	Tag           *handler.TagHandler
	Cart          *handler.CartHandler
	CourseHandler *handler.CourseHandler
	Section       *handler.SectionHandler
	Lesson        *handler.LessonHandler
	LessonContent *handler.LessonContentHandler
	LessonPreview *handler.LessonPreviewHandler
	Enrollment    *handler.EnrollmentHandler

	// ===== Upload & Video =====
	Upload      *handler.UploadHandler
	VideoUpload *handler.VideoUploadHandler
	HLS         *handler.HLSHandler

	// ===== Livestream Learning Platform =====
	Livestream *handler.LivestreamHandler
	Assignment *handler.AssignmentHandler
	Submission *handler.SubmissionHandler
	Chat       *handler.ChatHandler
	Whiteboard *handler.WhiteboardHandler
	Analytics  *handler.AnalyticsHandler

	// ===== Order & Payment =====
	Order      *handler.OrderHandler
	Voucher    *handler.VoucherHandler
	AdminOrder *handler.AdminOrderHandler

	// ===== Gamification =====
	Achievement *handler.AchievementHandler
	Leaderboard *handler.LeaderboardHandler
	UserStats   *handler.UserStatsHandler
	// ===== Wallet =====
	Wallet *handler.WalletHandler
	// Phase 4: rút tiền giảng viên
	Withdrawal *handler.WithdrawalHandler

	// ===== OAuth =====
	OAuth *handler.OAuthHandler

	// ===== Discussion Forum =====
	Discussion *handler.DiscussionHandler
	// ===== Note (Phase 1 §3) =====
	Note *handler.NoteHandler

	// ===== Notification =====
	Notification *handler.NotificationHandler
	// Broadcast (phase 4), nhật ký hoạt động (phase 3), cấu hình hệ thống (phase 5).
	AdminBroadcast *handler.AdminBroadcastHandler
	AuditLog       *handler.AuditLogHandler
	AdminSettings  *handler.AdminSettingsHandler

	// ===== User Preference =====
	UserPreference *handler.UserPreferenceHandler

	// ===== Parent Invitation =====
	ParentInvitation *handler.ParentInvitationHandler

	// ===== Parent Dashboard =====
	ParentDashboard *handler.ParentDashboardHandler
	ParentLink      *handler.ParentLinkHandler

	// ===== Schedule =====
	Schedule *handler.ScheduleHandler

	// ===== Quiz =====
	Quiz *handler.QuizHandler

	// ===== Grade =====
	Grade *handler.GradeHandler

	// ===== Exercise =====
	Exercise *handler.ExerciseHandler

	// ===== Review =====
	Review *handler.ReviewHandler

	// ===== Certificate =====
	Certificate *handler.CertificateHandler

	// ===== Report =====
	Report *handler.ReportHandler

	// ===== Coin =====
	Coin *handler.CoinHandler

	// ===== Group =====
	Group *handler.GroupHandler

	// ===== Message =====
	Message *handler.MessageHandler

	// ===== Contest =====
	Contest *handler.ContestHandler

	// ===== Personal Event =====
	PersonalEvent *handler.PersonalEventHandler

	// ===== Friends =====
	Friendship *handler.FriendshipHandler
}

// C-12/H-11 (audit 260909 vòng 2): permChecker được tiêm vào đây để CourseHandler/
// SectionHandler/LessonHandler/ClassHandler tính "actor có phải SYSTEM_ADMIN không" (cho phép
// admin sửa/xóa tài nguyên của người khác) mà không phải tiêm PermissionChecker vào tầng
// service (xem ghi chú requireClassTeacherOrAdmin trong class_service.go).
func InitHandlers(services *Services, repos *Repositories, minioClient *storage.MinioClient, cfg *config.Config, permChecker *middleware.PermissionChecker) *Handlers {
	return &Handlers{
		// ===== Auth & Role =====
		Auth:                 handler.NewAuthHandler(services.Auth),
		Role:                 handler.NewRoleHandler(services.Role, permChecker),
		SystemRole:           handler.NewSystemRoleHandler(services.SystemRole),
		UserSystemRole:       handler.NewUserSystemRoleHandler(services.UserSystemRole),
		UserOrganizationRole: handler.NewUserOrganizationRoleHandler(services.UserOrganizationRole, permChecker),
		Permission:           handler.NewPermissionHandler(services.Permission),
		UserAdmin:            handler.NewUserAdminHandler(services.UserAdmin),

		// ===== Organization & Profile =====
		Organization: handler.NewOrganizationHandler(services.Organization),
		Profile:      handler.NewProfileHandler(services.Profile, services.UserOrganizationRole),

		// ===== Teacher =====
		Teacher:        handler.NewTeacherHandler(services.Teacher),
		TeacherProfile: handler.NewTeacherProfileHandler(services.TeacherProfile),
		Approval:       handler.NewApprovalHandler(services.CourseReview, services.TeacherApplication),

		// ===== Class =====
		Class:              handler.NewClassHandler(services.Class, permChecker),
		ClassLessonContent: handler.NewClassLessonContentHandler(services.ClassLessonContent, permChecker),
		Attendance:         handler.NewAttendanceHandler(services.Attendance, permChecker),

		// ===== Course Management =====
		Category:      handler.NewCategoryHandler(services.Category),
		Tag:           handler.NewTagHandler(services.Tag),
		Cart:          handler.NewCartHandler(services.Cart),
		CourseHandler: handler.NewCourseHandler(services.CourseService, permChecker),
		Section:       handler.NewSectionHandler(services.Section, permChecker),
		Lesson:        handler.NewLessonHandler(services.Lesson, permChecker),
		LessonContent: handler.NewLessonContentHandler(services.LessonContent, permChecker),
		LessonPreview: handler.NewLessonPreviewHandler(services.LessonContent),
		Enrollment:    handler.NewEnrollmentHandler(services.Enrollment, permChecker).WithClassSelection(services.ClassSelection),

		// ===== Upload & Video =====
		Upload:      handler.NewUploadHandler(services.Upload),
		VideoUpload: handler.NewVideoUploadHandler(services.VideoUpload),
		HLS:         handler.NewHLSHandler(minioClient, repos.VideoUpload),

		// ===== Livestream Learning Platform =====
		Livestream: handler.NewLivestreamHandler(services.Livestream, permChecker),
		Assignment: handler.NewAssignmentHandler(services.Assignment, services.Livekit, permChecker),
		Submission: handler.NewSubmissionHandler(services.Submission, permChecker),
		Chat:       handler.NewChatHandler(services.Chat),
		Whiteboard: handler.NewWhiteboardHandler(services.Whiteboard, services.Livekit),
		Analytics:  handler.NewAnalyticsHandler(services.Analytics, permChecker),

		// ===== Order & Payment =====
		Order:      handler.NewOrderHandler(services.Order, services.Payment, permChecker),
		Voucher:    handler.NewVoucherHandler(services.Voucher),
		AdminOrder: handler.NewAdminOrderHandler(services.Order, services.AdminOrder, services.PlatformSetting),

		// ===== Gamification =====
		Achievement: handler.NewAchievementHandler(services.Achievement),
		Leaderboard: handler.NewLeaderboardHandler(services.Leaderboard, permChecker),
		UserStats:   handler.NewUserStatsHandler(services.UserStats, permChecker),
		// ===== Wallet =====
		Wallet:     handler.NewWalletHandler(services.Wallet),
		Withdrawal: handler.NewWithdrawalHandler(services.Withdrawal),

		// ===== OAuth =====
		OAuth: handler.NewOAuthHandler(services.OAuth, cfg),

		// ===== Discussion Forum =====
		Discussion: handler.NewDiscussionHandler(services.Discussion),
		// ===== Note (Phase 1 §3) =====
		Note: handler.NewNoteHandler(services.Note),

		// ===== Notification =====
		Notification:   handler.NewNotificationHandler(services.Notification),
		AdminBroadcast: handler.NewAdminBroadcastHandler(services.Broadcast),
		AuditLog:       handler.NewAuditLogHandler(services.AuditLog),
		AdminSettings:  handler.NewAdminSettingsHandler(services.PlatformSetting),

		// ===== User Preference =====
		UserPreference: handler.NewUserPreferenceHandler(services.UserPreference),

		// ===== Parent Invitation =====
		ParentInvitation: handler.NewParentInvitationHandler(services.ParentInvitation),

		// ===== Parent Dashboard =====
		ParentDashboard: handler.NewParentDashboardHandler(services.ParentDashboard).WithChildService(services.ParentChild),
		ParentLink:      handler.NewParentLinkHandler(services.ParentLink),

		// ===== Schedule =====
		Schedule: handler.NewScheduleHandler(services.Schedule, permChecker),

		// ===== Quiz =====
		Quiz: handler.NewQuizHandler(services.Quiz, permChecker),

		// ===== Grade =====
		Grade: handler.NewGradeHandler(services.Grade),

		// ===== Exercise =====
		Exercise: handler.NewExerciseHandler(services.Exercise, permChecker),

		// ===== Review =====
		Review: handler.NewReviewHandler(services.Review),

		// ===== Certificate =====
		Certificate: handler.NewCertificateHandler(services.Certificate, permChecker),

		// ===== Report =====
		Report: handler.NewReportHandler(services.Report, permChecker),

		// ===== Coin =====
		Coin: handler.NewCoinHandler(services.Coin),

		// ===== Group =====
		Group: handler.NewGroupHandler(services.Group),

		// ===== Message =====
		Message: handler.NewMessageHandler(services.Conversation),

		// ===== Contest =====
		Contest: handler.NewContestHandler(services.Contest, permChecker),

		// ===== Personal Event =====
		PersonalEvent: handler.NewPersonalEventHandler(services.PersonalEvent),

		// ===== Friends =====
		Friendship: handler.NewFriendshipHandler(services.Friendship),
	}
}
