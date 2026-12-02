package app

import (
	"context"
	"log"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	asynq_queue "study.com/v1/internal/queue/asynq"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// platformFeeModule — phí sàn theo kỳ (Discord "Chưa có phí sàn theo kỳ"): mức phí, đăng ký, hoá đơn QR, job kỳ,
// khoá đối tác hết hạn. Dựng sớm (trước khi đăng ký task nền và route) vì job mở phòng live và middleware khoá cần nó.
type platformFeeModule struct {
	repo    *repository.PlatformFeeRepository
	Lock    *service.PlatformFeeLock
	Service *service.PlatformFeeService
}

// newPlatformFeeModule dựng module và nối PartnerGate vào các service học tập để chặn học viên của đối tác hết hạn:
// xem bài (bài học, nội dung bài, quiz), nộp/chạy bài tập lớp, vào phòng live; ẩn khoá khỏi trang chi tiết công khai.
func newPlatformFeeModule(res *Resources, services *Services) *platformFeeModule {
	repo := repository.NewPlatformFeeRepository(res.DB)
	lock := service.NewPlatformFeeLock(repo)
	svc := service.NewPlatformFeeService(repo, lock, coinTransactionServiceOrNil(services.TransactionService), services.Notification)
	if services.LessonContent != nil {
		services.LessonContent.SetPartnerGate(lock)
	}
	if services.Lesson != nil {
		services.Lesson.SetPartnerGate(lock)
	}
	if services.Quiz != nil {
		services.Quiz.SetPartnerGate(lock)
	}
	if services.Submission != nil {
		services.Submission.SetPartnerGate(lock)
	}
	if services.Livestream != nil {
		services.Livestream.SetPartnerGate(lock)
	}
	if services.ClassLessonContent != nil {
		services.ClassLessonContent.SetPartnerGate(lock)
	}
	if services.CourseService != nil {
		services.CourseService.SetPartnerGate(lock)
	}
	service.SetCourseSalesPartnerGate(lock)
	return &platformFeeModule{repo: repo, Lock: lock, Service: svc}
}

// LivestreamLocked: lớp của phiên live thuộc đối tác đang hết hạn phí sàn (job tự mở phòng bỏ qua phiên này).
func (m *platformFeeModule) LivestreamLocked(ctx context.Context, sessionID uuid.UUID) bool {
	if m == nil {
		return false
	}
	classID, err := m.repo.LivestreamClass(ctx, sessionID)
	if err != nil || classID == nil {
		return false
	}
	return m.Lock.ClassLocked(ctx, *classID)
}

// platformFeeLockMiddleware chặn API của giảng viên / chủ trung tâm hết hạn phí sàn (gắn ở cấp app, trước mọi route).
func (m *platformFeeModule) lockMiddleware(res *Resources) fiber.Handler {
	return middleware.PlatformFeeLock(res.Config, m.Lock)
}

// registerPlatformFeeRoutes: API phí sàn + job kỳ (mỗi giờ: tạo hoá đơn trước hạn, nhắc hạn 30/7/1 ngày, ghi khoá) +
// job đối chiếu ngân hàng (mỗi 5 phút) để hoá đơn đã chuyển khoản được ghi nhận và mở khoá dù đối tác không bấm kiểm tra.
func registerPlatformFeeRoutes(fiberApp *fiber.App, res *Resources, m *platformFeeModule, permChecker *middleware.PermissionChecker, auditRec middleware.AuditRecorder) {
	router.SetupPlatformFeeRoutes(fiberApp.Group("/api"), res.Config, handler.NewPlatformFeeHandler(m.Service), res.Redis, permChecker, auditRec)
	if res.Queue == nil {
		return
	}
	if err := res.Queue.Schedule("platform_fee_period", asynq_queue.EveryInterval(time.Hour), func(ctx context.Context, _ []byte) error {
		return m.Service.RunPeriodJobNow(ctx)
	}, "low"); err != nil {
		log.Printf("Warning: register platform fee period job: %v", err)
	}
	if err := res.Queue.Schedule("platform_fee_reconcile", asynq_queue.EveryInterval(5*time.Minute), func(ctx context.Context, _ []byte) error {
		if r := m.Service.ReconcilePendingInvoices(ctx, time.Now()); r.Paid+r.Expired+r.Errors > 0 {
			log.Printf("[PLATFORM-FEE-SWEEP] kiểm %d hoá đơn, ghi nhận %d, huỷ quá hạn %d, lỗi %d (ngân hàng lỗi %d)",
				r.Checked, r.Paid, r.Expired, r.Errors, r.BankErrors)
		}
		return nil
	}, "low"); err != nil {
		log.Printf("Warning: register platform fee reconcile job: %v", err)
	}
}
