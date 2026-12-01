package service

import (
	"log"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// Áp dụng cài đặt thông báo (notification_settings) khi gửi. Hệ thống chưa có kênh đẩy ra thiết bị (FCM/APNs) hay
// email cho các loại này: thông báo đến người dùng qua hai đường là bản ghi trong hộp thông báo (in-app) và sự kiện
// WebSocket "notification" phát ngay lúc tạo (client dùng để hiện banner/toast). Các cột push_* vì vậy điều khiển sự
// kiện đẩy tức thời đó: tắt thì KHÔNG phát realtime, nhưng bản ghi vẫn được lưu để người dùng không mất thông tin
// (ví dụ thông báo khoá học bị gỡ). Riêng push_promotions còn chặn hẳn ở bước chọn người nhận broadcast (đồng ý
// nhận quảng cáo, xem BroadcastAudienceRepository). Các cột email_* chưa có nơi gửi email tương ứng nên chưa có tác dụng.
//
// Loại không có trong bảng dưới (system, payment_*, friend_*, group_added, parent_*, absence_*, child_*,
// lesson_reminder, event_reminder...) là thông báo tài khoản/bảo mật/giao dịch hoặc nhắc lịch (có cài đặt riêng ở
// reminder_settings): luôn được đẩy, không cài đặt nào tắt được.
var notificationPushSetting = map[string]func(*model.NotificationSettings) bool{
	"course_update":      func(s *model.NotificationSettings) bool { return s.PushCourseUpdates },
	"new_lesson":         func(s *model.NotificationSettings) bool { return s.PushCourseUpdates },
	"quiz_reminder":      func(s *model.NotificationSettings) bool { return s.PushQuizReminders },
	"promotion":          func(s *model.NotificationSettings) bool { return s.PushPromotions },
	"achievement":        func(s *model.NotificationSettings) bool { return s.PushAchievements },
	"certificate_earned": func(s *model.NotificationSettings) bool { return s.PushAchievements },
	"point_earned":       func(s *model.NotificationSettings) bool { return s.PushAchievements },
	"streak":             func(s *model.NotificationSettings) bool { return s.PushStreakReminders },
}

// pushMutedUsers trả tập user (trong userIDs) đã tắt đẩy realtime cho notificationType. Người chưa lưu cài đặt dùng
// giá trị mặc định (defaultNotificationSettings). Đọc cài đặt lỗi thì không chặn ai: mất một lần lọc tốt hơn mất
// thông báo.
func (s *NotificationService) pushMutedUsers(userIDs []uuid.UUID, notificationType string) map[uuid.UUID]bool {
	allowed, ok := notificationPushSetting[notificationType]
	if !ok || len(userIDs) == 0 {
		return nil
	}
	rows, err := s.repo.GetSettingsByUserIDs(userIDs)
	if err != nil {
		log.Printf("[notification] không đọc được cài đặt thông báo, vẫn đẩy realtime loại %s: %v", notificationType, err)
		return nil
	}
	saved := make(map[uuid.UUID]*model.NotificationSettings, len(rows))
	for i := range rows {
		saved[rows[i].UserID] = &rows[i]
	}
	muted := map[uuid.UUID]bool{}
	for _, uid := range userIDs {
		settings := saved[uid]
		if settings == nil {
			settings = defaultNotificationSettings(uid)
		}
		if !allowed(settings) {
			muted[uid] = true
		}
	}
	return muted
}
