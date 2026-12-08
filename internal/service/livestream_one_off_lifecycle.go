package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// OneOffLivestreamLifecycleService: vòng đời tự động của buổi live LẺ có lịch (tạo qua POST /livestream, KHÔNG gắn buổi
// học — buổi gắn buổi học do ClassSessionLiveRoomService quản). Quét theo DB mỗi 30 giây, chạy được trên nhiều instance:
//   - đóng trước: buổi scheduled/live đã tới E + 15 phút (phiên mở tay không lịch: started_at + 4 giờ) -> "ended" (cập nhật có điều kiện, chỉ một worker thắng), dừng
//     ghi hình, xoá phòng LiveKit (ngắt mọi người). Đóng cứng, không hoãn khi host còn trong phòng;
//   - dọn phòng: buổi đã kết thúc/huỷ/xoá mà phòng chưa xoá được (LiveKit lỗi) thì thử lại độc lập, và trong khung giờ
//     còn lại xoá tiếp phòng mỗi lượt (token cũ còn hạn có thể tạo lại phòng trống khi LiveKit bật auto_create);
//   - mở sau: buổi scheduled trong [T - 15 phút, E + 15 phút) -> mở đúng một phòng (room_name cố định, StartSession có
//     điều kiện). LiveKit lỗi thì lượt sau thử lại, chỉ trong khung giờ.
//
// Mọi mốc tính lại từ lịch đang lưu ở mỗi lượt (dời lịch là theo ngay).
type OneOffLivestreamLifecycleService struct {
	db   *gorm.DB
	live *LivestreamService
}

func NewOneOffLivestreamLifecycleService(db *gorm.DB, live *LivestreamService) *OneOffLivestreamLifecycleService {
	return &OneOffLivestreamLifecycleService{db: db, live: live}
}

// oneOffLivestreamSQL: phiên không gắn buổi học còn hiệu lực (alias l).
const oneOffLivestreamSQL = "NOT EXISTS (SELECT 1 FROM class_sessions cs WHERE cs.livestream_session_id = l.id AND cs.deleted_at IS NULL)"

// OneOffUnscheduledMaxDuration: phiên mở tay KHÔNG có scheduled_at mà đang live thì tự
// đóng sau chừng này kể từ started_at — trước đây phiên như vậy "Đang phát" mãi khi giảng viên quên bấm kết thúc.
const OneOffUnscheduledMaxDuration = 4 * time.Hour

// oneOffCloseAtSQL: mốc đóng của phiên lẻ (alias l). Có scheduled_at: COALESCE(scheduled_end_at, scheduled_at + 1 giờ) + 15
// phút — cùng điều kiện với model.LivestreamSession.RoomWindow nên Go (Start/Join) và SQL không lệch. Không có scheduled_at
// (kể cả chỉ có scheduled_end_at): started_at + OneOffUnscheduledMaxDuration; chưa từng bắt đầu thì NULL, không tự đóng.
var oneOffCloseAtSQL = fmt.Sprintf(`(CASE WHEN l.scheduled_at IS NOT NULL
   THEN COALESCE(l.scheduled_end_at, l.scheduled_at + interval '%d seconds') + interval '%d seconds'
   ELSE l.started_at + interval '%d seconds' END)`,
	int(model.LivestreamDefaultDuration.Seconds()), int(model.LivestreamRoomCloseAfter.Seconds()), int(OneOffUnscheduledMaxDuration.Seconds()))

// oneOffSweepBatch: trần số buổi mỗi bước của một lượt (tồn đọng lớn được xử lý dần qua các lượt sau).
const oneOffSweepBatch = 200

// oneOffCleanupLookback: chỉ dọn phòng của buổi kết thúc/huỷ trong khoảng này (phòng LiveKit rỗng tự hết sau đó).
const oneOffCleanupLookback = 24 * time.Hour

func (s *OneOffLivestreamLifecycleService) Sweep(ctx context.Context, now time.Time) error {
	if err := s.closeDue(ctx, now); err != nil {
		return err
	}
	if err := s.cleanupRooms(ctx, now); err != nil {
		return err
	}
	return s.openDue(ctx, now)
}

func (s *OneOffLivestreamLifecycleService) closeDue(ctx context.Context, now time.Time) error {
	var ids []uuid.UUID
	err := s.db.WithContext(ctx).Raw(`SELECT l.id FROM livestream_sessions l
  WHERE l.deleted_at IS NULL AND l.status IN ('scheduled','live')
   AND `+oneOffCloseAtSQL+` <= ? AND `+oneOffLivestreamSQL+`
  ORDER BY `+oneOffCloseAtSQL+`, l.id LIMIT ?`, now, oneOffSweepBatch).Scan(&ids).Error
	if err != nil {
		return fmt.Errorf("read one-off livestreams to close: %w", err)
	}
	for _, id := range ids {
		callCtx, cancel := context.WithTimeout(ctx, liveRoomCallTimeout)
		s.closeOne(callCtx, id, now)
		cancel()
	}
	return nil
}

// closeOne: chốt "ended" bằng UPDATE có điều kiện (kiểm lại trạng thái, lịch và việc chưa gắn buổi học ngay trong câu
// lệnh), rồi dọn phòng. Chỉ worker đổi được hàng mới dọn; dọn lỗi thì bước cleanupRooms thử lại.
func (s *OneOffLivestreamLifecycleService) closeOne(ctx context.Context, id uuid.UUID, now time.Time) {
	session, err := s.live.repo.GetByID(ctx, id)
	if err != nil || session == nil {
		return
	}
	res := s.db.WithContext(ctx).Exec(`UPDATE livestream_sessions l SET status = 'ended', ended_at = ?, updated_at = ?
  WHERE l.id = ? AND l.deleted_at IS NULL AND l.status IN ('scheduled','live')
   AND `+oneOffCloseAtSQL+` <= ? AND `+oneOffLivestreamSQL, now, now, id, now)
	if res.Error != nil {
		log.Printf("[LIVE-ONEOFF] đóng buổi %s thất bại, thử lại lượt sau: %v", id, res.Error)
		return
	}
	if res.RowsAffected == 0 {
		return
	}
	if s.live.stopRecording != nil {
		if err := s.live.stopRecording(ctx, id); err != nil && !errors.Is(err, ErrNoOpenRecording) && !errors.Is(err, ErrRecordingUnavailable) {
			log.Printf("[LIVE-ONEOFF] dừng ghi hình buổi %s thất bại: %v", id, err)
		}
	}
	s.live.closeSessionPolls(ctx, id)
	s.deleteRoom(ctx, id, session.RoomName, now)
	if s.live.redis != nil {
		s.live.redis.Del(ctx, livestreamJoinedKey(id))
	}
	if session.Status == model.LivestreamStatusLive && s.live.onSessionEnded != nil {
		s.live.onSessionEnded(id)
	}
}

// cleanupRooms: phòng của buổi lẻ đã kết thúc/huỷ/xoá chưa xoá được thì xoá lại; trong khung giờ còn lại của buổi thì xoá
// mỗi lượt (đuổi phòng trống mà token cũ có thể đã tạo lại).
func (s *OneOffLivestreamLifecycleService) cleanupRooms(ctx context.Context, now time.Time) error {
	var rows []struct {
		ID       uuid.UUID
		RoomName string
	}
	err := s.db.WithContext(ctx).Raw(`SELECT l.id, l.room_name FROM livestream_sessions l
  WHERE (l.deleted_at IS NOT NULL OR l.status IN ('ended','cancelled'))
   AND COALESCE(l.deleted_at, l.ended_at, l.updated_at) > ?
   AND (l.room_closed_at IS NULL OR (l.scheduled_at IS NOT NULL AND `+model.LivestreamCloseAtSQL+` > ?))
   AND `+oneOffLivestreamSQL+`
  ORDER BY l.id LIMIT ?`, now.Add(-oneOffCleanupLookback), now, oneOffSweepBatch).Scan(&rows).Error
	if err != nil {
		return fmt.Errorf("read one-off livestream rooms to clean: %w", err)
	}
	for _, r := range rows {
		callCtx, cancel := context.WithTimeout(ctx, liveRoomCallTimeout)
		s.deleteRoom(callCtx, r.ID, r.RoomName, now)
		cancel()
	}
	return nil
}

// deleteRoom xoá phòng LiveKit (ngắt mọi người còn trong phòng); phòng không còn cũng là xong. Thành công thì ghi
// room_closed_at, lỗi thì để lượt sau thử lại.
func (s *OneOffLivestreamLifecycleService) deleteRoom(ctx context.Context, id uuid.UUID, roomName string, now time.Time) {
	if err := s.live.livekitSvc.DeleteRoom(ctx, roomName); err != nil && !isLivekitRoomNotFound(err) {
		log.Printf("[LIVE-ONEOFF] xoá phòng %s của buổi %s thất bại, thử lại lượt sau: %v", roomName, id, err)
		return
	}
	if err := s.db.WithContext(ctx).Exec(`UPDATE livestream_sessions SET room_closed_at = ? WHERE id = ?`, now, id).Error; err != nil {
		log.Printf("[LIVE-ONEOFF] ghi room_closed_at của buổi %s thất bại: %v", id, err)
	}
}

// isLivekitRoomNotFound: LiveKit trả twirp not_found khi phòng không (còn) tồn tại.
func isLivekitRoomNotFound(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "not_found") || strings.Contains(msg, "does not exist")
}

func (s *OneOffLivestreamLifecycleService) openDue(ctx context.Context, now time.Time) error {
	var ids []uuid.UUID
	err := s.db.WithContext(ctx).Raw(`SELECT l.id FROM livestream_sessions l
  WHERE l.deleted_at IS NULL AND l.status = 'scheduled' AND l.scheduled_at IS NOT NULL
   AND l.scheduled_at - ?::interval <= ? AND `+model.LivestreamCloseAtSQL+` > ? AND `+oneOffLivestreamSQL+`
  ORDER BY l.scheduled_at, l.id LIMIT ?`, fmt.Sprintf("%d seconds", int(model.LivestreamRoomOpenBefore.Seconds())), now, now, oneOffSweepBatch).Scan(&ids).Error
	if err != nil {
		return fmt.Errorf("read one-off livestreams to open: %w", err)
	}
	for _, id := range ids {
		callCtx, cancel := context.WithTimeout(ctx, liveRoomCallTimeout)
		if _, err := s.live.startAsSystemAt(callCtx, id, now); err != nil && !errors.Is(err, ErrLivestreamStateConflict) {
			log.Printf("[LIVE-ONEOFF] mở phòng buổi %s thất bại, thử lại lượt sau: %v", id, err)
		}
		cancel()
	}
	return nil
}
