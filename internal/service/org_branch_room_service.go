package service

// org_branch_room_service.go (ORG-1.6): chi nhánh và phòng học của tổ chức. Quyền kiểm ở route
// (RequireOrgAnyPermission: đọc = ORG_BRANCHES_MANAGE / ORG_CLASSES_VIEW / ORG_CLASSES_MANAGE / ORG_SCHEDULE_MANAGE, ghi =
// ORG_BRANCHES_MANAGE), nên service chỉ lo luật nghiệp vụ và giữ mọi truy vấn trong phạm vi tổ chức của URL.

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

var (
	errBranchNotFound  = apperr.NotFound("Không tìm thấy chi nhánh")
	errRoomNotFound    = apperr.NotFound("Không tìm thấy phòng học")
	errBranchNameTaken = apperr.ConflictCode("BRANCH_NAME_TAKEN", "Tổ chức đã có chi nhánh trùng tên")
	errRoomNameTaken   = apperr.ConflictCode("ROOM_NAME_TAKEN", "Chi nhánh đã có phòng trùng tên")
	errBranchHasRooms  = apperr.ConflictCode("BRANCH_HAS_ROOMS", "Chi nhánh còn phòng học: xoá hoặc chuyển các phòng trước, hoặc ngừng hoạt động chi nhánh")
	errRoomInUse       = apperr.ConflictCode("ROOM_IN_USE", "Phòng đang được lớp hoặc buổi học sử dụng: hãy ngừng hoạt động phòng thay vì xoá")
	errBranchInactive  = apperr.ConflictCode("BRANCH_INACTIVE", "Chi nhánh đã ngừng hoạt động nên không thêm phòng mới được")
)

type OrgBranchRoomService struct {
	repo *repository.OrgBranchRoomRepository
}

func NewOrgBranchRoomService(repo *repository.OrgBranchRoomRepository) *OrgBranchRoomService {
	return &OrgBranchRoomService{repo: repo}
}

func cleanName(name, label string) (string, error) {
	name = strings.TrimSpace(name)
	if len([]rune(name)) < 1 || len([]rune(name)) > 255 {
		return "", apperr.BadRequest(label + " cần từ 1 đến 255 ký tự")
	}
	return name, nil
}

func cleanAddress(address *string) (*string, error) {
	if address == nil {
		return nil, nil
	}
	v := strings.TrimSpace(*address)
	if v == "" {
		return nil, nil
	}
	if len([]rune(v)) > 500 {
		return nil, apperr.BadRequest("Địa chỉ tối đa 500 ký tự")
	}
	return &v, nil
}

func cleanCapacity(capacity *int) (*int, error) {
	if capacity == nil || *capacity == 0 {
		return nil, nil
	}
	if *capacity < 0 || *capacity > 100000 {
		return nil, apperr.BadRequest("Sức chứa phải là số nguyên dương")
	}
	return capacity, nil
}

// mapNameTaken: unique index một phần (tên trong tổ chức / chi nhánh) từ chối bản thứ hai, kể cả khi hai request đồng thời.
func mapNameTaken(err error, taken *apperr.KnownError) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return taken
	}
	return err
}

func toRoomDTO(r model.OrgRoom) dto.OrgRoomResponseDTO {
	return dto.OrgRoomResponseDTO{ID: r.ID, OrganizationID: r.OrganizationID, BranchID: r.BranchID, Name: r.Name,
		Capacity: r.Capacity, IsActive: r.IsActive, CreatedAt: r.CreatedAt}
}

func toBranchDTO(b model.OrgBranch, rooms []model.OrgRoom) dto.OrgBranchResponseDTO {
	out := dto.OrgBranchResponseDTO{ID: b.ID, OrganizationID: b.OrganizationID, Name: b.Name, Address: b.Address,
		IsActive: b.IsActive, CreatedAt: b.CreatedAt, Rooms: []dto.OrgRoomResponseDTO{}}
	for _, r := range rooms {
		if r.BranchID == b.ID {
			out.Rooms = append(out.Rooms, toRoomDTO(r))
		}
	}
	return out
}

// ListBranches: cả cây chi nhánh -> phòng của tổ chức (kể cả ngừng hoạt động, để trang quản lý bật lại được).
func (s *OrgBranchRoomService) ListBranches(ctx context.Context, orgID uuid.UUID) ([]dto.OrgBranchResponseDTO, error) {
	branches, rooms, err := s.repo.ListBranches(ctx, orgID)
	if err != nil {
		return nil, err
	}
	out := make([]dto.OrgBranchResponseDTO, 0, len(branches))
	for _, b := range branches {
		out = append(out, toBranchDTO(b, rooms))
	}
	return out, nil
}

func (s *OrgBranchRoomService) CreateBranch(ctx context.Context, orgID uuid.UUID, req dto.CreateOrgBranchDTO) (*dto.OrgBranchResponseDTO, error) {
	name, err := cleanName(req.Name, "Tên chi nhánh")
	if err != nil {
		return nil, err
	}
	address, err := cleanAddress(req.Address)
	if err != nil {
		return nil, err
	}
	b := &model.OrgBranch{OrganizationID: orgID, Name: name, Address: address, IsActive: true}
	if err := s.repo.CreateBranch(ctx, b); err != nil {
		return nil, mapNameTaken(err, errBranchNameTaken)
	}
	out := toBranchDTO(*b, nil)
	return &out, nil
}

func (s *OrgBranchRoomService) UpdateBranch(ctx context.Context, orgID, branchID uuid.UUID, req dto.UpdateOrgBranchDTO) (*dto.OrgBranchResponseDTO, error) {
	b, err := s.repo.GetBranch(ctx, orgID, branchID)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, errBranchNotFound
	}
	if req.Name != nil {
		if b.Name, err = cleanName(*req.Name, "Tên chi nhánh"); err != nil {
			return nil, err
		}
	}
	if req.Address != nil {
		if b.Address, err = cleanAddress(req.Address); err != nil {
			return nil, err
		}
	}
	if req.IsActive != nil {
		b.IsActive = *req.IsActive
	}
	if err := s.repo.SaveBranch(ctx, b); err != nil {
		return nil, mapNameTaken(err, errBranchNameTaken)
	}
	_, rooms, err := s.repo.ListBranches(ctx, orgID)
	if err != nil {
		return nil, err
	}
	out := toBranchDTO(*b, rooms)
	return &out, nil
}

func (s *OrgBranchRoomService) DeleteBranch(ctx context.Context, orgID, branchID uuid.UUID) error {
	b, err := s.repo.GetBranch(ctx, orgID, branchID)
	if err != nil {
		return err
	}
	if b == nil {
		return errBranchNotFound
	}
	has, err := s.repo.BranchHasRooms(ctx, branchID)
	if err != nil {
		return err
	}
	if has {
		return errBranchHasRooms
	}
	return s.repo.DeleteBranch(ctx, b)
}

func (s *OrgBranchRoomService) CreateRoom(ctx context.Context, orgID, branchID uuid.UUID, req dto.CreateOrgRoomDTO) (*dto.OrgRoomResponseDTO, error) {
	b, err := s.repo.GetBranch(ctx, orgID, branchID)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, errBranchNotFound
	}
	if !b.IsActive {
		return nil, errBranchInactive
	}
	name, err := cleanName(req.Name, "Tên phòng")
	if err != nil {
		return nil, err
	}
	capacity, err := cleanCapacity(req.Capacity)
	if err != nil {
		return nil, err
	}
	room := &model.OrgRoom{OrganizationID: orgID, BranchID: branchID, Name: name, Capacity: capacity, IsActive: true}
	if err := s.repo.CreateRoom(ctx, room); err != nil {
		return nil, mapNameTaken(err, errRoomNameTaken)
	}
	out := toRoomDTO(*room)
	return &out, nil
}

func (s *OrgBranchRoomService) UpdateRoom(ctx context.Context, orgID, roomID uuid.UUID, req dto.UpdateOrgRoomDTO) (*dto.OrgRoomResponseDTO, error) {
	room, err := s.repo.GetRoom(ctx, orgID, roomID)
	if err != nil {
		return nil, err
	}
	if room == nil {
		return nil, errRoomNotFound
	}
	if req.Name != nil {
		if room.Name, err = cleanName(*req.Name, "Tên phòng"); err != nil {
			return nil, err
		}
	}
	if req.Capacity != nil {
		if room.Capacity, err = cleanCapacity(req.Capacity); err != nil {
			return nil, err
		}
	}
	if req.IsActive != nil {
		room.IsActive = *req.IsActive
	}
	if err := s.repo.SaveRoom(ctx, room); err != nil {
		return nil, mapNameTaken(err, errRoomNameTaken)
	}
	out := toRoomDTO(*room)
	return &out, nil
}

func (s *OrgBranchRoomService) DeleteRoom(ctx context.Context, orgID, roomID uuid.UUID) error {
	room, err := s.repo.GetRoom(ctx, orgID, roomID)
	if err != nil {
		return err
	}
	if room == nil {
		return errRoomNotFound
	}
	inUse, err := s.repo.RoomInUse(ctx, roomID)
	if err != nil {
		return err
	}
	if inUse {
		return errRoomInUse
	}
	return s.repo.DeleteRoom(ctx, room)
}
