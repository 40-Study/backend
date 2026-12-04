package app

import (
	"context"
	"log"
	"time"

	"github.com/gofiber/fiber/v2"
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
// Mỗi job có khoá Redis theo khung lịch và chống trùng bằng DB, chạy được trên nhiều instance.
func registerStudentInsightRoutes(fiberApp *fiber.App, res *Resources, repos *Repositories, notifier *socket.Notifier,
	permChecker *middleware.PermissionChecker) {
	var authz service.ClassAuthorizer
	if permChecker != nil {
		authz = permChecker
	}
	svc := service.NewStudentInsightService(res.DB, repos.Class, repos.Course, authz, notifier)
	if res.Redis != nil {
		svc.SetSweepLocker(service.NewRedisSweepLocker(res.Redis))
	}
	router.SetupStudentInsightRoutes(fiberApp.Group("/api"), res.Config, handler.NewStudentInsightHandler(svc), res.Redis)
	if res.Queue == nil {
		return
	}
	jobs := []struct {
		name string
		freq asynq_queue.Frequency
		run  func(ctx context.Context) error
	}{
		{"student_alert_daily_sweep", asynq_queue.Cron(service.StudentAlertDailyCron), func(ctx context.Context) error {
			r, err := svc.RunAlertSweep(ctx, time.Now())
			log.Printf("[STUDENT-ALERT] quét hằng ngày: %+v", r)
			return err
		}},
		{"student_alert_recent_sessions", asynq_queue.EveryInterval(service.StudentAlertRecentInterval), func(ctx context.Context) error {
			_, err := svc.RunRecentSessionAlerts(ctx, time.Now())
			return err
		}},
		{"learning_inactivity_reminders", asynq_queue.EveryInterval(service.InactivityReminderEvery), func(ctx context.Context) error {
			r, err := svc.RunInactivityReminders(ctx, time.Now())
			if !r.Skipped {
				log.Printf("[INACTIVITY] nhắc học: %+v", r)
			}
			return err
		}},
	}
	for _, j := range jobs {
		run := j.run
		if err := res.Queue.Schedule(j.name, j.freq, func(ctx context.Context, _ []byte) error { return run(ctx) }, "low"); err != nil {
			log.Printf("Warning: register %s: %v", j.name, err)
		}
	}
}
