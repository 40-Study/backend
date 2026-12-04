package service

// org_room_assign.go (GD1 B1d): gắn phòng học của tổ chức vào lớp (classes.room_id, phòng mặc định) và buổi học
// (class_sessions.room_id, phòng riêng). Luật:
//   - chỉ lớp có organization_id; phòng phải chưa xoá, thuộc ĐÚNG tổ chức của lớp, phòng và chi nhánh của nó đang hoạt động
//     (sai bất kỳ điều nào: 400 ERR_ROOM_INVALID, không nói rõ điều nào để không dò được phòng của tổ chức khác);
//   - phòng hiệu lực của buổi = phòng riêng, không có thì phòng của lớp. Tạo/sửa buổi (đổi ngày/giờ/phòng, mở lại buổi đã
//     huỷ) mà phòng hiệu lực đang có buổi chưa huỷ khác trùng giờ: 409 ERR_ROOM_BUSY (kèm conflict_session_id). Đổi phòng
//     của lớp: xét các buổi chưa huỷ từ hôm nay của lớp không có phòng riêng. Trùng giảng viên giữ nguyên luật cũ
//     (ErrSessionOverlap, 409).
//   - Sinh buổi hàng loạt / từ lịch lặp / xác nhận lịch KHÔNG kiểm trùng phòng (buổi dùng phòng của lớp); lịch tổng của tổ
//     chức gắn cờ trùng phòng cho các buổi đó.
//   - Kiểm trùng phòng chạy ngoài khoá tạo buổi của lớp (khoá theo lớp, không theo phòng): hai lớp cùng đặt một phòng đồng
//     thời vẫn có thể cùng lọt; lịch tổng hiện cờ trùng.

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

const (
	ErrRoomInvalidCode      = "ERR_ROOM_INVALID"
	ErrRoomOrgClassOnlyCode = "ERR_ROOM_ORG_CLASS_ONLY"
	ErrRoomBusyCode         = "ERR_ROOM_BUSY"
)

var (
	ErrRoomInvalid      = &apperr.KnownError{Status: http.StatusBadRequest, Code: ErrRoomInvalidCode, Message: "Phòng học không hợp lệ: không tồn tại, không thuộc tổ chức của lớp hoặc đang ngưng hoạt động"}
	ErrRoomOrgClassOnly = &apperr.KnownError{Status: http.StatusBadRequest, Code: ErrRoomOrgClassOnlyCode, Message: "Chỉ lớp của tổ chức mới gắn được phòng học"}
	ErrRoomBusy         = &apperr.KnownError{Status: http.StatusConflict, Code: ErrRoomBusyCode, Message: "Phòng học đã có buổi khác trùng giờ"}
)

// OrgRoomLookup: phần OrgBranchRepository mà lớp / lịch cần để gắn phòng.
type OrgRoomLookup interface {
	FindRoomForAssign(ctx context.Context, id uuid.UUID) (*repository.RoomAssignable, error)
	FirstRoomConflict(ctx context.Context, roomID uuid.UUID, date time.Time, start, end model.TimeOfDay, excludeID *uuid.UUID) (uuid.UUID, error)
	FirstClassRoomConflict(ctx context.Context, classID, roomID uuid.UUID, today string) (uuid.UUID, error)
}

// validateRoomForOrg: roomID gắn được vào lớp của tổ chức orgID (nil = lớp cá nhân).
func validateRoomForOrg(ctx context.Context, rooms OrgRoomLookup, orgID *uuid.UUID, roomID uuid.UUID) error {
	if orgID == nil || *orgID == uuid.Nil {
		return ErrRoomOrgClassOnly
	}
	if rooms == nil || roomID == uuid.Nil {
		return ErrRoomInvalid
	}
	r, err := rooms.FindRoomForAssign(ctx, roomID)
	if err != nil {
		return err
	}
	if r == nil || r.OrganizationID != *orgID || r.RoomStatus != model.OrgBranchStatusActive ||
		r.BranchDeleted || r.BranchStatus != model.OrgBranchStatusActive {
		return ErrRoomInvalid
	}
	return nil
}

func roomBusy(roomID, conflictID uuid.UUID) error {
	return ErrRoomBusy.WithFields(map[string]any{"room_id": roomID, "conflict_session_id": conflictID})
}

// ensureRoomFree: phòng hiệu lực roomID (nil = buổi không có phòng: không kiểm) trống trong [start, end) ngày date.
func ensureRoomFree(ctx context.Context, rooms OrgRoomLookup, roomID *uuid.UUID, date time.Time, start, end model.TimeOfDay, excludeID *uuid.UUID) error {
	if rooms == nil || roomID == nil || end <= start {
		return nil
	}
	other, err := rooms.FirstRoomConflict(ctx, *roomID, date, start, end, excludeID)
	if err != nil {
		return err
	}
	if other != uuid.Nil {
		return roomBusy(*roomID, other)
	}
	return nil
}

// effectiveRoom: phòng riêng của buổi, không có thì phòng của lớp.
func effectiveRoom(sessionRoom *uuid.UUID, class *model.Class) *uuid.UUID {
	if sessionRoom != nil {
		return sessionRoom
	}
	if class != nil {
		return class.RoomID
	}
	return nil
}

// WithRooms gắn kho phòng học (GD1 B1d). Nil: lớp không gắn được phòng (room_id -> 400 ERR_ROOM_INVALID).
func (s *ClassService) WithRooms(rooms OrgRoomLookup) *ClassService {
	s.rooms = rooms
	return s
}

// WithRooms gắn kho phòng học (GD1 B1d): kiểm phòng của buổi và trùng phòng.
func (s *ScheduleService) WithRooms(rooms OrgRoomLookup) *ScheduleService {
	s.rooms = rooms
	return s
}

// applySessionRoomOnCreate: phòng riêng của buổi mới (roomID nil = dùng phòng của lớp) rồi kiểm trùng phòng hiệu lực.
func (s *ScheduleService) applySessionRoomOnCreate(ctx context.Context, session *model.ClassSession, roomID *uuid.UUID) error {
	if roomID == nil && s.rooms == nil {
		return nil
	}
	class, err := s.classRepo.GetByID(ctx, session.ClassID)
	if err != nil {
		return err
	}
	if class == nil {
		return ErrClassNotFound
	}
	if roomID != nil {
		if err := validateRoomForOrg(ctx, s.rooms, class.OrganizationID, *roomID); err != nil {
			return err
		}
		session.RoomID = roomID
	}
	return ensureRoomFree(ctx, s.rooms, effectiveRoom(session.RoomID, class), session.Date, session.StartTime, session.EndTime, nil)
}

// applySessionRoomOnUpdate: gỡ (clear_room thắng room_id) hoặc đặt phòng riêng của buổi. changed = cột room_id đổi.
func (s *ScheduleService) applySessionRoomOnUpdate(ctx context.Context, session *model.ClassSession, roomID *uuid.UUID, clear bool) (bool, error) {
	if clear {
		if session.RoomID == nil {
			return false, nil
		}
		session.RoomID = nil
		return true, nil
	}
	if roomID == nil || (session.RoomID != nil && *session.RoomID == *roomID) {
		return false, nil
	}
	class, err := s.classRepo.GetByID(ctx, session.ClassID)
	if err != nil {
		return false, err
	}
	if class == nil {
		return false, ErrClassNotFound
	}
	if err := validateRoomForOrg(ctx, s.rooms, class.OrganizationID, *roomID); err != nil {
		return false, err
	}
	session.RoomID = roomID
	return true, nil
}

// ensureSessionRoomFree: phòng hiệu lực của buổi (đã áp các sửa đổi) không có buổi khác trùng giờ.
func (s *ScheduleService) ensureSessionRoomFree(ctx context.Context, session *model.ClassSession) error {
	if s.rooms == nil {
		return nil
	}
	class, err := s.classRepo.GetByID(ctx, session.ClassID)
	if err != nil {
		return err
	}
	return ensureRoomFree(ctx, s.rooms, effectiveRoom(session.RoomID, class), session.Date, session.StartTime, session.EndTime, &session.ID)
}
