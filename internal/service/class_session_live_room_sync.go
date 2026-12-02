package service

import (
	"context"
	"log"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	asynq_queue "study.com/v1/internal/queue/asynq"
)

// SyncSession giữ phòng live đã gắn khớp với buổi sau khi buổi bị sửa hoặc huỷ (không gửi thông báo nào):
//   - buổi huỷ: phòng chuyển cancelled (đang mở thì xoá phòng LiveKit, dừng ghi hình), vẫn gắn với buổi;
//   - buổi dời giờ mà giờ mới vẫn trong khung mở [bắt đầu - 15 phút, kết thúc): phòng dời theo giờ mới;
//   - dời ra ngoài khung (xa hơn T-15, hoặc đã qua giờ kết thúc): huỷ phòng cũ và bỏ gắn, lượt quét tạo phòng mới lúc
//     T-15 của giờ mới;
//   - buổi mở lại sau khi huỷ mà phòng đã cancelled: bỏ gắn để lượt quét tạo phòng mới.
//
// Phòng đã kết thúc giữ nguyên. Bỏ gắn có điều kiện (đúng phòng cũ) nên không đè phòng mà lượt quét vừa gắn.
func (s *ClassSessionLiveRoomService) SyncSession(ctx context.Context, cs *model.ClassSession, now time.Time) error {
	if cs.LivestreamSessionID == nil {
		return nil
	}
	live, err := s.live.repo.GetByID(ctx, *cs.LivestreamSessionID)
	if err != nil || live == nil || live.Status == model.LivestreamStatusEnded {
		return err
	}
	if cs.Status == model.SessionCancelled {
		return s.live.closeAsSystem(ctx, live.ID, model.LivestreamStatusCancelled)
	}
	if live.Status == model.LivestreamStatusCancelled {
		return s.detach(ctx, cs, live.ID)
	}
	start, err := cs.StartTime.On(cs.Date, sessionDayZone)
	if err != nil {
		return err
	}
	end, err := cs.EndTime.On(cs.Date, sessionDayZone)
	if err != nil {
		return err
	}
	if live.ScheduledAt != nil && live.ScheduledAt.Equal(start) && live.ScheduledEndAt != nil && live.ScheduledEndAt.Equal(end) {
		return nil
	}
	if now.Before(start.Add(-asynq_queue.AutoOpenRoomBefore)) || !now.Before(end) {
		if err := s.live.closeAsSystem(ctx, live.ID, model.LivestreamStatusCancelled); err != nil {
			return err
		}
		return s.detach(ctx, cs, live.ID)
	}
	live.ScheduledAt, live.ScheduledEndAt = &start, &end
	return s.live.repo.Update(ctx, live)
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
