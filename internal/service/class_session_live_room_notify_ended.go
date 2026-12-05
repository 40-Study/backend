package service

import (
	"context"
	"log"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// SocketEventLiveSessionEnded: sự kiện socket theo người dùng báo buổi live vừa kết thúc, để trang lịch làm mới ngay (không đợi
// staleTime) và bỏ nút "Vào phòng". Gói session_ended của LiveKit chỉ tới người đang ở trong phòng.
const SocketEventLiveSessionEnded = "live_session_ended"

// NotifyEnded báo qua socket cho host, giảng viên và học viên đang học lớp của phiên rằng buổi live đã kết thúc. Không ghi
// thông báo vào hộp thư (đây chỉ là tín hiệu làm mới); lỗi chỉ ghi log.
func (s *ClassSessionLiveRoomService) NotifyEnded(ctx context.Context, session *model.LivestreamSession) {
	if s.notifier == nil || session == nil {
		return
	}
	recipients, err := s.liveSessionEndedRecipients(ctx, session)
	if err != nil {
		log.Printf("[LIVE-ROOM] đọc người nhận tín hiệu kết thúc buổi %s thất bại: %v", session.ID, err)
		return
	}
	payload := map[string]any{"session_id": session.ID.String(), "class_id": session.ClassID.String()}
	for _, userID := range recipients {
		s.notifier.SendToUser(userID, SocketEventLiveSessionEnded, payload)
	}
}

// liveSessionEndedRecipients: giảng viên của lớp, học viên đang học (status active) và host của phiên; chỉ tài khoản còn hoạt động.
func (s *ClassSessionLiveRoomService) liveSessionEndedRecipients(ctx context.Context, session *model.LivestreamSession) ([]uuid.UUID, error) {
	var recipients []uuid.UUID
	err := s.db.WithContext(ctx).Raw(`SELECT DISTINCT u.id FROM users u JOIN (
  SELECT teacher_id AS user_id FROM teacher_classes WHERE class_id = @class
  UNION SELECT student_id FROM student_classes WHERE class_id = @class AND status = 'active'
  UNION SELECT CAST(@host AS uuid)
 ) r ON r.user_id = u.id WHERE u.deleted_at IS NULL AND u.is_active`,
		map[string]interface{}{"class": session.ClassID, "host": session.HostID}).Scan(&recipients).Error
	return recipients, err
}
