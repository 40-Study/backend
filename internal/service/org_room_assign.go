package service

// org_room_assign.go (GD1 B1d): gắn phòng học của tổ chức vào lớp (classes.room_id, phòng mặc định) và buổi học
// (class_sessions.room_id, phòng riêng). Luật:
//   - chỉ lớp có organization_id; phòng phải chưa xoá, thuộc ĐÚNG tổ chức của lớp, phòng và chi nhánh của nó đang hoạt động
//     (sai bất kỳ điều nào: 400 ERR_ROOM_INVALID, không nói rõ điều nào để không dò được phòng của tổ chức khác);
//   - phòng hiệu lực của buổi = phòng riêng, không có thì phòng của lớp. Tạo buổi lẻ / tạo từ lịch lặp / sửa buổi (đổi
//     ngày/giờ/phòng, mở lại buổi đã huỷ) mà phòng hiệu lực đang có buổi chưa huỷ của LỚP KHÁC giao giờ: 409 ERR_ROOM_BUSY
//     (kèm room_id, conflict_session_id). Kiểm SAU kiểm trùng giờ lớp/giảng viên và bỏ qua buổi của chính lớp, nên trùng với
//     chính lớp vẫn là ErrSessionOverlap như cũ (Dạy ngay giữ ERR_START_NOW_CLASS_OVERLAP và đường lấy lại buổi khi bấm đúp).
//   - Kiểm-rồi-ghi chạy trong transaction: khoá tư vấn theo (phòng, ngày) + FOR SHARE trên dòng phòng (xoá phòng không chen
//     giữa). Thứ tự khoá luôn: khoá tạo buổi của lớp, rồi khoá (phòng, ngày).
//   - Sinh buổi hàng loạt: ngày trùng phòng bị bỏ qua, skipped reason "room_busy" (một truy vấn cho cả khoảng). Xác nhận lịch:
//     buổi trùng phòng làm hỏng cả lần xác nhận (409 ERR_ROOM_BUSY kèm chỉ số buổi, như trùng giờ). Buổi bù khi huỷ: khung có
//     phòng bận bị coi như không trống (tìm khung kế tiếp).
//   - Đổi phòng mặc định của lớp: xét buổi chưa huỷ từ hôm nay của lớp (không có phòng riêng); KHÔNG xét buổi "ma" của lịch
//     tuần chưa sinh (lịch tổng gắn cờ khi các buổi đó được sinh). Mở lại lớp đã lưu trữ mà phòng đã xoá/ngưng: gỡ phòng.
//   - Trùng giảng viên giữ nguyên luật cũ (ErrSessionOverlap, 409).

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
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

// OrgRoomLookup: phần OrgBranchRepository mà lớp / lịch cần để gắn phòng. Các hàm đọc/ghi chạy trên transaction trong ctx nếu có.
type OrgRoomLookup interface {
	RunInTx(ctx context.Context, fn func(txCtx context.Context) error) error
	FindRoomForAssign(ctx context.Context, id uuid.UUID) (*repository.RoomAssignable, error)
	LockRoomDay(ctx context.Context, roomID uuid.UUID, date time.Time) error
	FirstRoomConflict(ctx context.Context, orgID, classID, roomID uuid.UUID, date time.Time, start, end model.TimeOfDay, excludeID *uuid.UUID) (uuid.UUID, error)
	RoomBusySlots(ctx context.Context, orgID, classID, roomID uuid.UUID, from, to time.Time) ([]repository.RoomBusySlot, error)
	FirstClassRoomConflict(ctx context.Context, orgID, classID, roomID uuid.UUID, today string) (uuid.UUID, error)
	SetClassRoom(ctx context.Context, classID uuid.UUID, roomID *uuid.UUID) error
}

// validateRoomForOrg: roomID gắn được vào lớp của tổ chức orgID (nil = lớp cá nhân). Trong transaction thì giữ FOR SHARE phòng.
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

// roomBusy: ERR_ROOM_BUSY nêu tên phòng bận ("Phòng P.101 đã có buổi khác trùng giờ") để người dùng biết đổi phòng nào. Không tra
// được tên (phòng vừa xoá, lỗi đọc) thì giữ câu chung.
func roomBusy(ctx context.Context, rooms OrgRoomLookup, roomID, conflictID uuid.UUID) error {
	fields := map[string]any{"room_id": roomID, "conflict_session_id": conflictID}
	known := ErrRoomBusy
	if rooms != nil {
		if r, err := rooms.FindRoomForAssign(ctx, roomID); err == nil && r != nil && r.RoomName != "" {
			fields["room_name"] = r.RoomName
			cp := *ErrRoomBusy
			cp.Message = "Phòng " + r.RoomName + " đã có buổi khác trùng giờ"
			known = &cp
		}
	}
	return known.WithFields(fields)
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

// guardSessionRoom chạy trong transaction ghi buổi (txCtx): kiểm lại phòng riêng nếu validateOwn (FOR SHARE), rồi khoá
// (phòng hiệu lực, ngày) và kiểm buổi của lớp khác chiếm phòng. class nil / lớp cá nhân / không có phòng: không làm gì.
func guardSessionRoom(txCtx context.Context, rooms OrgRoomLookup, class *model.Class, session *model.ClassSession, excludeID *uuid.UUID, validateOwn bool) error {
	if rooms == nil || class == nil || class.OrganizationID == nil {
		return nil
	}
	if validateOwn && session.RoomID != nil {
		if err := validateRoomForOrg(txCtx, rooms, class.OrganizationID, *session.RoomID); err != nil {
			return err
		}
	}
	room := effectiveRoom(session.RoomID, class)
	if room == nil || session.EndTime <= session.StartTime {
		return nil
	}
	if err := rooms.LockRoomDay(txCtx, *room, session.Date); err != nil {
		return err
	}
	other, err := rooms.FirstRoomConflict(txCtx, *class.OrganizationID, class.ID, *room, session.Date, session.StartTime, session.EndTime, excludeID)
	if err != nil {
		return err
	}
	if other != uuid.Nil {
		return roomBusy(txCtx, rooms, *room, other)
	}
	return nil
}

// roomBusySlotsFor: khung giờ lớp khác chiếm phòng mặc định của lớp trong [from, to] (một truy vấn); nil khi không cần xét.
// Dùng cho đường tạo nhiều buổi không có phòng riêng (sinh hàng loạt, xác nhận lịch).
func roomBusySlotsFor(ctx context.Context, rooms OrgRoomLookup, class *model.Class, from, to time.Time) ([]repository.RoomBusySlot, error) {
	if rooms == nil || class == nil || class.OrganizationID == nil || class.RoomID == nil {
		return nil, nil
	}
	return rooms.RoomBusySlots(ctx, *class.OrganizationID, class.ID, *class.RoomID, from, to)
}

// firstBusySlot: buổi chiếm phòng giao [start, end) ngày date trong danh sách; uuid.Nil nếu không có.
func firstBusySlot(slots []repository.RoomBusySlot, date time.Time, start, end model.TimeOfDay) uuid.UUID {
	day := date.Format("2006-01-02")
	for _, b := range slots {
		if b.Date.Format("2006-01-02") == day && b.StartTime < string(end) && b.EndTime > string(start) {
			return b.SessionID
		}
	}
	return uuid.Nil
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

// roomClass: lớp của buổi khi cần cho phòng (kho phòng đã gắn, hoặc request có room_id); nil khi không cần.
func (s *ScheduleService) roomClass(ctx context.Context, classID uuid.UUID, need bool) (*model.Class, error) {
	if s.rooms == nil && !need {
		return nil, nil
	}
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil {
		return nil, err
	}
	if class == nil {
		return nil, ErrClassNotFound
	}
	return class, nil
}

// applySessionRoomOnUpdate: gỡ (clear_room thắng room_id) hoặc đặt phòng riêng của buổi (kiểm sơ bộ, kiểm lại có khoá trong
// guardSessionRoom). changed = cột room_id đổi.
func (s *ScheduleService) applySessionRoomOnUpdate(ctx context.Context, class *model.Class, session *model.ClassSession, roomID *uuid.UUID, clear bool) (bool, error) {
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
	if err := validateRoomForOrg(ctx, s.rooms, class.OrganizationID, *roomID); err != nil {
		return false, err
	}
	session.RoomID = roomID
	return true, nil
}

// applyClassRoom: gỡ (clear_room thắng room_id) hoặc đổi phòng mặc định của lớp. Đổi sang phòng khác: trong một transaction,
// kiểm lại phòng (FOR SHARE), kiểm buổi sắp tới không có phòng riêng của lớp không trùng buổi lớp khác đang dùng phòng, rồi ghi
// riêng cột room_id. Mở lại lớp đã lưu trữ (wasArchived) mà phòng cũ đã xoá / ngưng hoạt động: gỡ phòng. class.RoomID được cập
// nhật để lần Save cả dòng sau đó ghi cùng giá trị.
func (s *ClassService) applyClassRoom(ctx context.Context, class *model.Class, req dto.UpdateClassDTO, wasArchived bool) error {
	switch {
	case req.ClearRoom:
		if class.RoomID == nil {
			return nil
		}
		if s.rooms != nil {
			if err := s.rooms.SetClassRoom(ctx, class.ID, nil); err != nil {
				return err
			}
		}
		class.RoomID = nil
		return nil
	case req.RoomID != nil && (class.RoomID == nil || *class.RoomID != *req.RoomID):
		if err := validateRoomForOrg(ctx, s.rooms, class.OrganizationID, *req.RoomID); err != nil {
			return err
		}
		roomID := *req.RoomID
		err := s.rooms.RunInTx(ctx, func(txCtx context.Context) error {
			if err := validateRoomForOrg(txCtx, s.rooms, class.OrganizationID, roomID); err != nil {
				return err
			}
			other, err := s.rooms.FirstClassRoomConflict(txCtx, *class.OrganizationID, class.ID, roomID, time.Now().In(vnZone).Format("2006-01-02"))
			if err != nil {
				return err
			}
			if other != uuid.Nil {
				return roomBusy(txCtx, s.rooms, roomID, other)
			}
			return s.rooms.SetClassRoom(txCtx, class.ID, &roomID)
		})
		if err != nil {
			return err
		}
		class.RoomID = &roomID
		return nil
	case wasArchived && class.Status != classStatusArchived && class.RoomID != nil && s.rooms != nil:
		err := validateRoomForOrg(ctx, s.rooms, class.OrganizationID, *class.RoomID)
		if err == nil {
			return nil
		}
		if known, ok := IsOrgBranchError(err); !ok || known.Code == ErrRoomBusyCode {
			return err
		}
		if err := s.rooms.SetClassRoom(ctx, class.ID, nil); err != nil {
			return err
		}
		class.RoomID = nil
	}
	return nil
}
