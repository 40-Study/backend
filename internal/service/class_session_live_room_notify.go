package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// notifyOpened: thông báo in-app "phòng đã mở" cho host, giảng viên của lớp và học viên đang học lớp (không gửi phụ
// huynh), chỉ cho người CHƯA có dấu đã báo (live_room_opened_receipts) của phiên này: lượt quét nào thấy phòng live
// trong khung mở cũng gọi được, worker chết giữa chừng thì lượt sau gửi nốt, người dùng xoá thông báo thì không gửi lại.
func (s *ClassSessionLiveRoomService) notifyOpened(ctx context.Context, session *model.LivestreamSession, now time.Time) error {
	var recipients []uuid.UUID
	err := s.db.WithContext(ctx).Raw(`SELECT DISTINCT u.id FROM users u JOIN (
  SELECT teacher_id AS user_id FROM teacher_classes WHERE class_id = @class
  UNION SELECT student_id FROM student_classes WHERE class_id = @class AND status = 'active'
  UNION SELECT CAST(@host AS uuid)
 ) r ON r.user_id = u.id WHERE u.deleted_at IS NULL AND u.is_active
  AND NOT EXISTS (SELECT 1 FROM live_room_opened_receipts r WHERE r.user_id = u.id AND r.livestream_session_id = @live)`,
		map[string]interface{}{"class": session.ClassID, "host": session.HostID, "live": session.ID}).Scan(&recipients).Error
	if err != nil {
		return fmt.Errorf("read live room recipients: %w", err)
	}
	title := "Phòng học đã mở"
	content := fmt.Sprintf("%s đã mở phòng. Bấm để vào lớp.", session.Title)
	if session.ScheduledAt != nil {
		content = fmt.Sprintf("%s (%s) đã mở phòng. Bấm để vào lớp.", session.Title, session.ScheduledAt.In(sessionDayZone).Format("15:04 · 02/01"))
	}
	for _, userID := range recipients {
		if err := s.notifyOne(ctx, session.ID, userID, title, content, now); err != nil {
			return err
		}
	}
	return nil
}

// notifyOne ghi dấu đã báo và thông báo trong MỘT giao dịch: dấu có khoá chính (phiên, người) nên worker song song chỉ
// một bên ghi được và gửi; thông báo có id tất định nên thử lại sau lỗi giữa chừng không tạo bản trùng.
func (s *ClassSessionLiveRoomService) notifyOne(ctx context.Context, liveID, userID uuid.UUID, title, content string, now time.Time) error {
	refType, refID := "livestream", liveID
	notice := model.Notification{ID: uuid.NewSHA1(uuid.NameSpaceOID, []byte("live-room-opened:"+liveID.String()+":"+userID.String())),
		CreatedAt: now.UTC(), UserID: userID, Title: title, Content: content, NotificationType: model.NotificationTypeLiveRoomOpened,
		ReferenceType: &refType, ReferenceID: &refID}
	sent := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.LiveRoomOpenedReceipt{LivestreamSessionID: liveID, UserID: userID})
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		res = tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&notice)
		sent = res.RowsAffected == 1
		return res.Error
	})
	if err == nil && sent && s.notifier != nil {
		s.notifier.NotifyNewNotification(userID, notice.ID, title, content, notice.NotificationType, notice.ReferenceType, notice.ReferenceID)
	}
	return err
}
