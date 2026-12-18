package database

// Kiểm lại báo cáo "CHECK chk_notifications_notification_type thiếu loại cho kết quả đơn xin nghỉ, bài nộp mới, rút
// tiền": INSERT thật vào Postgres (schema tạm qua Migrate, gồm RunPostMigrations) MỌI loại thông báo mà code đang gửi.
// Danh sách dưới lấy từ mọi chỗ dựng dto.CreateNotificationDTO / model.Notification (kể cả loại truyền qua biến:
// broadcast, phí sàn, kết bạn, xin phép vắng, thông báo phụ huynh) và seed demo. Code hiện KHÔNG gửi thông báo nào
// cho kết quả đơn xin nghỉ của giảng viên, bài nộp mới hay rút tiền, nên CHECK không thiếu loại nào đang dùng.

import (
	"testing"

	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

var notificationTypesEmittedByCode = map[string]string{
	"achievement":     "contest_reward_service.go, seed",
	"course_update":   "class_selection_assign.go, course_intake_service.go, course_review_service.go, report_moderation_service.go",
	"lesson_reminder": "lesson_reminder_service.go, schedule_session_cancel_shift.go",
	"payment_success": "payment_completion_notifier.go, platform_fee_payment.go",
	"system":          "platform_fee_*.go, broadcast_service.go (mặc định)",
	"promotion":       "broadcast_service.go",
	model.NotificationTypeAbsenceRequestCreated:        "absence_request_support.go",
	model.NotificationTypeAbsenceRequestApproved:       "absence_request_support.go",
	model.NotificationTypeAbsenceRequestRejected:       "absence_request_support.go",
	model.NotificationTypeChildAbsenceRequested:        "absence_request_support.go",
	model.NotificationTypeChildAbsent:                  "parent_activity_notifier.go",
	model.NotificationTypeChildLate:                    "parent_activity_notifier.go",
	model.NotificationTypeChildAchievement:             "parent_activity_notifier.go",
	model.NotificationTypeChildSessionEvaluated:        "parent_activity_notifier.go",
	model.NotificationTypeSessionEvaluated:             "parent_activity_notifier.go",
	model.NotificationTypeEventReminder:                "queue/asynq/tasks.go",
	model.NotificationTypeGroupAdded:                   "group_service.go",
	model.NotificationTypeLiveRoomOpened:               "class_session_live_room_notify.go",
	model.NotificationTypeParentInvitationSent:         "queue/rabbitmq/invitation_worker.go",
	model.NotificationTypeParentInvitationAccepted:     "queue/rabbitmq/invitation_worker.go",
	model.NotificationTypeParentInvitationRejected:     "queue/rabbitmq/invitation_worker.go",
	model.NotificationTypeFriendRequest:                "friendship_service.go",
	model.NotificationTypeFriendAccepted:               "friendship_service.go",
	"certificate_earned":                               "seed",
	"new_lesson":                                       "seed",
	"payment_failed":                                   "seed",
	"point_earned":                                     "seed",
	"quiz_reminder":                                    "seed",
	"streak":                                           "seed, learning_inactivity_reminder.go",
	model.NotificationTypeSessionSubstituteChanged:     "teacher_leave_review_notify_students.go",
	model.NotificationTypeChildSubstituteChanged:       "teacher_leave_review_notify_students.go",
	model.NotificationTypeChildInactive:                "learning_inactivity_reminder.go",
	model.NotificationTypeChildDistracted:              "learning_focus_alert.go",
	model.NotificationTypeAssignmentReminder:           "assignment_manage_actions.go",
	model.NotificationTypeAssignmentDeadlineChanged:    "assignment_manage_actions.go",
	model.NotificationTypeAssignmentExtensionDecided:   "assignment_manage_extension.go",
	model.NotificationTypeChildAssignmentOverdue:       "assignment_manage_extension.go",
	model.NotificationTypeGradePublished:               "grade_publish_notifier.go",
	model.NotificationTypeChildGradePublished:          "grade_publish_notifier.go",
	model.NotificationTypeAssignmentPublished:          "assignment_manage_publish_notify.go",
	model.NotificationTypeAssignmentExtensionRequested: "assignment_manage_extension.go",
	model.NotificationTypeOrgMemberAdded:               "user_organization_role_notify.go",
}

func TestNotificationCheck_ChapNhanMoiLoaiCodeDangGui_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate) // Migrate chạy cả RunPostMigrations (đồng bộ CHECK theo SSOT)
	if err := db.Exec(`INSERT INTO users (id, email, password_hash, user_name) VALUES
		('00000000-0000-0000-0000-0000000000b1', 'notif-check@t.test', 'x', 'notif-check')`).Error; err != nil {
		t.Fatal(err)
	}
	for typ, source := range notificationTypesEmittedByCode {
		if err := db.Exec(`INSERT INTO notifications (user_id, title, content, notification_type)
			VALUES ('00000000-0000-0000-0000-0000000000b1', 't', 'c', ?)`, typ).Error; err != nil {
			t.Errorf("loại %q (gửi từ %s) bị CHECK từ chối: %v", typ, source, err)
		}
	}
	// Đối chứng: CHECK thật sự chặn loại ngoài danh sách (test không pass vì thiếu constraint).
	if err := db.Exec(`INSERT INTO notifications (user_id, title, content, notification_type)
		VALUES ('00000000-0000-0000-0000-0000000000b1', 't', 'c', 'withdrawal_completed')`).Error; err == nil {
		t.Fatal("CHECK không chặn loại ngoài model.NotificationTypes")
	}
}
