package app

import (
	"context"
	"log"
	"time"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	asynq_queue "study.com/v1/internal/queue/asynq"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerLearningSessionRoutes (lane BE-TRACK, contract C1): phiên học + focus rule-based, báo cáo phụ huynh, heatmap tua lại,
// thống kê theo câu hỏi, và nối thông báo phụ huynh child_absent/child_late/child_achievement vào điểm danh + huy hiệu.
// Tự dựng repo/service/handler ở đây (cùng lý do registerLessonAttachmentRoutes) để không sửa Repositories/Services/Handlers.
func registerLearningSessionRoutes(fiberApp *fiber.App, res *Resources, repos *Repositories, services *Services, permChecker *middleware.PermissionChecker) {
	learningRepo := repository.NewLearningSessionRepository(res.DB)
	// Giới hạn thời gian thực của played_ranges lấy lúc tạo phiên học làm mốc bắt đầu phát (service/played_ranges_credit.go).
	if services.Enrollment != nil {
		services.Enrollment.SetPlaybackStartSource(learningRepo)
	}
	svc := service.NewLearningSessionService(learningRepo, repos.Lesson, repos.Enrollment,
		repos.Course, services.Enrollment, services.ParentChild)
	quizStats := service.NewQuizQuestionStatsService(services.Quiz, repository.NewQuizQuestionStatsRepository(res.DB))
	router.SetupLearningSessionRoutes(fiberApp.Group("/api"), res.Config, handler.NewLearningSessionHandler(svc, permChecker),
		handler.NewQuizQuestionStatsHandler(quizStats, permChecker), res.Redis)

	parentNotice := newParentActivityNotifier(res, services)
	// Cảnh báo phụ huynh khi con mất tập trung lúc học video (child_distracted, service/learning_focus_alert.go).
	svc.SetFocusAlertNotifier(parentNotice)
	services.Schedule.WithParentNotifier(parentNotice)
	// Huỷ buổi / buổi bù: báo in-app cho giảng viên và học viên của lớp.
	services.Schedule.WithSessionNotifier(services.Notification)
	services.Achievement.WithParentNotifier(parentNotice)
	// Chốt điểm (finalize-grades, PUT /grades/:id is_final): báo học viên + phụ huynh được xem điểm.
	services.Grade.WithGradeNotifier(service.NewGradePublishNotifier(services.Notification, parentNotice))

	// UC-G8: đánh giá hiệu suất buổi học bằng AI sau từng video hoặc buổi học trực tuyến + gửi thông báo phụ huynh.
	evalSvc := service.NewSessionEvaluationService(res.DB, res.Config, res.Redis, learningRepo, svc, services.Livestream, services.ParentChild, parentNotice)
	svc.SetOnSessionEnded(evalSvc.TriggerVideoSessionAsync)
	if services.Livestream != nil {
		services.Livestream.SetOnSessionEnded(evalSvc.TriggerLiveSessionAsync)
	}
	router.SetupSessionEvaluationRoutes(fiberApp.Group("/api"), res.Config, handler.NewSessionEvaluationHandler(evalSvc, permChecker), res.Redis)
	if services.MCPActions != nil {
		services.MCPActions.Evaluations = evalSvc
	}
	if res.Queue != nil {
		// Tạo bù phiếu cho phiên bị lỡ hook (backend khởi động lại giữa chừng) — xem SessionEvaluationService.SweepMissing.
		if err := res.Queue.Schedule("session_evaluation_sweep", asynq_queue.EveryInterval(5*time.Minute), func(ctx context.Context, _ []byte) error {
			_, _, err := evalSvc.SweepMissing(ctx)
			return err
		}, "low"); err != nil {
			log.Printf("Warning: register session evaluation sweep job: %v", err)
		}
	}

	if res.Queue != nil {
		// Cảnh báo phụ huynh giữa buổi live: mỗi khối 15 phút học sinh kém tập trung thì báo (child_distracted, tối đa 3
		// lần mỗi buổi; service/live_focus_parent_alert.go). Chạy mỗi phút để bắt kịp mốc khối của từng buổi.
		liveFocus := service.NewLiveFocusParentAlertService(res.DB, parentNotice)
		if err := res.Queue.Schedule("live_focus_parent_alert", asynq_queue.EveryInterval(time.Minute), func(ctx context.Context, _ []byte) error {
			_, err := liveFocus.Sweep(ctx)
			return err
		}, "low"); err != nil {
			log.Printf("Warning: register live focus parent alert job: %v", err)
		}
	}

	// Dọn sự kiện thô cũ (fix/learning-sessions-hardening): 03:00 hằng ngày, queue "low" như job đối chiếu thanh toán —
	// giờ ít người học nên không tranh khoá với lô sự kiện đang ghi. Lỗi đăng ký chỉ log: thiếu job thì bảng lớn dần,
	// không phải lý do chặn khởi động API.
	if res.Queue != nil {
		days := res.Config.LearningEventRetentionDays
		if err := res.Queue.Schedule("learning_event_retention", asynq_queue.DailyAt(3, 0), func(ctx context.Context, _ []byte) error {
			return svc.RunEventRetention(ctx, days)
		}, "low"); err != nil {
			log.Printf("Warning: register learning event retention job: %v", err)
		}
	}
}

// newParentActivityNotifier: notifier không giữ trạng thái nên mỗi nơi nối (điểm danh, huy hiệu, mốc chuỗi ở
// live_game_routes.go) dựng được một bản mà không phải truyền qua Services.
func newParentActivityNotifier(res *Resources, services *Services) *service.ParentActivityNotifier {
	return service.NewParentActivityNotifier(repository.NewParentStudentRepository(res.DB), repository.NewUserRepository(res.DB),
		services.Notification).WithAttendanceNoticeStore(repository.NewNotificationRepository(res.DB))
}
