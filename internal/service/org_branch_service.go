package service

// org_branch_service.go (GD1 B1d, ORG-1.6): CRUD chi nhánh / phòng học của tổ chức. Quyền theo tổ chức kiểm ở router
// (RequireOrgAnyPermission trên :organization_id, khớp active_org_id; khoá phí sàn chặn ghi ở middleware); service chỉ nhận
// orgID đã được phân quyền và luôn lọc theo nó, nên id chi nhánh/phòng của tổ chức khác luôn là 404.

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Mã lỗi ổn định của chi nhánh / phòng (web dịch theo mã).
const (
	ErrOrgBranchNotFoundCode  = "ERR_BRANCH_NOT_FOUND"
	ErrOrgRoomNotFoundCode    = "ERR_ROOM_NOT_FOUND"
	ErrOrgBranchNameTakenCode = "ERR_BRANCH_NAME_TAKEN"
	ErrOrgRoomNameTakenCode   = "ERR_ROOM_NAME_TAKEN"
	ErrOrgBranchHasRoomsCode  = "ERR_BRANCH_HAS_ROOMS"
	ErrOrgRoomInUseCode       = "ERR_ROOM_IN_USE"
	ErrOrgBranchInvalidCode   = "ERR_BRANCH_INVALID"
	ErrOrgNameRequiredCode    = "ERR_NAME_REQUIRED"
)

var (
	ErrOrgBranchNotFound  = &apperr.KnownError{Status: http.StatusNotFound, Code: ErrOrgBranchNotFoundCode, Message: "Không tìm thấy chi nhánh"}
	ErrOrgRoomNotFound    = &apperr.KnownError{Status: http.StatusNotFound, Code: ErrOrgRoomNotFoundCode, Message: "Không tìm thấy phòng học"}
	ErrOrgBranchNameTaken = &apperr.KnownError{Status: http.StatusConflict, Code: ErrOrgBranchNameTakenCode, Message: "Tổ chức đã có chi nhánh trùng tên"}
	ErrOrgRoomNameTaken   = &apperr.KnownError{Status: http.StatusConflict, Code: ErrOrgRoomNameTakenCode, Message: "Chi nhánh đã có phòng trùng tên"}
	ErrOrgBranchHasRooms  = &apperr.KnownError{Status: http.StatusConflict, Code: ErrOrgBranchHasRoomsCode, Message: "Chi nhánh còn phòng học, hãy xoá hoặc chuyển các phòng trước"}
	ErrOrgRoomInUse       = &apperr.KnownError{Status: http.StatusConflict, Code: ErrOrgRoomInUseCode, Message: "Phòng đang được lớp hoặc buổi học sắp tới sử dụng"}
	// ErrOrgBranchInvalid: branch_id trong body không phải chi nhánh (chưa xoá) của tổ chức này.
	ErrOrgBranchInvalid = &apperr.KnownError{Status: http.StatusBadRequest, Code: ErrOrgBranchInvalidCode, Message: "Chi nhánh không thuộc tổ chức này"}
	ErrOrgNameRequired  = &apperr.KnownError{Status: http.StatusBadRequest, Code: ErrOrgNameRequiredCode, Message: "Tên không được để trống"}
)

// OrgBranchStore: phần OrgBranchRepository mà service cần.
type OrgBranchStore interface {
	ListBranches(ctx context.Context, orgID uuid.UUID, status, keyword string) ([]repository.OrgBranchWithCount, error)
	GetBranch(ctx context.Context, orgID, id uuid.UUID) (*model.OrgBranch, error)
	CountRooms(ctx context.Context, branchID uuid.UUID) (int64, error)
	BranchNameTaken(ctx context.Context, orgID uuid.UUID, name string, exclude *uuid.UUID) (bool, error)
	CreateBranch(ctx context.Context, b *model.OrgBranch) error
	UpdateBranch(ctx context.Context, b *model.OrgBranch) error
	DeleteBranch(ctx context.Context, orgID, id uuid.UUID) (found, hasRooms bool, err error)

	ListRooms(ctx context.Context, orgID uuid.UUID, branchID *uuid.UUID, status, keyword string) ([]repository.OrgRoomWithBranch, error)
	GetRoom(ctx context.Context, orgID, id uuid.UUID) (*repository.OrgRoomWithBranch, error)
	RoomNameTaken(ctx context.Context, branchID uuid.UUID, name string, exclude *uuid.UUID) (bool, error)
	CreateRoom(ctx context.Context, room *model.OrgRoom) (branchFound bool, err error)
	UpdateRoom(ctx context.Context, room *model.OrgRoom) (branchFound bool, err error)
	DeleteRoom(ctx context.Context, orgID, id uuid.UUID, today string) (found, inUse bool, err error)
}

type OrgBranchService struct {
	repo OrgBranchStore
	now  func() time.Time
}

func NewOrgBranchService(repo OrgBranchStore) *OrgBranchService {
	return &OrgBranchService{repo: repo, now: time.Now}
}

func normalizeOrgName(name string) (string, error) {
	n := strings.TrimSpace(name)
	if n == "" {
		return "", ErrOrgNameRequired
	}
	return n, nil
}

func trimmedOrNil(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return nil
	}
	return &t
}

// uniqueViolationAs: lỗi unique (đua với request khác giữa bước kiểm tên và INSERT) -> lỗi trùng tên.
func uniqueViolationAs(err error, taken error) error {
	if err != nil && repository.IsDuplicateKey(err) {
		return taken
	}
	return err
}

// ---------------------------------------------------------------------------- branches

func branchDTO(b *model.OrgBranch, rooms int64) dto.OrgBranchResponseDTO {
	return dto.OrgBranchResponseDTO{ID: b.ID, OrganizationID: b.OrganizationID, Name: b.Name, Address: b.Address, Status: b.Status,
		RoomCount: rooms, CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt}
}

func (s *OrgBranchService) ListBranches(ctx context.Context, orgID uuid.UUID, status, keyword string) ([]dto.OrgBranchResponseDTO, error) {
	rows, err := s.repo.ListBranches(ctx, orgID, status, keyword)
	if err != nil {
		return nil, err
	}
	out := make([]dto.OrgBranchResponseDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, dto.OrgBranchResponseDTO{ID: r.ID, OrganizationID: r.OrganizationID, Name: r.Name, Address: r.Address,
			Status: r.Status, RoomCount: r.RoomCount, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

func (s *OrgBranchService) GetBranch(ctx context.Context, orgID, id uuid.UUID) (*dto.OrgBranchResponseDTO, error) {
	b, err := s.repo.GetBranch(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, ErrOrgBranchNotFound
	}
	n, err := s.repo.CountRooms(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	out := branchDTO(b, n)
	return &out, nil
}

func (s *OrgBranchService) CreateBranch(ctx context.Context, orgID uuid.UUID, req dto.CreateOrgBranchDTO) (*dto.OrgBranchResponseDTO, error) {
	name, err := normalizeOrgName(req.Name)
	if err != nil {
		return nil, err
	}
	taken, err := s.repo.BranchNameTaken(ctx, orgID, name, nil)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, ErrOrgBranchNameTaken
	}
	b := &model.OrgBranch{OrganizationID: orgID, Name: name, Address: trimmedOrNil(req.Address), Status: model.OrgBranchStatusActive}
	if req.Status != nil {
		b.Status = *req.Status
	}
	if err := uniqueViolationAs(s.repo.CreateBranch(ctx, b), ErrOrgBranchNameTaken); err != nil {
		return nil, err
	}
	out := branchDTO(b, 0)
	return &out, nil
}

func (s *OrgBranchService) UpdateBranch(ctx context.Context, orgID, id uuid.UUID, req dto.UpdateOrgBranchDTO) (*dto.OrgBranchResponseDTO, error) {
	b, err := s.repo.GetBranch(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, ErrOrgBranchNotFound
	}
	if req.Name != nil {
		name, err := normalizeOrgName(*req.Name)
		if err != nil {
			return nil, err
		}
		if !strings.EqualFold(name, b.Name) {
			taken, err := s.repo.BranchNameTaken(ctx, orgID, name, &b.ID)
			if err != nil {
				return nil, err
			}
			if taken {
				return nil, ErrOrgBranchNameTaken
			}
		}
		b.Name = name
	}
	if req.Address != nil {
		b.Address = trimmedOrNil(req.Address)
	}
	if req.Status != nil {
		b.Status = *req.Status
	}
	b.UpdatedAt = s.now()
	if err := uniqueViolationAs(s.repo.UpdateBranch(ctx, b), ErrOrgBranchNameTaken); err != nil {
		return nil, err
	}
	n, err := s.repo.CountRooms(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	out := branchDTO(b, n)
	return &out, nil
}

// DeleteBranch: xoá mềm; chi nhánh còn phòng (chưa xoá, bất kể trạng thái) -> 409 ERR_BRANCH_HAS_ROOMS.
func (s *OrgBranchService) DeleteBranch(ctx context.Context, orgID, id uuid.UUID) error {
	found, hasRooms, err := s.repo.DeleteBranch(ctx, orgID, id)
	switch {
	case err != nil:
		return err
	case !found:
		return ErrOrgBranchNotFound
	case hasRooms:
		return ErrOrgBranchHasRooms
	}
	return nil
}

// ---------------------------------------------------------------------------- rooms

func roomDTO(r *repository.OrgRoomWithBranch) dto.OrgRoomResponseDTO {
	return dto.OrgRoomResponseDTO{ID: r.ID, OrganizationID: r.OrganizationID, BranchID: r.BranchID, BranchName: r.BranchName,
		Name: r.Name, Capacity: r.Capacity, Status: r.Status, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

func (s *OrgBranchService) ListRooms(ctx context.Context, orgID uuid.UUID, branchID *uuid.UUID, status, keyword string) ([]dto.OrgRoomResponseDTO, error) {
	rows, err := s.repo.ListRooms(ctx, orgID, branchID, status, keyword)
	if err != nil {
		return nil, err
	}
	out := make([]dto.OrgRoomResponseDTO, 0, len(rows))
	for i := range rows {
		out = append(out, roomDTO(&rows[i]))
	}
	return out, nil
}

func (s *OrgBranchService) GetRoom(ctx context.Context, orgID, id uuid.UUID) (*dto.OrgRoomResponseDTO, error) {
	r, err := s.repo.GetRoom(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, ErrOrgRoomNotFound
	}
	out := roomDTO(r)
	return &out, nil
}

// requireBranch: branchID là chi nhánh chưa xoá của orgID (kiểm TRƯỚC khi tra tên phòng, để không dò được phòng của tổ chức
// khác qua mã lỗi trùng tên).
func (s *OrgBranchService) requireBranch(ctx context.Context, orgID, branchID uuid.UUID) error {
	if branchID == uuid.Nil {
		return ErrOrgBranchInvalid
	}
	b, err := s.repo.GetBranch(ctx, orgID, branchID)
	if err != nil {
		return err
	}
	if b == nil {
		return ErrOrgBranchInvalid
	}
	return nil
}

func (s *OrgBranchService) CreateRoom(ctx context.Context, orgID uuid.UUID, req dto.CreateOrgRoomDTO) (*dto.OrgRoomResponseDTO, error) {
	name, err := normalizeOrgName(req.Name)
	if err != nil {
		return nil, err
	}
	if err := s.requireBranch(ctx, orgID, req.BranchID); err != nil {
		return nil, err
	}
	taken, err := s.repo.RoomNameTaken(ctx, req.BranchID, name, nil)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, ErrOrgRoomNameTaken
	}
	room := &model.OrgRoom{OrganizationID: orgID, BranchID: req.BranchID, Name: name, Capacity: req.Capacity, Status: model.OrgBranchStatusActive}
	if req.Status != nil {
		room.Status = *req.Status
	}
	found, err := s.repo.CreateRoom(ctx, room)
	if err = uniqueViolationAs(err, ErrOrgRoomNameTaken); err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrOrgBranchInvalid
	}
	return s.GetRoom(ctx, orgID, room.ID)
}

func (s *OrgBranchService) UpdateRoom(ctx context.Context, orgID, id uuid.UUID, req dto.UpdateOrgRoomDTO) (*dto.OrgRoomResponseDTO, error) {
	cur, err := s.repo.GetRoom(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if cur == nil {
		return nil, ErrOrgRoomNotFound
	}
	room := &model.OrgRoom{OrganizationID: orgID, BranchID: cur.BranchID, Name: cur.Name, Capacity: cur.Capacity, Status: cur.Status}
	room.ID = cur.ID
	if req.BranchID != nil {
		if *req.BranchID != cur.BranchID {
			if err := s.requireBranch(ctx, orgID, *req.BranchID); err != nil {
				return nil, err
			}
		}
		room.BranchID = *req.BranchID
	}
	if req.Name != nil {
		if room.Name, err = normalizeOrgName(*req.Name); err != nil {
			return nil, err
		}
	}
	if room.BranchID != cur.BranchID || !strings.EqualFold(room.Name, cur.Name) {
		taken, err := s.repo.RoomNameTaken(ctx, room.BranchID, room.Name, &room.ID)
		if err != nil {
			return nil, err
		}
		if taken {
			return nil, ErrOrgRoomNameTaken
		}
	}
	if req.ClearCapacity {
		room.Capacity = nil
	} else if req.Capacity != nil {
		room.Capacity = req.Capacity
	}
	if req.Status != nil {
		room.Status = *req.Status
	}
	room.UpdatedAt = s.now()
	found, err := s.repo.UpdateRoom(ctx, room)
	if err = uniqueViolationAs(err, ErrOrgRoomNameTaken); err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrOrgBranchInvalid
	}
	return s.GetRoom(ctx, orgID, room.ID)
}

// DeleteRoom: xoá mềm; phòng là phòng mặc định của lớp chưa lưu trữ, hoặc là phòng của buổi chưa huỷ từ hôm nay (giờ VN) trở
// đi -> 409 ERR_ROOM_IN_USE.
func (s *OrgBranchService) DeleteRoom(ctx context.Context, orgID, id uuid.UUID) error {
	found, inUse, err := s.repo.DeleteRoom(ctx, orgID, id, s.now().In(vnZone).Format("2006-01-02"))
	switch {
	case err != nil:
		return err
	case !found:
		return ErrOrgRoomNotFound
	case inUse:
		return ErrOrgRoomInUse
	}
	return nil
}

// IsOrgBranchError: lỗi nghiệp vụ có mã của chi nhánh / phòng / gắn phòng (để handler lớp trả đúng status và mã).
func IsOrgBranchError(err error) (*apperr.KnownError, bool) {
	var known *apperr.KnownError
	if !errors.As(err, &known) {
		return nil, false
	}
	switch known.Code {
	case ErrOrgBranchNotFoundCode, ErrOrgRoomNotFoundCode, ErrOrgBranchNameTakenCode, ErrOrgRoomNameTakenCode,
		ErrOrgBranchHasRoomsCode, ErrOrgRoomInUseCode, ErrOrgBranchInvalidCode, ErrOrgNameRequiredCode,
		ErrRoomInvalidCode, ErrRoomOrgClassOnlyCode, ErrRoomBusyCode:
		return known, true
	}
	return nil, false
}
