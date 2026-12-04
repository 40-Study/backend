package service

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

const (
	// classSessionRoomCloseAfter: phòng của buổi học theo lịch tự đóng sau giờ kết thúc bao lâu.
	classSessionRoomCloseAfter = 15 * time.Minute
	// Host còn trong phòng lúc tới giờ đóng: hoãn đóng từng bước 5 phút, tối đa tới hết giờ + 60 phút rồi đóng hẳn.
	classSessionRoomCloseDeferStep = 5 * time.Minute
	classSessionRoomCloseHardCap   = 60 * time.Minute
)

// closeDue đóng phòng của các buổi đã quá giờ kết thúc 15 phút mà phòng còn scheduled/live (kể cả buổi đã huỷ sau khi
// phòng được tạo, hoặc lớp đã xoá). Host còn kết nối thì hoãn (deferClose). Buổi chỉ chốt completed khi phòng đã
// thật sự mở (live); phòng chưa từng mở được (LiveKit lỗi suốt buổi) thì chỉ đóng phòng, buổi giữ như buổi không phòng.
func (s *ClassSessionLiveRoomService) closeDue(ctx context.Context, now time.Time) error {
	var rows []struct {
		ID                  uuid.UUID
		LivestreamSessionID uuid.UUID
		EndsAt              time.Time
	}
	err := s.db.WithContext(ctx).Raw(`SELECT cs.id, cs.livestream_session_id, `+vnClassSessionAt("end_time")+` AS ends_at
  FROM class_sessions cs JOIN livestream_sessions l ON l.id = cs.livestream_session_id AND l.deleted_at IS NULL
  WHERE cs.deleted_at IS NULL AND l.status IN ('scheduled','live') AND `+vnClassSessionAt("end_time")+` <= ?`,
		now.Add(-classSessionRoomCloseAfter)).Scan(&rows).Error
	if err != nil {
		return fmt.Errorf("read class sessions to close: %w", err)
	}
	for _, row := range rows {
		callCtx, cancel := context.WithTimeout(ctx, liveRoomCallTimeout)
		s.closeOne(callCtx, row.ID, row.LivestreamSessionID, row.EndsAt, now)
		cancel()
	}
	return nil
}

func (s *ClassSessionLiveRoomService) closeOne(ctx context.Context, classSessionID, liveID uuid.UUID, endsAt, now time.Time) {
	live, err := s.live.repo.GetByID(ctx, liveID)
	if err != nil || live == nil {
		return
	}
	wasLive := live.Status == model.LivestreamStatusLive
	if wasLive && s.deferClose(ctx, live, endsAt, now) {
		return
	}
	if err := s.live.EndAsSystem(ctx, liveID); err != nil {
		log.Printf("[LIVE-ROOM] đóng phòng %s của buổi %s thất bại, thử lại lượt sau: %v", liveID, classSessionID, err)
		return
	}
	if !wasLive {
		return
	}
	if err := s.CompleteForLive(ctx, liveID); err != nil {
		log.Printf("[LIVE-ROOM] chốt buổi %s completed thất bại: %v", classSessionID, err)
	}
}

// CompleteForLive chốt completed buổi học đang gắn với phiên live `liveID`: chỉ buổi còn scheduled/in_progress (buổi đã huỷ hay
// đã xong giữ nguyên), nên gọi lại an toàn. Dùng cho job đóng phòng và cho giảng viên kết thúc buổi bằng tay.
func (s *ClassSessionLiveRoomService) CompleteForLive(ctx context.Context, liveID uuid.UUID) error {
	return s.db.WithContext(ctx).Model(&model.ClassSession{}).
		Where("livestream_session_id = ? AND status IN ?", liveID, []model.ClassSessionStatus{model.SessionScheduled, model.SessionInProgress}).
		Update("status", model.SessionCompleted).Error
}

// deferClose: true khi chưa đóng phòng ở lượt này. Trước hết tôn trọng hạn hoãn đã ghi (Redis); hết hạn thì hỏi LiveKit
// host còn trong phòng không, còn thì hoãn thêm 5 phút (không quá hết giờ + 60 phút). Quá mốc 60 phút: đóng hẳn.
// LiveKit lỗi khi hỏi: coi như host đã rời (đóng theo giờ, không treo phòng).
func (s *ClassSessionLiveRoomService) deferClose(ctx context.Context, live *model.LivestreamSession, endsAt, now time.Time) bool {
	hardCap := endsAt.Add(classSessionRoomCloseHardCap)
	if !now.Before(hardCap) {
		return false
	}
	key := "livestream:" + live.ID.String() + ":close_deferred_until"
	if s.live.redis != nil {
		if v, err := s.live.redis.Get(ctx, key).Int64(); err == nil && now.Unix() < v {
			return true
		}
	}
	participants, err := s.live.livekitSvc.ListParticipants(ctx, live.RoomName)
	if err != nil {
		return false
	}
	for _, p := range participants {
		if p.Identity != live.HostID.String() {
			continue
		}
		until := now.Add(classSessionRoomCloseDeferStep)
		if until.After(hardCap) {
			until = hardCap
		}
		if s.live.redis != nil {
			s.live.redis.Set(ctx, key, strconv.FormatInt(until.Unix(), 10), 2*classSessionRoomCloseHardCap)
		}
		log.Printf("[LIVE-ROOM] host còn trong phòng %s, hoãn đóng tới %s", live.ID, until.In(sessionDayZone).Format("15:04"))
		return true
	}
	return false
}
