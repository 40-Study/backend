package service

// org_room_assignment.go (ORG-1.6): gắn phòng học vào lớp (classes.room_id) và buổi học (class_sessions.room_id). Phòng phải
// thuộc ĐÚNG tổ chức của lớp và đang hoạt động; lớp cá nhân không xếp phòng được. Chuỗi rỗng = bỏ phòng.

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

var (
	ErrRoomNotInOrg      = apperr.BadRequestCode("ROOM_NOT_IN_ORG", "Phòng học không thuộc tổ chức của lớp hoặc đã ngừng hoạt động")
	ErrRoomNeedsOrgClass = apperr.BadRequestCode("ROOM_NEEDS_ORG_CLASS", "Chỉ lớp thuộc tổ chức mới xếp phòng học được")
)

// RoomLookup: phòng tồn tại, thuộc tổ chức orgID và đang hoạt động (repository.OrgBranchRoomRepository có sẵn).
type RoomLookup interface {
	ActiveRoomInOrg(ctx context.Context, roomID, orgID uuid.UUID) (bool, error)
}

// resolveRoomRef trả phòng sau khi áp raw lên current: raw nil = giữ nguyên; "" = bỏ phòng; còn lại là uuid của phòng mới.
// Đặt lại đúng phòng hiện tại không kiểm gì (phòng có thể đã ngừng hoạt động sau khi được xếp, form sửa luôn gửi lại room_id).
// lookup nil (không nối) thì không xếp phòng mới được: thất bại đóng.
func resolveRoomRef(ctx context.Context, lookup RoomLookup, orgID *uuid.UUID, current *uuid.UUID, raw *string) (*uuid.UUID, error) {
	if raw == nil {
		return current, nil
	}
	if *raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(*raw)
	if err != nil || id == uuid.Nil {
		return nil, apperr.BadRequestCode("INVALID_ROOM_ID", "Mã phòng học không hợp lệ")
	}
	if current != nil && *current == id {
		return current, nil
	}
	if orgID == nil || *orgID == uuid.Nil {
		return nil, ErrRoomNeedsOrgClass
	}
	if lookup == nil {
		return nil, ErrRoomNotInOrg
	}
	ok, err := lookup.ActiveRoomInOrg(ctx, id, *orgID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrRoomNotInOrg
	}
	return &id, nil
}

// WithRoomLookup nối kiểm phòng cho tạo/sửa lớp.
func (s *ClassService) WithRoomLookup(rooms RoomLookup) *ClassService {
	s.rooms = rooms
	return s
}

// WithOrgRooms nối kiểm phòng và cảnh báo xung đột lịch của tổ chức cho tạo/sửa buổi học (không nối: không xếp phòng được,
// không có cảnh báo).
func (s *ScheduleService) WithOrgRooms(rooms RoomLookup, conflicts *OrgScheduleService) *ScheduleService {
	s.rooms, s.orgConflicts = rooms, conflicts
	return s
}

// sessionOrgID: tổ chức của lớp chứa buổi; nil khi lớp cá nhân hoặc không đọc được.
func (s *ScheduleService) sessionOrgID(ctx context.Context, classID uuid.UUID) (*uuid.UUID, error) {
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil || class == nil {
		return nil, err
	}
	return class.OrganizationID, nil
}

// applySessionRoom đặt session.RoomID theo raw (xem resolveRoomRef); changed = có đổi để caller ghi cột room_id.
func (s *ScheduleService) applySessionRoom(ctx context.Context, session *model.ClassSession, raw *string) (changed bool, err error) {
	if raw == nil {
		return false, nil
	}
	orgID, err := s.sessionOrgID(ctx, session.ClassID)
	if err != nil {
		return false, err
	}
	room, err := resolveRoomRef(ctx, s.rooms, orgID, session.RoomID, raw)
	if err != nil {
		return false, err
	}
	session.RoomID = room
	return true, nil
}

// attachOrgConflictWarnings gắn cảnh báo trùng giảng viên / phòng vào phản hồi của buổi vừa lưu (chỉ lớp thuộc tổ chức, buổi chưa huỷ).
func (s *ScheduleService) attachOrgConflictWarnings(ctx context.Context, session *model.ClassSession, out *dto.ClassSessionResponseDTO) {
	if s.orgConflicts == nil || out == nil || session.Status == model.SessionCancelled {
		return
	}
	orgID, err := s.sessionOrgID(ctx, session.ClassID)
	if err != nil || orgID == nil {
		return
	}
	out.Warnings = s.orgConflicts.SessionConflictWarnings(ctx, *orgID, session.ID, session.Date)
}

// sessionResponseWithWarnings: sessionResponse kèm cảnh báo xung đột lịch của tổ chức (tạo/sửa buổi).
func (s *ScheduleService) sessionResponseWithWarnings(ctx context.Context, session *model.ClassSession) (*dto.ClassSessionResponseDTO, error) {
	out, err := s.sessionResponse(ctx, session)
	if err == nil {
		s.attachOrgConflictWarnings(ctx, session, out)
	}
	return out, err
}
