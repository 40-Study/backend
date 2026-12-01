package app

import (
	"gorm.io/gorm"
	"study.com/v1/internal/repository"
)

type Repositories struct {
	// ===== User & Role =====
	User                 *repository.UserRepository
	Role                 *repository.RoleRepository
	SystemRole           *repository.SystemRoleRepository
	UserSystemRole       *repository.UserSystemRoleRepository
	UserOrganizationRole *repository.UserOrganizationRoleRepository
	Permission           *repository.PermissionRepository

	// ===== Organization =====
	Organization  *repository.OrganizationRepository
	ParentStudent *repository.ParentStudentRepository
	// TeacherReach: SSOT "giảng viên nhắn được ai" (guard tạo hội thoại + danh bạ giảng viên).
	TeacherReach *repository.TeacherReachRepository
	// ParentChildRead: truy vấn chỉ-đọc cho các route phụ huynh xem lớp/bài tập/insight/gợi ý khoá của con.
	ParentChildRead *repository.ParentChildReadRepository

	// ===== Teacher =====
	Teacher        *repository.TeacherRepository
	TeacherProfile *repository.TeacherProfileRepository
	// Phase 3 duyệt khoá học + duyệt giáo viên
	CourseReview       *repository.CourseReviewRepository
	TeacherApplication *repository.TeacherApplicationRepository

	// ===== Class =====
	Class              *repository.ClassRepository
	ClassLessonContent *repository.ClassLessonContentRepository
	Attendance         *repository.AttendanceRepository

	// ===== Course & Student =====
	Course  *repository.CourseRepository
	Student *repository.StudentRepository

	// ===== Course Management =====
	Category *repository.CategoryRepository
	Tag      *repository.TagRepository
	CartItem *repository.CartItemRepository
	// ClassSelection: lớp mở / xếp lớp sau mua (chọn lớp khi mua khoá).
	ClassSelection *repository.ClassSelectionRepository
	// CourseIntake: đăng ký báo khai giảng của khoá học theo lớp.
	CourseIntake *repository.CourseIntakeRepository
	Section      *repository.SectionRepository
	Lesson       *repository.LessonRepository
	Enrollment   *repository.EnrollmentRepository

	// ===== Video =====
	VideoUpload *repository.VideoUploadRepository

	// ===== Livestream Learning Platform =====
	Livestream  *repository.LivestreamRepository
	Participant *repository.ParticipantRepository
	Assignment  *repository.AssignmentRepository
	TestCase    *repository.TestCaseRepository
	Submission  *repository.SubmissionRepository
	ChatMessage *repository.ChatMessageRepository
	Whiteboard  *repository.WhiteboardRepository
	Analytics   *repository.AnalyticsRepository

	// ===== Order & Payment =====
	// Coupon (Minor, review vòng 4b/5): TRƯỚC ĐÂY có field Coupon *repository.CouponRepository
	// ở đây — grep xác nhận 0 nơi nhận (không service/handler nào nhận repos.Coupon làm tham số
	// constructor, xem internal/app/services.go) từ khi voucher_service.go thay thế hoàn toàn
	// luồng coupon cũ (item 24, review web vòng 1 — bảng coupons không còn route/handler nào tạo
	// dữ liệu). Xóa field + dòng khởi tạo wiring chết này; KHÔNG xóa
	// internal/repository/coupon_repository.go/CouponRepository (kiểu vẫn còn test riêng
	// coupon_repository_test.go, có thể còn dùng cho migration/thao tác dữ liệu coupon cũ sau
	// này — chỉ dọn phần WIRING chết theo đúng phạm vi được giao).
	Order              *repository.OrderRepository
	OrderItem          *repository.OrderItemRepository
	Voucher            *repository.VoucherRepository
	OrderStatusHistory *repository.OrderStatusHistoryRepository
	PaymentEvent       *repository.PaymentEventRepository
	IdempotencyKey     *repository.IdempotencyKeyRepository
	OrderLock          *repository.OrderLockRepository
	// PlatformSetting (tính năng đơn hàng+hoàn tiền+doanh thu, quyết định #2): % phí nền tảng
	// cấu hình được — xem model.PlatformSetting.
	PlatformSetting *repository.PlatformSettingRepository

	// ===== Gamification =====
	Achievement *repository.AchievementRepository
	Leaderboard *repository.LeaderboardRepository
	UserStats   *repository.UserStatsRepository
	// ===== Wallet =====
	Wallet *repository.WalletRepository
	// Phase 4: yêu cầu rút tiền giảng viên
	Withdrawal *repository.WithdrawalRepository

	// ===== Coin =====
	CoinWallet      *repository.CoinWalletRepository
	CoinTransaction *repository.CoinTransactionRepository
	CoinPackage     *repository.CoinPackageRepository
	CoinPurchase    *repository.CoinPurchaseRepository

	// ===== Group =====
	Group            *repository.GroupRepository
	GroupMember      *repository.GroupMemberRepository
	GroupJoinRequest *repository.GroupJoinRequestRepository

	// ===== Conversation & Message =====
	Conversation            *repository.ConversationRepository
	ConversationParticipant *repository.ConversationParticipantRepository
	Message                 *repository.MessageRepository
	MessageReaction         *repository.MessageReactionRepository
	MessageAttachment       *repository.MessageAttachmentRepository

	// ===== OAuth =====
	OAuthProvider *repository.OAuthProviderRepository

	// ===== Parent Invitation =====
	ParentInvitation repository.ParentInvitationRepositoryInterface
	// ===== Discussion Forum =====
	Discussion *repository.DiscussionRepository
	// ===== Note (Phase 1 §3) =====
	Note repository.NoteRepositoryInterface

	// ===== Notification =====
	Notification *repository.NotificationRepository
	// Broadcast thông báo hệ thống (plan 261008 phase 4) + nhật ký hoạt động quản trị (phase 3).
	BroadcastAudience *repository.BroadcastAudienceRepository
	AuditLog          *repository.AuditLogRepository

	// ===== User Preference =====
	UserPreference *repository.UserPreferenceRepository

	// ===== Schedule =====
	Schedule *repository.ScheduleRepository

	// ===== Quiz =====
	Quiz *repository.QuizRepository

	// ===== Grade =====
	Grade *repository.GradeRepository

	// ===== Exercise =====
	Exercise *repository.ExerciseRepository

	// ===== Review =====
	Review *repository.ReviewRepository

	// ===== Certificate =====
	Certificate *repository.CertificateRepository

	// ===== Report =====
	Report *repository.ReportRepository

	// ===== Contest =====
	Contest *repository.ContestRepository

	// ===== Personal Event =====
	PersonalEvent *repository.PersonalEventRepository

	// ===== Friends =====
	Friendship *repository.FriendshipRepository
	UserBlock  *repository.UserBlockRepository
}

func InitRepositories(db *gorm.DB) *Repositories {
	return &Repositories{
		// ===== User & Role =====
		User:                 repository.NewUserRepository(db),
		Role:                 repository.NewRoleRepository(db),
		SystemRole:           repository.NewSystemRoleRepository(db),
		UserSystemRole:       repository.NewUserSystemRoleRepository(db),
		UserOrganizationRole: repository.NewUserOrganizationRoleRepository(db),
		Permission:           repository.NewPermissionRepository(db),

		// ===== Organization =====
		Organization:    repository.NewOrganizationRepository(db),
		ParentStudent:   repository.NewParentStudentRepository(db),
		TeacherReach:    repository.NewTeacherReachRepository(db),
		ParentChildRead: repository.NewParentChildReadRepository(db),

		// ===== Teacher =====
		Teacher:        repository.NewTeacherRepository(db),
		TeacherProfile: repository.NewTeacherProfileRepository(db),

		// Phase 3 duyệt khoá học + duyệt giáo viên
		CourseReview:       repository.NewCourseReviewRepository(db),
		TeacherApplication: repository.NewTeacherApplicationRepository(db),

		// ===== Class =====
		Class:              repository.NewClassRepository(db),
		ClassLessonContent: repository.NewClassLessonContentRepository(db),
		Attendance:         repository.NewAttendanceRepository(db),

		// ===== Course & Student =====
		Course:  repository.NewCourseRepository(db),
		Student: repository.NewStudentRepository(db),

		// ===== Course Management =====
		Category:       repository.NewCategoryRepository(db),
		Tag:            repository.NewTagRepository(db),
		CartItem:       repository.NewCartItemRepository(db),
		ClassSelection: repository.NewClassSelectionRepository(db),
		CourseIntake:   repository.NewCourseIntakeRepository(db),
		Section:        repository.NewSectionRepository(db),
		Lesson:         repository.NewLessonRepository(db),
		Enrollment:     repository.NewEnrollmentRepository(db),

		// ===== Video =====
		VideoUpload: repository.NewVideoUploadRepository(db),
		// ===== Livestream Learning Platform =====
		Livestream:  repository.NewLivestreamRepository(db),
		Participant: repository.NewParticipantRepository(db),
		Assignment:  repository.NewAssignmentRepository(db),
		TestCase:    repository.NewTestCaseRepository(db),
		Submission:  repository.NewSubmissionRepository(db),
		ChatMessage: repository.NewChatMessageRepository(db),
		Whiteboard:  repository.NewWhiteboardRepository(db),
		Analytics:   repository.NewAnalyticsRepository(db),

		// ===== Order & Payment =====
		Order:              repository.NewOrderRepository(db),
		OrderItem:          repository.NewOrderItemRepository(db),
		Voucher:            repository.NewVoucherRepository(db),
		OrderStatusHistory: repository.NewOrderStatusHistoryRepository(db),
		PaymentEvent:       repository.NewPaymentEventRepository(db),
		IdempotencyKey:     repository.NewIdempotencyKeyRepository(db),
		OrderLock:          repository.NewOrderLockRepository(db),
		PlatformSetting:    repository.NewPlatformSettingRepository(db),

		// ===== Gamification =====
		Achievement: repository.NewAchievementRepository(db),
		Leaderboard: repository.NewLeaderboardRepository(db),
		UserStats:   repository.NewUserStatsRepository(db),
		// ===== Wallet =====
		Wallet:     repository.NewWalletRepository(db),
		Withdrawal: repository.NewWithdrawalRepository(db),

		// ===== Coin =====
		CoinWallet:      repository.NewCoinWalletRepository(db),
		CoinTransaction: repository.NewCoinTransactionRepository(db),
		CoinPackage:     repository.NewCoinPackageRepository(db),
		CoinPurchase:    repository.NewCoinPurchaseRepository(db),

		// ===== Group =====
		Group:            repository.NewGroupRepository(db),
		GroupMember:      repository.NewGroupMemberRepository(db),
		GroupJoinRequest: repository.NewGroupJoinRequestRepository(db),

		// ===== Conversation & Message =====
		Conversation:            repository.NewConversationRepository(db),
		ConversationParticipant: repository.NewConversationParticipantRepository(db),
		Message:                 repository.NewMessageRepository(db),
		MessageReaction:         repository.NewMessageReactionRepository(db),
		MessageAttachment:       repository.NewMessageAttachmentRepository(db),

		// ===== OAuth =====
		OAuthProvider: repository.NewOAuthProviderRepository(db),

		// ===== Parent Invitation =====
		ParentInvitation: repository.NewParentInvitationRepository(db),
		// ===== Discussion Forum =====
		Discussion: repository.NewDiscussionRepository(db),
		// ===== Note (Phase 1 §3) =====
		Note: repository.NewNoteRepository(db),

		// ===== Notification =====
		Notification:      repository.NewNotificationRepository(db),
		BroadcastAudience: repository.NewBroadcastAudienceRepository(db),
		AuditLog:          repository.NewAuditLogRepository(db),

		// ===== User Preference =====
		UserPreference: repository.NewUserPreferenceRepository(db),

		// ===== Schedule =====
		Schedule: repository.NewScheduleRepository(db),

		// ===== Quiz =====
		Quiz: repository.NewQuizRepository(db),

		// ===== Grade =====
		Grade: repository.NewGradeRepository(db),

		// ===== Exercise =====
		Exercise: repository.NewExerciseRepository(db),

		// ===== Review =====
		Review: repository.NewReviewRepository(db),

		// ===== Certificate =====
		Certificate: repository.NewCertificateRepository(db),

		// ===== Report =====
		Report: repository.NewReportRepository(db),

		// ===== Contest =====
		Contest: repository.NewContestRepository(db),

		// ===== Personal Event =====
		PersonalEvent: repository.NewPersonalEventRepository(db),

		// ===== Friends =====
		Friendship: repository.NewFriendshipRepository(db),
		UserBlock:  repository.NewUserBlockRepository(db),
	}
}
