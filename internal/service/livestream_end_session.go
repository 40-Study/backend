package service

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// LiveTopicSessionEnded: topic data channel của LiveKit báo "buổi học đã kết thúc"; web rời phòng và làm mới lịch khi nhận.
const LiveTopicSessionEnded = "session_ended"

// SocketEventLiveSessionEnded: sự kiện socket theo người dùng báo buổi live vừa kết thúc, để trang lịch của học sinh làm mới
// ngay (không đợi staleTime) và bỏ nút "Vào phòng".
const SocketEventLiveSessionEnded = "live_session_ended"

// endConflict: 409 có mã phân biệt buổi đã kết thúc / đã huỷ / chưa bắt đầu (web chỉ coi "đã kết thúc" là xong), mà
// errors.Is vẫn thấy ErrLivestreamStateConflict cho nơi gọi cũ.
type endConflict struct{ *apperr.KnownError }

func (e endConflict) Unwrap() error        { return e.KnownError }
func (e endConflict) Is(target error) bool { return target == ErrLivestreamStateConflict }

// checkEndable: phiên đang live kết thúc được; phiên chưa live (vd "Dạy ngay" mà phòng chưa mở được) kết thúc được khi còn trong
// khung phòng của buổi, để giáo viên không bị kẹt với một buổi không đóng được. Phiên đã kết thúc/huỷ hoặc chưa tới giờ: 409 kèm mã.
func checkEndable(session *model.LivestreamSession, now time.Time) error {
	switch session.Status {
	case model.LivestreamStatusLive:
		return nil
	case model.LivestreamStatusEnded:
		return endConflict{joinConflict(JoinCodeSessionEnded, "Buổi học đã kết thúc.", "session has ended")}
	case model.LivestreamStatusCancelled:
		return endConflict{joinConflict(JoinCodeSessionCancelled, "Buổi học đã bị huỷ.", "session was cancelled")}
	}
	if openAt, closeAt, ok := session.RoomWindow(); ok && !now.Before(openAt) && now.Before(closeAt) {
		return nil
	}
	return endConflict{joinConflict(JoinCodeSessionNotLive, "Buổi học chưa bắt đầu.", "session is not live")}
}

// sessionEndedPacket: gói data channel báo kết thúc buổi.
type sessionEndedPacket struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
	Timestamp int64  `json:"timestamp"`
}

// sendSessionEndedToRoom phát gói session_ended vào phòng LiveKit của phiên. Lỗi chỉ ghi log: việc đưa học sinh ra khỏi phòng do
// DeleteRoom đảm nhận và được kiểm lỗi riêng.
func (s *LivestreamService) sendSessionEndedToRoom(ctx context.Context, session *model.LivestreamSession) {
	payload, err := json.Marshal(sessionEndedPacket{Type: LiveTopicSessionEnded, SessionID: session.ID.String(), Timestamp: time.Now().UnixMilli()})
	if err != nil {
		return
	}
	if err := s.livekitSvc.SendData(ctx, session.RoomName, dto.SendDataDTO{Data: string(payload), Topic: LiveTopicSessionEnded}); err != nil &&
		!isLivekitRoomNotFound(err) && !errors.Is(err, ErrLivekitNotConfigured) {
		log.Printf("[LIVE] báo session_ended vào phòng %s thất bại: %v", session.RoomName, err)
	}
}

// SetSessionEndedBroadcaster đăng ký hàm báo (socket) cho người trong lớp khi một buổi live kết thúc; nil (test) = không báo.
func (s *LivestreamService) SetSessionEndedBroadcaster(fn func(ctx context.Context, session *model.LivestreamSession)) {
	s.sessionEndedBroadcast = fn
}

func (s *LivestreamService) broadcastSessionEnded(ctx context.Context, session *model.LivestreamSession) {
	if s.sessionEndedBroadcast != nil {
		s.sessionEndedBroadcast(ctx, session)
	}
}
