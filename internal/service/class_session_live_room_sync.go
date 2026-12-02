package service

import (
	"context"
	"log"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	asynq_queue "study.com/v1/internal/queue/asynq"
)

// SyncSession giữ phòng live đã gắn khớp với buổi sau khi ngày/giờ/trạng thái của buổi đổi (không gửi thông báo nào):
//   - buổi huỷ: đóng phòng (EndAsSystem: dừng ghi hình, xoá phòng LiveKit, dọn Redis), phòng vẫn gắn với buổi;
//   - buổi dời mà giờ mới vẫn trong khung mở [bắt đầu - 15 phút, kết thúc): phòng dời theo giờ mới;
//   - dời ra ngoài khung (xa hơn T-15, hoặc đã qua giờ kết thúc): đóng phòng cũ và bỏ gắn, lượt quét tạo phòng mới lúc
//     T-15 của giờ mới;
//   - phòng đã đóng (kết thúc/huỷ) mà buổi vừa được mở lại sau huỷ, hoặc thật sự dời giờ, và chưa hết giờ: bỏ gắn để
//     lượt quét tạo phòng mới. Buổi chốt completed (hay sửa trạng thái khác) giữ phòng đã đóng để còn trỏ tới bản ghi.
//
// Bỏ gắn có điều kiện (đúng phòng cũ) nên không đè phòng mà lượt quét vừa gắn.
func (s *ClassSessionLiveRoomService) SyncSession(ctx context.Context, saved *model.ClassSession, now time.Time, reactivated bool) error {
	// Đọc lại hàng: struct của người gọi có thể đọc trước khi lượt quét gắn phòng.
	var cs model.ClassSession
	if err := s.db.WithContext(ctx).Take(&cs, "id = ?", saved.ID).Error; err != nil {
		return err
	}
	if cs.LivestreamSessionID == nil {
		return nil
	}
	live, err := s.live.repo.GetByID(ctx, *cs.LivestreamSessionID)
	if err != nil || live == nil {
		return err
	}
	closed := live.Status == model.LivestreamStatusEnded || live.Status == model.LivestreamStatusCancelled
	if cs.Status == model.SessionCancelled {
		if closed {
			return nil
		}
		return s.live.EndAsSystem(ctx, live.ID)
	}
	start, err := cs.StartTime.On(cs.Date, sessionDayZone)
	if err != nil {
		return err
	}
	end, err := cs.EndTime.On(cs.Date, sessionDayZone)
	if err != nil {
		return err
	}
	moved := live.ScheduledAt == nil || !live.ScheduledAt.Equal(start) || live.ScheduledEndAt == nil || !live.ScheduledEndAt.Equal(end)
	if closed {
		if cs.Status != model.SessionCompleted && (reactivated || moved) && now.Before(end) {
			return s.detach(ctx, &cs, live.ID)
		}
		return nil
	}
	if !moved {
		return nil
	}
	if now.Before(start.Add(-asynq_queue.AutoOpenRoomBefore)) || !now.Before(end) {
		if err := s.live.EndAsSystem(ctx, live.ID); err != nil {
			return err
		}
		return s.detach(ctx, &cs, live.ID)
	}
	return s.setRoomTimes(ctx, s.db.WithContext(ctx), live.ID, start, end)
}

// setRoomTimes ghi ĐÚNG hai cột giờ của phiên (không Save cả hàng: không hoàn tác start/end mà worker khác vừa ghi).
func (s *ClassSessionLiveRoomService) setRoomTimes(_ context.Context, db *gorm.DB, liveID uuid.UUID, start, end time.Time) error {
	return db.Model(&model.LivestreamSession{}).Where("id = ?", liveID).
		Updates(map[string]interface{}{"scheduled_at": start, "scheduled_end_at": end}).Error
}

func (s *ClassSessionLiveRoomService) detach(ctx context.Context, cs *model.ClassSession, liveID uuid.UUID) error {
	res := s.db.WithContext(ctx).Model(&model.ClassSession{}).
		Where("id = ? AND livestream_session_id = ?", cs.ID, liveID).Update("livestream_session_id", nil)
	if res.Error == nil && res.RowsAffected == 1 {
		cs.LivestreamSessionID = nil
		log.Printf("[LIVE-ROOM] buổi %s dời/mở lại: bỏ gắn phòng %v, lượt quét sẽ tạo phòng theo giờ mới", cs.ID, liveID)
	}
	return res.Error
}
