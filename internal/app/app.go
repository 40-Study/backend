package app

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/google/uuid"
	"study.com/v1/internal/database/seeds"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	asynq_queue "study.com/v1/internal/queue/asynq"
	rabbitmq_queue "study.com/v1/internal/queue/rabbitmq"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
	"study.com/v1/internal/socket"
	"study.com/v1/internal/utils"
)

type App struct {
	Resources *Resources
	Repos     *Repositories
	Services  *Services
	Handlers  *Handlers
	Fiber     *fiber.App
	// closeAI (lane BE-AI): đóng kết nối gRPC tới service AI khi server dừng; không bao giờ nil.
	closeAI func()
	// closePush: dừng hàng đợi push FCM, chờ push đã xếp gửi xong; không bao giờ nil.
	closePush func()
	// stopBackground huỷ context của việc nền khi nhận SIGINT/SIGTERM; waitBackground chờ chúng ghi kết quả.
	stopBackground context.CancelFunc
	waitBackground func(time.Duration)
}

// shutdownGrace: thời gian chờ việc nền và request đang chạy khi máy chủ dừng.
const shutdownGrace = 15 * time.Second

func New() (*App, error) {
	resources, err := InitResources()
	if err != nil {
		return nil, fmt.Errorf("failed to initialize resources: %w", err)
	}
	hub := socket.NewHub()
	go hub.Run()
	notifier := socket.NewNotifier(hub)
	repos := InitRepositories(resources.DB)
	// S6: authorizer thật (kiểm participant/thành viên nhóm), thay defaultAuthorizer cho phép mọi kênh.
	wsAuthorizer := newWSChannelAuthorizer(repos.ConversationParticipant, repos.GroupMember)
	wsAuthorizer.SetUserNameLookup(repos.User)
	socketHandler := socket.NewHandler(hub, wsAuthorizer)

	// C-02 (audit 260909): PermissionChecker triển khai thật cho RequirePermissions (trước
	// đây là no-op không dùng ở đâu). Dùng chung các repository RBAC đã có sẵn trong repos.
	// Tạo ở đây (trước InitHandlers) để C-12/H-11 (vòng 2) có thể tiêm vào CourseHandler/
	// SectionHandler/LessonHandler/ClassHandler — các handler này cần permChecker để tính
	// "actor có phải SYSTEM_ADMIN không" (override quyền owner/teacher).
	permChecker := middleware.NewPermissionChecker(repos.UserSystemRole, repos.SystemRole, repos.UserOrganizationRole, repos.Role)

	seeder := seeds.NewSeeder(resources.DB)
	if err := seeder.SeedAll("./data"); err != nil {
		log.Printf("Warning: seeder failed: %v", err)
	}
	// QA-C-01 + GD0: mọi tổ chức có đủ vai mặc định (ORG_OWNER/ADMIN/ACADEMIC/ACCOUNTANT/TEACHER/STUDENT), vai mặc định nhận
	// quyền mới chưa từng cấp, vai mang ORG_MEMBERS_MANAGE nhận quyền tách khỏi nó (một lần). Chạy SAU SeedAll để quyền mới
	// đã có trong bảng permissions. Không gán vai cho ai, chạy lại không đổi gì (repository/default_org_roles.go). Lỗi chỉ
	// cảnh báo, không chặn khởi động.
	// Đồng bộ, có giới hạn thời gian: hết giờ/lỗi chỉ cảnh báo, server vẫn chạy (vai/quyền mới chưa cấp = thiếu quyền, không
	// thừa quyền). Lần khởi động bình thường chỉ tốn một câu truy vấn (orgsNeedingRoleBackfill).
	backfillCtx, cancelBackfill := context.WithTimeout(context.Background(), 2*time.Minute)
	backfillStart := time.Now()
	rep, err := repository.BackfillOrgRolePermissions(backfillCtx, resources.DB)
	cancelBackfill()
	if err != nil {
		log.Printf("Warning: backfill organization roles/permissions failed after %s: %v", time.Since(backfillStart), err)
	}
	if rep.OrgsProcessed > 0 || err != nil {
		log.Printf("Org role backfill: %d orgs processed, %d roles created, %d default grants, %d compat grants, %d skipped (%s)",
			rep.OrgsProcessed, rep.RolesCreated, rep.DefaultGrants, rep.CompatGrants, rep.Skipped, time.Since(backfillStart))
	}

	// Ví doanh thu tổ chức: ghi bù sổ cho đơn khoá tổ chức đã thanh toán trước khi có ví (đã bị loại khỏi thu nhập giảng viên).
	// Idempotent theo (order_item_id, type); lỗi chỉ cảnh báo, không chặn khởi động.
	walletBackfillStart := time.Now()
	walletRep, walletErr := repository.BackfillOrgWalletLedger(context.Background(), resources.DB)
	if walletErr != nil {
		log.Printf("Warning: backfill org wallet ledger failed after %s: %v", time.Since(walletBackfillStart), walletErr)
	}
	if walletRep.SaleEntries > 0 || walletRep.RefundEntries > 0 || walletErr != nil {
		log.Printf("Org wallet backfill: %d orders, %d sale entries, %d refund entries, %d teachers affected (%d overdrawn, see [ORG-WALLET] warnings) (%s)",
			walletRep.Orders, walletRep.SaleEntries, walletRep.RefundEntries, walletRep.AffectedTeachers, walletRep.OverdrawnTeacher, time.Since(walletBackfillStart))
	}

	services := InitServices(resources, repos, notifier, permChecker)
	// "Đang gõ" trong DM bị chặn không được phát cho phía bên kia (cùng quy tắc với khoá gửi tin).
	wireDirectBlockRealtime(services, wsAuthorizer)
	// Phí sàn theo kỳ: dựng trước task nền và route (job mở phòng live và middleware khoá cần nó) - xem platform_fee_routes.go.
	platformFee := newPlatformFeeModule(resources, services)

	// Register tasks sau khi có services để có thể inject livestream starter
	// V3-6 (issue #58): Start() nay doi actorID (nguoi goi). Task auto-start chay nen khong co
	// nguoi goi nen dung StartAsSystem — xem comment tai LivestreamService.StartAsSystem.
	livestreamStarter := func(ctx context.Context, sessionID uuid.UUID) error {
		// Phí sàn: lớp của đối tác đang hết hạn không được tự mở phòng.
		if platformFee.LivestreamLocked(ctx, sessionID) {
			log.Printf("[PLATFORM-FEE] bỏ qua tự mở phòng live %s: đối tác hết hạn phí sàn", sessionID)
			return nil
		}
		_, err := services.Livestream.StartAsSystem(ctx, sessionID)
		return err
	}
	asynq_queue.RegisterTasks(resources.Queue, notifier, repos.Class, repos.Enrollment, resources.Redis, livestreamStarter, services.Notification)
	reminderService := service.NewLessonReminderService(resources.DB, notifier)
	if err := resources.Queue.Schedule("lesson_reminder_sweep", asynq_queue.EveryInterval(30*time.Second), func(ctx context.Context, _ []byte) error {
		return reminderService.Sweep(ctx, time.Now())
	}, "notifications"); err != nil {
		return nil, fmt.Errorf("register lesson reminder sweep: %w", err)
	}
	// Buổi học theo lịch: T-15 tự tạo + mở phòng live và báo "phòng đã mở", hết giờ +15 phút tự đóng phòng. Chạy được
	// trên nhiều instance (khoá hàng của buổi + id thông báo tất định), xem ClassSessionLiveRoomService.
	liveRooms := service.NewClassSessionLiveRoomService(resources.DB, services.Livestream, notifier)
	services.Schedule.SetLiveRoomSync(liveRooms.SyncSession) // dời/huỷ buổi thì phòng đã gắn dời/huỷ theo
	if err := resources.Queue.Schedule("class_session_live_room_sweep", asynq_queue.EveryInterval(30*time.Second), func(ctx context.Context, _ []byte) error {
		return liveRooms.Sweep(ctx, time.Now())
	}, "notifications"); err != nil {
		return nil, fmt.Errorf("register class session live room sweep: %w", err)
	}
	// Buổi live lẻ (không gắn buổi học): mở phòng ở T-15, đóng cứng ở E+15, dọn phòng; tạo live trùng buổi học thì dùng
	// phòng của buổi học. Xem OneOffLivestreamLifecycleService.
	services.Livestream.SetClassSessionRooms(liveRooms)
	services.Livestream.SetSessionEndedBroadcaster(liveRooms.NotifyEnded)                   // socket live_session_ended: lịch của lớp làm mới ngay
	startNow := service.NewClassStartNowService(resources.DB, services.Schedule, liveRooms) // "Dạy ngay": POST /classes/:classId/sessions/start-now
	oneOffLives := service.NewOneOffLivestreamLifecycleService(resources.DB, services.Livestream)
	if err := resources.Queue.Schedule("one_off_livestream_lifecycle_sweep", asynq_queue.EveryInterval(30*time.Second), func(ctx context.Context, _ []byte) error {
		return oneOffLives.Sweep(ctx, time.Now())
	}, "notifications"); err != nil {
		return nil, fmt.Errorf("register one-off livestream lifecycle sweep: %w", err)
	}
	// L6 mục 5: job nền đối chiếu ngân hàng (đơn chờ + đơn vừa hoàn tất), chu kỳ lấy từ config.
	if services.Payment != nil {
		if resources.Redis != nil {
			services.Payment.SetSweepLocker(service.NewRedisSweepLocker(resources.Redis))
		}
		services.Payment.SetSweepInterval(time.Duration(resources.Config.PaymentReconcileIntervalMinutes) * time.Minute) // cùng chu kỳ với lịch ngay dưới: khoá phân tán theo khung chu kỳ
		if err := asynq_queue.RegisterPaymentReconcile(resources.Queue, resources.Config.PaymentReconcileIntervalMinutes, services.Payment.RunReconcileSweep); err != nil {
			log.Printf("Warning: Failed to register payment reconcile job: %v", err)
		}
	}
	// M-05 (audit 260909 vòng 2): bọc SafeGo — goroutine chạy suốt vòng đời app, panic bên
	// trong (vd lỗi kết nối Redis/asynq giữa chừng) trước đây sập cả process.
	utils.SafeGo(func() { _ = resources.Queue.Start() })

	// Inject RabbitMQ vào ParentInvitationService + setup queue + start worker
	if resources.RabbitMQ != nil {
		services.ParentInvitation.SetRabbitMQ(resources.RabbitMQ)
		if err := rabbitmq_queue.SetupInvitationQueues(resources.RabbitMQ); err != nil {
			log.Printf("Warning: Failed to setup invitation queues: %v", err)
		} else {
			invitationWorker := rabbitmq_queue.NewInvitationWorker(resources.RabbitMQ, resources.Config, services.Notification).
				WithEmailStore(repos.ParentInvitation)
			utils.SafeGo(func() {
				if err := invitationWorker.Start(context.Background()); err != nil {
					log.Printf("Warning: Failed to start invitation worker: %v", err)
				}
			})
		}
	}

	// Setup certificate generation queue (RabbitMQ)
	if services.Certificate != nil {
		if err := services.Certificate.SetupCertificateQueues(); err != nil {
			log.Printf("Warning: Failed to setup certificate queues: %v", err)
		}
	}

	// Start video processing worker if available
	if services.VideoProcessing != nil {
		utils.SafeGo(func() {
			if err := services.VideoProcessing.StartWorker(context.Background()); err != nil {
				log.Printf("Warning: Failed to start video processing worker: %v", err)
			}
		})
		utils.SafeGo(func() {
			if err := services.VideoProcessing.StartCleanupScheduler(context.Background()); err != nil {
				log.Printf("Warning: Failed to start video cleanup scheduler: %v", err)
			}
		})
	}

	handlers := InitHandlers(services, repos, resources.MinioWrapper, resources.Config, permChecker)
	// Push thiết bị (FCM) + API token thiết bị; xem push_wiring.go.
	closePush := wirePush(resources.Config, resources.DB, notifier, handlers.Notification)

	// Review PR #69 BLOCKER (QA 260927): fiber.New() KHÔNG có config nghĩa là c.IP() luôn trả
	// TCP peer trực tiếp — sau proxy Next.js, TẤT CẢ người dùng đứng chung 1 peer, nên mọi rate
	// limiter theo IP chia sẻ 1 bucket cho toàn bộ website. Xem BuildFiberConfig (fiber_config.go)
	// để biết chi tiết đầy đủ.
	fiberApp := fiber.New(BuildFiberConfig(resources.Config))

	// H-02 (audit 260909): trước đây không có recover middleware nên bất kỳ panic nào
	// (vd nil pointer dereference ở H-01) đều làm sập kết nối thay vì trả 500 có log.
	// Phải đứng TRƯỚC mọi route khác.
	// Mọi lỗi (kể cả panic đã recover và 404 route) ra cùng dạng {code, message} tiếng Việt, không lộ chuỗi Go/SQL/validator
	// (middleware/error_response_format.go). Đứng ngoài recover để bao được lỗi mà recover trả về.
	fiberApp.Use(middleware.ErrorResponseFormat())
	fiberApp.Use(recover.New(recover.Config{EnableStackTrace: true}))

	// N4 (review vong 2, 260915): default va canh bao "*" gio nam mot noi duy nhat
	// (config.Config.ResolvedAllowedOrigins) — dung chung voi middleware.SameOriginRequired o
	// enrollment_router.go, tranh hai noi troi default lang le khoi nhau.
	allowedOrigins := resources.Config.ResolvedAllowedOrigins()
	fiberApp.Use(cors.New(BuildCORSConfig(allowedOrigins)))
	// Phí sàn: đối tác hết hạn bị chặn mọi API trừ nhóm phí sàn + đăng nhập/hồ sơ (middleware/platform_fee_lock.go).
	// Phải đứng trước mọi route để áp cho cả route đăng ký sau này.
	fiberApp.Use(platformFee.lockMiddleware(resources))

	// Setup WebSocket route with auth middleware
	auth := middleware.AuthMiddleware(resources.Config, resources.Redis)
	fiberApp.Get("/api/ws", auth, socketHandler.HandleWebSocket)

	router.SetupAllRoutes(
		fiberApp,
		resources.Config,
		permChecker,

		// ===== Auth & Role =====
		handlers.Auth,
		handlers.OAuth,
		handlers.Role,
		handlers.SystemRole,
		handlers.UserSystemRole,
		handlers.UserOrganizationRole,
		handlers.Permission,
		handlers.UserAdmin,

		// ===== Organization & Profile =====
		handlers.Organization,
		handlers.Profile,

		// ===== Teacher =====
		handlers.Teacher,
		handlers.TeacherProfile,
		handlers.Approval,

		// ===== Class =====
		handlers.Class,
		handlers.ClassLessonContent,
		handlers.Attendance,

		// ===== Course Management =====
		handlers.Category,
		handlers.Tag,
		handlers.Cart,
		handlers.CourseHandler,
		handlers.Section,
		handlers.Lesson,
		handlers.LessonContent,
		handlers.LessonPreview,
		handlers.Enrollment,

		// ===== Upload & Video =====
		handlers.Upload,
		handlers.VideoUpload,
		handlers.HLS,

		// ===== Livestream Learning Platform =====
		handlers.Livestream,
		handlers.Assignment,
		handlers.Submission,
		handlers.Chat,
		handlers.Whiteboard,
		handlers.Analytics,

		// ===== Order & Payment =====
		handlers.Order,
		handlers.AdminOrder,
		handlers.Voucher,

		// ===== Gamification =====
		handlers.Achievement,
		handlers.Leaderboard,
		handlers.UserStats,
		// ===== Wallet =====
		handlers.Wallet,

		// ===== Parent Invitation =====
		handlers.ParentInvitation,
		// ===== Parent Dashboard =====
		handlers.ParentDashboard,
		// ===== Discussion Forum =====
		handlers.Discussion,
		// ===== Note (Phase 1 §3) =====
		handlers.Note,

		// ===== Notification =====
		handlers.Notification,

		// ===== User Preference =====
		handlers.UserPreference,

		// ===== Schedule (Asynq) =====
		handlers.Schedule,

		// ===== Quiz =====
		handlers.Quiz,

		// ===== Grade =====
		handlers.Grade,

		// ===== Exercise (RabbitMQ) =====
		handlers.Exercise,

		// ===== Review =====
		handlers.Review,

		// ===== Certificate (RabbitMQ) =====
		handlers.Certificate,

		// ===== Report =====
		handlers.Report,

		// ===== Coin =====
		handlers.Coin,

		// ===== Group =====
		handlers.Group,

		// ===== Message =====
		handlers.Message,

		// ===== Contest =====
		handlers.Contest,

		// ===== Personal Event =====
		handlers.PersonalEvent,

		resources.Redis,
		resources.MinioClient,
		resources.Queue,
		// Recorder của middleware.Audit cho mọi route quản trị được ghi nhật ký (plan 261008 phase 8).
		services.AuditLog,
	)

	// Phase 4 rút tiền giảng viên: đăng ký riêng thay vì thêm tham số vào SetupAllRoutes (router
	// dùng chung nhiều lane đang sửa song song). Group "/api" thứ 2 chỉ là tiền tố, không kèm
	// middleware nào nên không ảnh hưởng route đã đăng ký trong SetupAllRoutes.
	router.SetupWithdrawalRoutes(fiberApp.Group("/api"), resources.Config, handlers.Withdrawal, resources.Redis, permChecker, services.AuditLog)
	// QA vòng 2 lane E: liên kết phụ huynh-học sinh do phụ huynh khởi xướng — cùng lý do đăng ký riêng.
	router.SetupParentLinkRoutes(fiberApp.Group("/api"), resources.Config, handlers.ParentLink, resources.Redis)
	// Bạn bè (phase 01 plan 260930): đăng ký riêng, cùng lý do.
	router.SetupFriendRoutes(fiberApp.Group("/api"), resources.Config, handlers.Friendship, resources.Redis)
	// Plan 261008: nhật ký hoạt động quản trị, broadcast thông báo hệ thống, cấu hình hệ thống — cùng lý do đăng ký riêng.
	router.SetupAuditLogRoutes(fiberApp.Group("/api"), resources.Config, handlers.AuditLog, resources.Redis, permChecker)
	router.SetupAdminBroadcastRoutes(fiberApp.Group("/api"), resources.Config, handlers.AdminBroadcast, resources.Redis, permChecker, services.AuditLog)
	router.SetupAdminSettingsRoutes(fiberApp.Group("/api"), resources.Config, handlers.AdminSettings, resources.Redis, permChecker)
	// QA vòng 2 261013 lane BE3 (wishlist, hành động kiểm duyệt, hồ sơ giáo viên công khai) - xem qa2_be3_routes.go.
	registerQA2BE3Routes(fiberApp, resources, repos, services, handlers, permChecker)
	// Discord #9 tài liệu đính kèm bài học - xem lesson_attachment_routes.go.
	registerLessonAttachmentRoutes(fiberApp, resources, services, permChecker)
	registerOrgTimesheetRoutes(fiberApp, resources, repos, services, permChecker)
	// Tệp đính kèm tin nhắn (POST /api/attachments/upload + gắn khi gửi tin) - xem message_attachment_routes.go.
	registerMessageAttachmentRoutes(fiberApp, resources, services)
	// Phí sàn theo kỳ: /platform-fee/*, /admin/platform-fee/* và job kỳ - xem platform_fee_routes.go.
	registerPlatformFeeRoutes(fiberApp, resources, platformFee, permChecker, services.AuditLog)
	// Điểm thưởng học tập (user_points, point_transactions, bảng xếp hạng tuần/tháng) - xem point_awards_wiring.go.
	wirePointAwards(resources, services)
	// PDF chứng chỉ trong bucket private, certificate_url là presigned URL (service/certificate_pdf_service.go).
	if services.Certificate != nil && resources.MinioWrapper != nil {
		services.Certificate.SetPDFStorage(resources.MinioWrapper, resources.Config.MinIOBucketName)
	}
	// Lane BE-AI (contract C2): trợ lý AI qua gRPC ai.AIService - xem ai_routes.go.
	closeAI := registerAIRoutes(fiberApp, resources, services, permChecker)
	// Radar câu hỏi trong chat buổi live (GET /api/livestream/:id/question-radar).
	router.SetupQuestionRadarRoutes(fiberApp.Group("/api"), resources.Config, handler.NewQuestionRadarHandler(services.LiveRadar), resources.Redis)
	// Lane BE-LIVE-GAME (C3): ghi hình live, streak freeze, đổi xu lấy voucher - xem live_game_routes.go.
	// backgroundCtx huỷ khi máy chủ dừng (Run): việc nền như sao bản ghi về MinIO dừng lại và ghi kết quả.
	backgroundCtx, stopBackground := context.WithCancel(context.Background())
	waitBackground := registerLiveGameRoutes(fiberApp, resources, services, permChecker, backgroundCtx)
	// Discord #8 học phí phụ huynh + #6 xin phép vắng - xem parent_tuition_absence_routes.go.
	registerParentTuitionAbsenceRoutes(fiberApp, resources, repos, services, permChecker)
	// Lane BE-TRACK (contract C1) phiên học, focus, báo cáo phụ huynh, heatmap - xem learning_session_routes.go.
	registerLearningSessionRoutes(fiberApp, resources, repos, services, permChecker)
	registerStudyAssistRoutes(fiberApp, resources, repos, services, permChecker)
	// Câu hỏi nhanh trong buổi live: /livestream/:id/polls - xem live_poll_routes.go.
	registerLivePollRoutes(fiberApp, resources, repos, services)
	// Biểu đồ nhịp lớp theo ô 30 giây: /livestream/:id/attention-timeline - xem live_attention_timeline_routes.go.
	registerLiveAttentionTimelineRoutes(fiberApp, resources, services)
	registerOpenDesignRoutes(fiberApp, resources, services, notifier)
	registerPortfolioRoutes(fiberApp, resources)
	// Plan 261130 phase 01: danh bạ giáo viên nhắn được (GET /teachers/me/contacts) - xem teacher_contacts_routes.go.
	registerTeacherContactRoutes(fiberApp, resources, repos, notifier)
	// Thống kê tổng quan của giảng viên: GET /teacher/analytics/overview - xem teacher_analytics_overview_routes.go.
	registerTeacherAnalyticsOverviewRoutes(fiberApp, resources)
	// Quản lý học viên của giảng viên: cảnh báo, chỉ số, hồ sơ học tập, ngưỡng; chuỗi ngày học + nhắc học (3 job nền).
	registerStudentInsightRoutes(fiberApp, resources, repos, notifier, permChecker, services.AuditLog)
	registerClassStartNowRoutes(fiberApp, resources, startNow, permChecker)
	// Chọn lớp khi mua khoá: GET /courses/:course_id/open-classes công khai - xem open_classes_routes.go.
	registerOpenClassesRoutes(fiberApp, resources, services)
	// Tìm bài học/quiz (GET /search/lessons, /search/quizzes) và đánh giá theo giảng viên - xem discovery_routes.go.
	registerDiscoveryRoutes(fiberApp, resources, services, permChecker)
	// Khoá học theo lớp: đăng ký nhận thông báo khai giảng - xem course_intake_routes.go.
	registerCourseIntakeRoutes(fiberApp, resources, services)
	// Quản lý bài tập của giảng viên (việc cần làm, nhắc nộp, chốt điểm, gia hạn...) - xem assignment_manage_routes.go.
	registerAssignmentManageRoutes(fiberApp, resources, services, permChecker, handlers.Assignment)
	// GD0 B0d: chuyển quyền sở hữu tổ chức (OTP gửi người nhận) - xem org_ownership_routes.go.
	registerOrgOwnershipRoutes(fiberApp, resources, repos, services, platformFee)
	// GD1 B1d: chi nhánh, phòng học, lịch tổng của tổ chức - xem org_branch_routes.go.
	registerOrgBranchRoutes(fiberApp, resources, services, permChecker)
	registerOrgWalletRoutes(fiberApp, resources, permChecker)

	return &App{
		Resources: resources,
		Repos:     repos,
		Services:  services,
		Handlers:  handlers,
		Fiber:     fiberApp,
		closeAI:   closeAI,
		closePush: closePush,

		stopBackground: stopBackground,
		waitBackground: waitBackground,
	}, nil
}

func (a *App) Run() error {
	defer func() {
		if a.closeAI != nil {
			a.closeAI()
		}
		if a.closePush != nil {
			a.closePush()
		}
		if err := a.Resources.Close(); err != nil {
			log.Printf("Error closing resources: %v", err)
		}
	}()

	addr := fmt.Sprintf("%s:%s", a.Resources.Config.Host, a.Resources.Config.Port)
	log.Printf("Server starting on %s", addr)

	// Dừng có trật tự khi nhận SIGINT/SIGTERM: huỷ việc nền (lần sao bản ghi đang chạy ghi failed để GV chạy lại thay
	// vì treo "pending"), chờ chúng ghi kết quả, rồi đóng HTTP server.
	sigCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	listenErr := make(chan error, 1)
	go func() { listenErr <- a.Fiber.Listen(addr) }()

	select {
	case err := <-listenErr:
		a.stopBackground()
		if err != nil {
			return fmt.Errorf("server failed to start: %w", err)
		}
		return nil
	case <-sigCtx.Done():
		stopSignals() // tín hiệu thứ hai (Ctrl-C lần nữa) dừng ngay theo mặc định, không phải chờ hết thời gian ân hạn
		log.Printf("Server shutting down")
		a.stopBackground()
		a.waitBackground(shutdownGrace)
		if err := a.Fiber.ShutdownWithTimeout(shutdownGrace); err != nil {
			log.Printf("Error shutting down server: %v", err)
		}
		return nil
	}
}
