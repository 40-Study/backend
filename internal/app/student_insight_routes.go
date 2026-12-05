package app

import (
	"context"
	"log"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	asynq_queue "study.com/v1/internal/queue/asynq"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
	"study.com/v1/internal/socket"
)

// registerStudentInsightRoutes: quản lý học viên của giảng viên + nhắc học kiểu Duolingo. Ba job nền:
//   - student_alert_daily_sweep (06:00 VN): tính cảnh báo cho mọi lớp active;
//   - student_alert_recent_sessions (mỗi 10 phút): tính lại lớp có buổi vừa kết thúc / vừa sửa điểm danh;
//   - learning_inactivity_reminders (mỗi giờ, chỉ gửi từ 18:00 VN): nhắc học viên + báo phụ huynh ngày thứ 7.
//
// Mỗi job có khoá Redis theo khung lịch, chống trùng bằng DB và asynq.Timeout rõ ràng, chạy được trên nhiều instance.
// Quét hằng ngày retry tối đa 3 lần (khoá chạy được nhả khi lỗi); hai job còn lại không retry vì chu kỳ sau tự bắt kịp.
func registerStudentInsightRoutes(fiberApp *fiber.App, res *Resources, repos *Repositories, notifier *socket.Notifier,
	permChecker *middleware.PermissionChecker, auditRec middleware.AuditRecorder) {
	var authz service.ClassAuthorizer
	if permChecker != nil {
		authz = permChecker
	}
	svc := service.NewStudentInsightService(res.DB, repos.Class, repos.Course, authz, notifier)
	if res.Redis != nil {
		svc.SetSweepLocker(service.NewRedisSweepLocker(res.Redis))
	}
	router.SetupStudentInsightRoutes(fiberApp.Group("/api"), res.Config, handler.NewStudentInsightHandler(svc), res.Redis)
	// Học viên của tổ chức (danh bạ, hồ sơ, cảnh báo): dùng lại svc với phạm vi tổ chức - xem service/org_student_*.go.
	orgSvc := service.NewOrgStudentService(svc)
	insightHandler := handler.NewStudentInsightHandler(svc)
	router.SetupOrgStudentRoutes(fiberApp.Group("/api"), res.Config, handler.NewOrgStudentHandler(orgSvc), insightHandler, res.Redis, permChecker)
	router.SetupOrgStudentAlertRoutes(fiberApp.Group("/api"), res.Config, insightHandler, res.Redis, permChecker, auditRec)
	if res.Queue == nil {
		// Không có Asynq: tính lại toàn tổ chức chạy đồng bộ theo lô (RecomputeOrgAlerts).
		return
	}
	// Tính lại cảnh báo toàn tổ chức: task Asynq duy nhất theo tổ chức (POST .../student-alerts/recompute trả 202).
	svc.SetOrgAlertRecomputeEnqueuer(asynq_queue.RegisterStudentAlertRecomputeOrg(res.Queue, service.StudentAlertOrgRecomputeTimeout, service.StudentAlertOrgRecomputeUniqueTTL,
		service.ErrOrgAlertRecomputeQueued, func(ctx context.Context, orgID uuid.UUID) error {
			r, err := svc.RunOrgAlertRecompute(ctx, orgID)
			log.Printf("[STUDENT-ALERT] tính lại tổ chức %s: %+v", orgID, r)
			return err
		}))
	jobs := []struct {
		name string
		freq asynq_queue.Frequency
		run  func(ctx context.Context) error
		opts []asynq.Option
	}{
		{"student_alert_daily_sweep", asynq_queue.Cron(service.StudentAlertDailyCron), func(ctx context.Context) error {
			r, err := svc.RunAlertSweep(ctx, time.Now())
			log.Printf("[STUDENT-ALERT] quét hằng ngày: %+v", r)
			return err
		}, []asynq.Option{asynq.Timeout(service.StudentAlertDailyTimeout), asynq.MaxRetry(3)}},
		{"student_alert_recent_sessions", asynq_queue.EveryInterval(service.StudentAlertRecentInterval), func(ctx context.Context) error {
			_, err := svc.RunRecentSessionAlerts(ctx, time.Now())
			return err
		}, []asynq.Option{asynq.Timeout(service.StudentAlertRecentTimeout), asynq.MaxRetry(0)}},
		{"learning_inactivity_reminders", asynq_queue.EveryInterval(service.InactivityReminderEvery), func(ctx context.Context) error {
			r, err := svc.RunInactivityReminders(ctx, time.Now())
			if !r.Skipped {
				log.Printf("[INACTIVITY] nhắc học: %+v", r)
			}
			return err
		}, []asynq.Option{asynq.Timeout(service.InactivityReminderTimeout), asynq.MaxRetry(0)}},
	}
	for _, j := range jobs {
		run := j.run
		if err := res.Queue.Schedule(j.name, j.freq, func(ctx context.Context, _ []byte) error { return run(ctx) }, "low", j.opts...); err != nil {
			log.Printf("Warning: register %s: %v", j.name, err)
		}
	}
}
