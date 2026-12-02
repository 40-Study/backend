package service

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// notifyOpened: thông báo in-app "phòng đã mở" cho host, giảng viên của lớp và học viên đang học lớp. Id thông báo
// tất định theo (phiên, người nhận) nên lượt quét sau / worker song song không tạo bản trùng.
func (s *ClassSessionLiveRoomService) notifyOpened(ctx context.Context, session *model.LivestreamSession, now time.Time) error {
	var recipients []uuid.UUID
	err := s.db.WithContext(ctx).Raw(`SELECT DISTINCT u.id FROM users u JOIN (
  SELECT teacher_id AS user_id FROM teacher_classes WHERE class_id = @class
  UNION SELECT student_id FROM student_classes WHERE class_id = @class AND status = 'active'
  UNION SELECT CAST(@host AS uuid)
 ) r ON r.user_id = u.id WHERE u.deleted_at IS NULL AND u.is_active`,
		map[string]interface{}{"class": session.ClassID, "host": session.HostID}).Scan(&recipients).Error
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

// closeDue đóng phòng của các buổi đã quá giờ kết thúc 15 phút mà phòng còn scheduled/live (kể cả buổi đã huỷ sau khi
// phòng được tạo, hoặc lớp đã xoá), rồi chốt buổi completed nếu chưa huỷ/chốt.
func (s *ClassSessionLiveRoomService) closeDue(ctx context.Context, now time.Time) error {
	var rows []struct {
		ID                  uuid.UUID
		LivestreamSessionID uuid.UUID
	}
	err := s.db.WithContext(ctx).Raw(`SELECT cs.id, cs.livestream_session_id FROM class_sessions cs
  JOIN livestream_sessions l ON l.id = cs.livestream_session_id AND l.deleted_at IS NULL
  WHERE cs.deleted_at IS NULL AND l.status IN ('scheduled','live') AND `+vnClassSessionAt("end_time")+` <= ?`,
		now.Add(-classSessionRoomCloseAfter)).Scan(&rows).Error
	if err != nil {
		return fmt.Errorf("read class sessions to close: %w", err)
	}
	for _, row := range rows {
		if err := s.live.EndAsSystem(ctx, row.LivestreamSessionID); err != nil {
			log.Printf("[LIVE-ROOM] đóng phòng %s của buổi %s thất bại, thử lại lượt sau: %v", row.LivestreamSessionID, row.ID, err)
			continue
		}
		if err := s.db.WithContext(ctx).Model(&model.ClassSession{}).
			Where("id = ? AND status IN ?", row.ID, []model.ClassSessionStatus{model.SessionScheduled, model.SessionInProgress}).
			Update("status", model.SessionCompleted).Error; err != nil {
			log.Printf("[LIVE-ROOM] chốt buổi %s completed thất bại: %v", row.ID, err)
		}
	}
	return nil
}
