package service

import (
	"context"
	"log"
	"time"

	"study.com/v1/internal/model"
)

// SetLiveRoomSync gắn hàm đồng bộ phòng live của buổi (ClassSessionLiveRoomService.SyncSession) sau khi buổi được
// sửa ngày/giờ hoặc huỷ. Không gắn (test, môi trường không có job phòng live) thì bỏ qua.
func (s *ScheduleService) SetLiveRoomSync(sync func(ctx context.Context, session *model.ClassSession, now time.Time) error) {
	s.liveRoomSync = sync
}

// syncLiveRoom: gọi sau khi đã lưu buổi. Lỗi chỉ ghi log: thao tác của giảng viên đã thành công, phòng lệch giờ là
// phụ và lượt quét sau vẫn đóng phòng theo giờ cũ.
func (s *ScheduleService) syncLiveRoom(ctx context.Context, session *model.ClassSession) {
	if s.liveRoomSync == nil || session.LivestreamSessionID == nil {
		return
	}
	if err := s.liveRoomSync(ctx, session, time.Now()); err != nil {
		log.Printf("[LIVE-ROOM] đồng bộ phòng của buổi %s sau khi sửa/huỷ thất bại: %v", session.ID, err)
	}
}
