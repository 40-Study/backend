package database

import (
	"fmt"
	"log"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"study.com/v1/internal/config"
	"study.com/v1/internal/model"
)

func Connect(cfg *config.Config) (*gorm.DB, error) {
	dsn := fmt.Sprintf("host=%s user=%s password=%s dbname=%s port=%s sslmode=disable TimeZone=Asia/Ho_Chi_Minh",
		cfg.DBHost,
		cfg.DBUser,
		cfg.DBPassword,
		cfg.DBName,
		cfg.DBPort,
	)

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
		// M-06 (audit 260909 vòng 2): TranslateError bật để GORM dịch lỗi vi phạm unique
		// constraint của Postgres (SQLSTATE 23505) thành gorm.ErrDuplicatedKey — service layer
		// (payment_service.go/coin_service.go) dùng errors.Is(err, gorm.ErrDuplicatedKey) để
		// nhận diện "giao dịch ngân hàng đã được dùng rồi" (chống replay) mà không phải parse
		// driver-specific error string.
		TranslateError: true,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("failed to get sql db: %w", err)
	}

	sqlDB.SetMaxIdleConns(10)
	sqlDB.SetMaxOpenConns(100)
	sqlDB.SetConnMaxLifetime(time.Hour)

	log.Println("Connected to Postgres successfully")
	return db, nil
}

func Migrate(db *gorm.DB) error {
	// Drop deprecated column from old schema
	if db.Migrator().HasColumn(&model.Lesson{}, "content_type") {
		if err := db.Migrator().DropColumn(&model.Lesson{}, "content_type"); err != nil {
			log.Printf("[WARN] Failed to drop lessons.content_type column: %v", err)
		}
	}

	// Giờ học TIMESTAMPTZ -> time: phải trước AutoMigrate, xem migrateTimeOfDayColumns.
	if err := migrateTimeOfDayColumns(db); err != nil {
		return err
	}
	// Cột thời điểm buổi học timestamp -> timestamptz: cũng phải trước AutoMigrate, xem migrateInstantColumnsUp.
	if err := migrateInstantColumnsUp(db); err != nil {
		return err
	}
	// orders.buyer_id / beneficiary_user_id (phụ huynh mua cho con): điền + NOT NULL trước AutoMigrate, xem
	// order_buyer_beneficiary_backfill.go.
	if err := migrateOrderBuyerBeneficiaryColumns(db); err != nil {
		return err
	}
	// absence_requests: người gửi đơn (học sinh tự xin phép), parent_user_id nullable; trước AutoMigrate, xem
	// absence_request_requester_migration.go.
	if err := migrateAbsenceRequestRequesterColumns(db); err != nil {
		return err
	}
	// audit_logs.organization_id (GD0 B0c): thêm cột với lock_timeout trước AutoMigrate, xem audit_log_org_migration.go.
	if err := migrateAuditLogOrganizationColumn(db); err != nil {
		return err
	}

	if err := db.AutoMigrate(
		// ===== 1. Base Tables (độc lập) =====
		&model.Organization{},

		// ===== 2. Users & Auth =====
		&model.User{},
		&model.VerificationCode{},
		&model.UserOAuthProvider{},
		&model.ParentStudentRelation{},
		&model.ParentInvitation{},
		&model.ParentLinkRequest{},
		&model.ParentLinkAttempt{},
		// Nhật ký hoạt động quản trị (plan 261008 phase 3): không FK, không ràng buộc thứ tự.
		&model.AuditLog{},

		// ===== 3. Roles & Permissions (phụ thuộc Organization) =====
		&model.SystemRole{},
		&model.Permission{},
		&model.Role{},
		&model.SystemRolePermission{},
		&model.SystemRolePermissionSeed{},
		&model.RolePermission{},
		&model.OrgRolePermissionSeed{}, // dấu backfill quyền org role (repository/default_org_roles.go)

		// ===== 4. User Roles (phụ thuộc User, Organization, Role, SystemRole) =====
		&model.UserSystemRole{},
		&model.UserOrganizationRole{},

		// ===== 5. Course Management (phụ thuộc User, Organization) =====
		&model.Category{},
		&model.Tag{},
		&model.Course{},
		&model.Section{},
		&model.Lesson{},
		&model.LessonContent{},
		&model.LessonVideo{},
		&model.LessonArticle{},
		&model.LessonAttachment{},

		// ===== 5b. Course Exercises & Content Progress (phụ thuộc User, Course, LessonContent) =====
		&model.CourseExercise{},
		&model.ExerciseTestCase{},
		&model.ExerciseSubmission{},
		&model.ContentProgress{},

		// ===== 6. Enrollment & Progress (phụ thuộc User, Course) =====
		&model.Enrollment{},
		&model.LessonProgress{},

		// ===== 7. Certificates (phụ thuộc User, Course, Enrollment) =====
		&model.Certificate{},
		&model.UserNote{},

		// ===== 8. Reviews & Discussions (phụ thuộc User, Course) =====
		&model.Review{},
		&model.ReviewReaction{},
		&model.Discussion{},
		&model.DiscussionVote{},

		// ===== 9. Cart & Wishlist (phụ thuộc User, Course) =====
		&model.Wishlist{},
		&model.CartItem{},
		&model.CourseIntakeSubscription{}, // đăng ký báo khai giảng của khoá học theo lớp

		// ===== 10. Quiz & Assessment (phụ thuộc Course) =====
		&model.Quiz{},
		&model.Question{},
		&model.QuestionAnswer{},
		&model.QuizAttempt{},
		&model.QuizAttemptAnswer{},

		// ===== 11. Payment & Orders (phụ thuộc User) =====
		&model.Coupon{},
		&model.IdempotencyKey{},
		&model.OrderLock{},
		&model.Order{},
		&model.OrderItem{},
		&model.CouponUsage{},
		&model.InstructorPayout{},
		&model.OrderStatusHistory{},
		&model.PaymentEvent{},
		// PlatformSetting (tính năng đơn hàng+hoàn tiền+doanh thu, quyết định #2): bảng đơn-dòng
		// lưu % phí nền tảng cấu hình được — xem model.PlatformSetting.
		&model.PlatformSetting{},

		// ===== 12. Vouchers =====
		&model.Voucher{},
		&model.VoucherApplicability{},
		&model.UserVoucher{},
		&model.VoucherLog{},

		// ===== 13. Livestream (phụ thuộc User) =====
		&model.LivestreamSession{},
		&model.Participant{},
		&model.ChatMessage{},
		&model.LivestreamAnalytics{},

		// ===== 14. Assignment & Submission (phụ thuộc Livestream, User) =====
		&model.Assignment{},
		&model.TestCase{},
		&model.Submission{},

		// ===== 15. Video Upload =====
		&model.VideoUpload{},
		&model.VideoUploadPart{},

		// ===== 16. Whiteboard =====
		&model.WhiteboardSnapshot{},

		// ===== 17. Teacher & Class (phụ thuộc User, Organization) =====
		&model.TeacherProfile{},
		&model.Class{},
		&model.TeacherClass{},
		&model.StudentClass{},
		&model.Attendance{},

		// ===== 18. Notifications (phụ thuộc User) =====
		&model.Notification{},
		&model.NotificationSettings{},
		&model.DeviceToken{},
		&model.LiveRoomOpenedReceipt{},

		// ===== 19. Reports (phụ thuộc User) =====
		&model.Report{},

		// ===== 20. Gamification (phụ thuộc User) =====
		&model.PointRule{},
		&model.UserPoint{},
		&model.PointTransaction{},
		&model.DailyCheckin{},
		&model.UserStreak{},
		&model.Achievement{},
		&model.UserAchievement{},
		&model.UserAchievementProgress{},
		&model.LeaderboardEntry{},
		&model.Reward{},
		&model.RewardRedemption{},
		&model.LearningGoal{},
		&model.UserPreference{},

		// ===== 21. Class-Lesson Content & Schedule =====
		&model.ClassLessonContent{},
		&model.ClassSchedule{},
		&model.ClassSession{},
		&model.SessionAttendance{},
		&model.ReminderSetting{},
		&model.ExtensionRequest{},
		// Quản lý bài tập của giảng viên: lịch sử nhắc nộp, dấu đã báo phụ huynh khi quá hạn (phụ thuộc Assignment, User).
		&model.AssignmentReminder{},
		&model.AssignmentOverdueParentNotice{},
		&model.AssignmentJobMarker{},
		// Discord #6: đơn xin phép vắng của phụ huynh (phụ thuộc User, ClassSession).
		&model.AbsenceRequest{},
		// Đơn xin nghỉ của giảng viên (phụ thuộc User, ClassSession).
		&model.TeacherLeaveRequest{},

		// ===== 22. Grades =====
		&model.GradeColumn{},
		&model.Grade{},
		&model.FinalGrade{},

		// ===== 23. Coins (phụ thuộc User) =====
		&model.UserCoinWallet{},
		&model.CoinTransaction{},
		&model.CoinPackage{},
		&model.CoinPurchase{},
		// M-06 (audit 260909 vòng 2): bảng chống replay giao dịch ngân hàng, dùng chung cho
		// order (payment_service.go) và coin purchase (coin_service.go).
		&model.BankTransactionUsage{},
		// Phí sàn theo kỳ (model/platform_fee.go): mức phí, đăng ký của đối tác, hoá đơn. Bảng mới, không chạm dữ liệu cũ.
		&model.PlatformFeeTier{},
		&model.PlatformSubscription{},
		&model.PlatformFeeInvoice{},
		&model.PlatformFeePaymentReview{},

		// ===== 24. Groups (phụ thuộc User, Organization) =====
		&model.Group{},
		&model.GroupMember{},
		&model.GroupJoinRequest{},

		// ===== 25. Conversations & Messages (phụ thuộc User, Group) =====
		&model.Conversation{},
		&model.ConversationParticipant{},
		&model.Message{},
		&model.MessageReaction{},
		&model.MessageAttachment{},
		&model.MessageMention{},
		// Tệp tải lên chờ gửi kèm tin nhắn (POST /api/attachments/upload).
		&model.MessageUpload{},

		// ===== 26. Contests & Competitions (phụ thuộc User, Organization) =====
		&model.Contest{},
		&model.ContestProblem{},
		&model.ContestParticipant{},
		&model.ContestSubmission{},
		&model.ContestPrize{},
		&model.ContestAward{},

		// ===== 27. Personal Calendar Events (phụ thuộc User) =====
		&model.PersonalEvent{},

		// ===== 28. Friends (phụ thuộc User) =====
		&model.Friendship{},
		&model.UserBlock{},

		// ===== 29. Lane BE-LIVE-GAME (C3): ghi hình live, đổi xu lấy voucher =====
		&model.LivestreamRecording{},
		&model.CoinReward{},
		// Câu hỏi nhanh trong buổi live (phụ thuộc livestream_sessions, users).
		&model.LivePoll{},
		&model.LivePollVote{},

		// ===== 30. Learning sessions / tracking (lane BE-TRACK 261129, phụ thuộc User, Lesson) =====
		&model.LearningSession{},
		&model.LearningSessionEvent{},
		&model.SessionEvaluation{},
		// Lịch sử chat AI do server ghi (nạp lại phiên cho harness); chỉ phụ thuộc user_id, không FK.
		&model.AIChatTurn{},

		// ===== 31. Kết nối AI agent qua MCP (phụ thuộc User): client OAuth -> grant -> token -> nhật ký gọi tool =====
		&model.MCPOAuthClient{},
		&model.MCPOAuthGrant{},
		&model.MCPAccessToken{},
		&model.MCPToolCallLog{},

		// ===== 31. Student AI Portfolio / CV (phụ thuộc User) =====
		&model.StudentPortfolio{},

		// ===== 32. Quản lý học viên của giảng viên: ngưỡng/trạng thái cảnh báo, sổ nhắc học (phụ thuộc User, Class) =====
		&model.StudentAlertThreshold{},
		&model.StudentAlert{},
		&model.LearningInactivityNotice{},

		// ===== 33. Chi nhánh / phòng của tổ chức (GD1 B1d, không FK) =====
		&model.OrgBranch{},
		&model.OrgRoom{},
		// Ví doanh thu của tổ chức: sổ cái chỉ ghi thêm (ORG-3.1, không FK).
		&model.OrgWallet{},
		&model.OrgWalletTransaction{},

		// ===== 34. Study assist analytics: attention bins, intervention quizzes, transcript/chapter archive =====
		&model.SessionAttentionBin{},
		&model.LiveFocusParentNotice{},
		&model.SessionQuizIntervention{},
		&model.SessionTranscriptChunk{},
		&model.SessionChapterSummary{},

		// ===== 35. Bảng công giảng viên theo tháng của tổ chức (phụ thuộc Organization, User) =====
		&model.OrgTimesheet{},
		&model.OrgTimesheetMonth{},
	); err != nil {
		return err
	}

	// Chạy các câu SQL idempotent SAU AutoMigrate để sửa index/constraint mà
	// AutoMigrate không tự sửa được (đổi tên/xoá index sai, partial index cho
	// bảng soft-delete, CHECK constraint mới trên bảng đã có dữ liệu). Xem
	// migrations.go — thay thế tạm thời cho tới khi có công cụ migration
	// versioned thật (golang-migrate/goose/atlas).
	if err := RunPostMigrations(db); err != nil {
		return err
	}
	// Index nhật ký theo tổ chức: CREATE INDEX CONCURRENTLY, ngoài giao dịch (GD0 B0c).
	if err := ensureAuditLogOrgIndex(db); err != nil {
		return err
	}
	// Tên chi nhánh/phòng duy nhất (partial, bỏ dòng xoá mềm), xem org_branch_migration.go (GD1 B1d).
	return ensureOrgBranchIndexes(db)
}

func Close(db *gorm.DB) error {
	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("failed to get sql db: %w", err)
	}
	return sqlDB.Close()
}
