package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// notifyOpened: thông báo in-app "phòng đã mở" cho host, giảng viên của lớp và học viên đang học lớp (không gửi phụ
// huynh), chỉ cho người CHƯA có thông báo của phiên này: lượt quét nào thấy phòng live trong khung mở cũng gọi được,
// worker chết giữa chừng thì lượt sau gửi nốt. Id thông báo tất định theo (phiên, người nhận) nên worker song song
// không tạo bản trùng.
func (s *ClassSessionLiveRoomService) notifyOpened(ctx context.Context, session *model.LivestreamSession, now time.Time) error {
	var recipients []uuid.UUID
	err := s.db.WithContext(ctx).Raw(`SELECT DISTINCT u.id FROM users u JOIN (
  SELECT teacher_id AS user_id FROM teacher_classes WHERE class_id = @class
  UNION SELECT student_id FROM student_classes WHERE class_id = @class AND status = 'active'
  UNION SELECT CAST(@host AS uuid)
 ) r ON r.user_id = u.id WHERE u.deleted_at IS NULL AND u.is_active
  AND NOT EXISTS (SELECT 1 FROM notifications n WHERE n.user_id = u.id AND n.reference_id = @live
   AND n.notification_type = @type)`,
		map[string]interface{}{"class": session.ClassID, "host": session.HostID, "live": session.ID,
			"type": model.NotificationTypeLiveRoomOpened}).Scan(&recipients).Error
	if err != nil {
		return fmt.Errorf("read live room recipients: %w", err)
	}
	title := "Phòng học đã mở"
	content := fmt.Sprintf("%s đã mở phòng. Bấm để vào lớp.", session.Title)
	if session.ScheduledAt != nil {
		content = fmt.Sprintf("%s (%s) đã mở phòng. Bấm để vào lớp.", session.Title, session.ScheduledAt.In(sessionDayZone).Format("15:04 · 02/01"))
	}
	refType, refID := "livestream", session.ID
	for _, userID := range recipients {
		notice := model.Notification{ID: uuid.NewSHA1(uuid.NameSpaceOID, []byte("live-room-opened:"+session.ID.String()+":"+userID.String())),
			CreatedAt: now.UTC(), UserID: userID, Title: title, Content: content, NotificationType: model.NotificationTypeLiveRoomOpened,
			ReferenceType: &refType, ReferenceID: &refID}
		result := s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&notice)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 1 && s.notifier != nil {
			s.notifier.NotifyNewNotification(userID, notice.ID, title, content, notice.NotificationType, notice.ReferenceType, notice.ReferenceID)
		}
	}
	return nil
}
