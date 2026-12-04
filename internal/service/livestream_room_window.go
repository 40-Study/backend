package service

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// Khung phòng của buổi có lịch (xem model.LivestreamSession.RoomWindow): [T - 15 phút, E + 15 phút).
var (
	errRoomNotOpenYet = fmt.Errorf("%w: chưa tới giờ mở phòng (15 phút trước giờ bắt đầu)", ErrLivestreamStateConflict)
	errRoomClosed     = fmt.Errorf("%w: buổi học đã quá giờ kết thúc, phòng đã đóng", ErrLivestreamStateConflict)
)

// checkRoomWindow: buổi có lịch chỉ bắt đầu được trong khung phòng; buổi không có lịch (mở tay) không bị giới hạn.
func checkRoomWindow(session *model.LivestreamSession, now time.Time) error {
	openAt, closeAt, ok := session.RoomWindow()
	if !ok {
		return nil
	}
	if now.Before(openAt) {
		return errRoomNotOpenYet
	}
	if !now.Before(closeAt) {
		return errRoomClosed
	}
	return nil
}

// classSessionRoomBinder: phần của job phòng buổi học mà LivestreamService cần — biết phiên nào đã gắn buổi học (do job
// buổi học quản vòng đời) và gắn phiên tạo tay vào buổi học khi tạo (một buổi, một phòng).
type classSessionRoomBinder interface {
	IsAttached(ctx context.Context, liveID uuid.UUID) (bool, error)
	AttachOnCreate(ctx context.Context, classID uuid.UUID, classSessionID *uuid.UUID, fresh *model.LivestreamSession) (*model.LivestreamSession, bool, error)
	// CompleteEndedEarly chốt completed buổi học gắn với phiên live vừa được giảng viên kết thúc tay và cắt giờ kết thúc về lúc
	// thực sự kết thúc (xem ClassSessionLiveRoomService.CompleteEndedEarly).
	CompleteEndedEarly(ctx context.Context, liveID uuid.UUID) error
}

// SetClassSessionRooms nối job phòng buổi học (app.go). nil (test) = mọi phiên coi như buổi lẻ, không gắn buổi học khi tạo.
func (s *LivestreamService) SetClassSessionRooms(b classSessionRoomBinder) {
	s.classRooms = b
}

// attachedToClassSession: phiên có gắn buổi học không. Không đọc được thì coi như buổi lẻ (chặt hơn: đóng đúng E + 15).
func (s *LivestreamService) attachedToClassSession(ctx context.Context, id uuid.UUID) bool {
	if s.classRooms == nil {
		return false
	}
	attached, err := s.classRooms.IsAttached(ctx, id)
	if err != nil {
		log.Printf("[LIVE] không đọc được buổi học gắn với phiên %s: %v", id, err)
		return false
	}
	return attached
}

const oneOffMinJoinTTL = 30 * time.Second

// oneOffJoinTTL: với buổi lẻ có lịch, từ chối vào sau mốc đóng phòng (kể cả khi job chạy trễ) và trả thời hạn token đúng
// tới mốc đó, để token cũ không kết nối (và không tạo lại phòng) sau khi buổi đóng. 0 = thời hạn mặc định.
func (s *LivestreamService) oneOffJoinTTL(ctx context.Context, session *model.LivestreamSession, now time.Time) (time.Duration, error) {
	_, closeAt, ok := session.RoomWindow()
	if !ok || s.attachedToClassSession(ctx, session.ID) {
		return 0, nil
	}
	// Còn dưới oneOffMinJoinTTL tới lúc đóng thì coi như đã đóng: token hạn vài giây (JWT tính theo giây) hết hạn ngay khi
	// kết nối và người dùng nhận lỗi xác thực LiveKit khó hiểu thay vì "buổi học đã kết thúc".
	if closeAt.Sub(now) < oneOffMinJoinTTL {
		return 0, joinConflict(JoinCodeSessionEnded, "Buổi học đã kết thúc.", "session has ended")
	}
	return closeAt.Sub(now), nil
}

// bindToClassSession: xem classSessionRoomBinder.AttachOnCreate. Không nối job buổi học (test) thì class_session_id bị
// bỏ qua và phiên tạo như buổi lẻ.
func (s *LivestreamService) bindToClassSession(ctx context.Context, classID uuid.UUID, rawClassSessionID string, fresh *model.LivestreamSession) (*model.LivestreamSession, bool, error) {
	if s.classRooms == nil {
		return nil, false, nil
	}
	var classSessionID *uuid.UUID
	if rawClassSessionID != "" {
		id, err := uuid.Parse(rawClassSessionID)
		if err != nil {
			return nil, false, fmt.Errorf("%w: class_session_id không hợp lệ", ErrLivestreamInvalidInput)
		}
		classSessionID = &id
	}
	return s.classRooms.AttachOnCreate(ctx, classID, classSessionID, fresh)
}
