package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

// ErrSystemRoleNotAssignable: vai trò gán theo tổ chức (xem model.OrgScopedSystemRoleNames) bị gán như vai hệ thống.
var ErrSystemRoleNotAssignable = apperr.BadRequestCode("ERR_ROLE_NOT_ASSIGNABLE", "Vai trò Chủ tổ chức được gán trong từng tổ chức, không gán được như vai trò hệ thống.")

type UserSystemRoleServiceInterface interface {
	GetMySystemRoles(ctx context.Context, userID uuid.UUID) ([]dto.UserSystemRoleResponseDTO, error)
	AssignSystemRolesToUser(ctx context.Context, userID uuid.UUID, req dto.AssignSystemRolesToUserDTO, grantedBy uuid.UUID) ([]dto.UserSystemRoleResponseDTO, error)
	RevokeSystemRoleFromUser(ctx context.Context, userID, systemRoleID, revokedBy uuid.UUID) error
	GetUserSystemRoles(ctx context.Context, userID uuid.UUID, status string) ([]dto.UserSystemRoleResponseDTO, error)
	GetUsersBySystemRole(ctx context.Context, systemRoleID uuid.UUID, page, pageSize int, status string) (*dto.UserSystemRoleListResponseDTO, error)
}

type UserSystemRoleService struct {
	userRepo           repository.UserRepositoryInterface
	systemRoleRepo     repository.SystemRoleRepositoryInterface
	userSystemRoleRepo repository.UserSystemRoleRepositoryInterface
}

func NewUserSystemRoleService(
	userSystemRoleRepo repository.UserSystemRoleRepositoryInterface,
	userRepo repository.UserRepositoryInterface,
	systemRoleRepo repository.SystemRoleRepositoryInterface,
) *UserSystemRoleService {
	return &UserSystemRoleService{
		userRepo:           userRepo,
		systemRoleRepo:     systemRoleRepo,
		userSystemRoleRepo: userSystemRoleRepo,
	}
}

// GetMySystemRoles lay system roles cua chinh minh
func (s *UserSystemRoleService) GetMySystemRoles(ctx context.Context, userID uuid.UUID) ([]dto.UserSystemRoleResponseDTO, error) {
	// Kiem tra user ton tai
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, errors.New("user not found")
	}

	// Lay system roles voi chi tiet
	userSystemRoles, err := s.userSystemRoleRepo.FindByUserIDWithDetails(ctx, userID, model.UserSystemRoleStatusActive)
	if err != nil {
		return nil, err
	}

	return s.mapToResponseDTOs(userSystemRoles), nil
}

// AssignSystemRolesToUser gan system roles cho user
func (s *UserSystemRoleService) AssignSystemRolesToUser(
	ctx context.Context,
	userID uuid.UUID,
	req dto.AssignSystemRolesToUserDTO,
	grantedBy uuid.UUID,
) ([]dto.UserSystemRoleResponseDTO, error) {
	// Kiem tra user ton tai
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, errors.New("user not found")
	}

	// Validate cac system roles ton tai va active
	validRoles, err := s.systemRoleRepo.GetSystemRoleByIDs(ctx, req.SystemRoleIDs)
	if err != nil {
		return nil, err
	}
	if len(validRoles) != len(req.SystemRoleIDs) {
		return nil, errors.New("one or more system roles not found")
	}
	for _, role := range validRoles {
		if role.Status != "active" {
			return nil, errors.New("system role is not active: " + role.Name)
		}
	}
	// QA8 A04 (C23): vai gán theo tổ chức không gán được như vai hệ thống.
	for _, role := range validRoles {
		if model.IsOrgScopedSystemRole(role.Name) {
			return nil, ErrSystemRoleNotAssignable
		}
	}

	// Load cac mapping hien co trong 1 query
	existingMappings, err := s.userSystemRoleRepo.FindByUserAndSystemRoleIDs(ctx, userID, req.SystemRoleIDs)
	if err != nil {
		return nil, err
	}

	// Tao map de lookup O(1)
	existingMap := make(map[uuid.UUID]*model.UserSystemRole, len(existingMappings))
	for i := range existingMappings {
		existingMap[existingMappings[i].SystemRoleID] = &existingMappings[i]
	}

	// Xu ly roles: reactivate inactive, error neu active, collect new
	var rolesToAssign []model.UserSystemRole
	var rolesToReactivate []*model.UserSystemRole
	var alreadyActiveRoles []string
	now := time.Now()

	for _, role := range validRoles {
		existing, exists := existingMap[role.ID]

		if exists {
			if existing.Status == model.UserSystemRoleStatusInactive {
				// Reactivate
				existing.Status = model.UserSystemRoleStatusActive
				existing.GrantedAt = now
				existing.GrantedBy = &grantedBy
				existing.Notes = req.Notes
				existing.RevokedAt = nil
				existing.RevokedBy = nil
				rolesToReactivate = append(rolesToReactivate, existing)
			} else {
				alreadyActiveRoles = append(alreadyActiveRoles, role.Name)
			}
			continue
		}

		// Tao moi
		rolesToAssign = append(rolesToAssign, model.UserSystemRole{
			UserID:       userID,
			SystemRoleID: role.ID,
			GrantedAt:    now,
			GrantedBy:    &grantedBy,
			Notes:        req.Notes,
			Status:       model.UserSystemRoleStatusActive,
		})
	}

	// Tra loi neu co role da active
	if len(alreadyActiveRoles) > 0 {
		return nil, fmt.Errorf("roles already assigned to user: %v", alreadyActiveRoles)
	}

	// Thuc hien trong transaction
	if len(rolesToReactivate) > 0 || len(rolesToAssign) > 0 {
		if err := s.userSystemRoleRepo.AssignRolesWithTx(ctx, rolesToReactivate, rolesToAssign); err != nil {
			return nil, err
		}
	}

	return s.GetUserSystemRoles(ctx, userID, model.UserSystemRoleStatusActive)
}

// RevokeSystemRoleFromUser thu hoi system role tu user
func (s *UserSystemRoleService) RevokeSystemRoleFromUser(
	ctx context.Context,
	userID, systemRoleID, revokedBy uuid.UUID,
) error {
	// Kiem tra user ton tai
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if user == nil {
		return errors.New("user not found")
	}

	// Kiem tra system role ton tai
	role, err := s.systemRoleRepo.GetSystemRoleByID(ctx, systemRoleID)
	if err != nil {
		return err
	}
	if role == nil {
		return errors.New("system role not found")
	}

	// Phase 1 quản lý người dùng (2026-09-28): thay find+UpdateStatus rời rạc bằng 1 transaction
	// có khoá (RevokeActiveAssignment) — chặn gỡ vai trò cuối cùng của user, và nếu là
	// SYSTEM_ADMIN thì chặn luôn gỡ SYSTEM_ADMIN active cuối cùng của hệ thống (đếm trong cùng
	// transaction có khoá để tuần tự hoá 2 thao tác đồng thời — không còn kiểm-rồi-ghi rời rạc).
	isSystemAdminRole := role.Name == "SYSTEM_ADMIN"
	_, err = s.userSystemRoleRepo.RevokeActiveAssignment(ctx, userID, systemRoleID, revokedBy, isSystemAdminRole)
	if err != nil {
		if errors.Is(err, repository.ErrAssignmentNotFound) {
			return errors.New("user does not have this system role")
		}
		if errors.Is(err, repository.ErrAssignmentAlreadyInactive) {
			return errors.New("system role already inactive for this user")
		}
		if errors.Is(err, repository.ErrLastActiveRoleOfUser) {
			return repository.ErrLastActiveRoleOfUser
		}
		if errors.Is(err, repository.ErrLastSystemAdmin) {
			return repository.ErrLastSystemAdmin
		}
		return err
	}
	return nil
}

// GetUserSystemRoles lay system roles cua mot user
func (s *UserSystemRoleService) GetUserSystemRoles(
	ctx context.Context,
	userID uuid.UUID,
	status string,
) ([]dto.UserSystemRoleResponseDTO, error) {
	// Kiem tra user ton tai
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, errors.New("user not found")
	}

	// Lay system roles voi chi tiet
	userSystemRoles, err := s.userSystemRoleRepo.FindByUserIDWithDetails(ctx, userID, status)
	if err != nil {
		return nil, err
	}

	return s.mapToResponseDTOs(userSystemRoles), nil
}

// GetUsersBySystemRole lay users theo system role
func (s *UserSystemRoleService) GetUsersBySystemRole(
	ctx context.Context,
	systemRoleID uuid.UUID,
	page, pageSize int,
	status string,
) (*dto.UserSystemRoleListResponseDTO, error) {
	// Kiem tra system role ton tai
	role, err := s.systemRoleRepo.GetSystemRoleByID(ctx, systemRoleID)
	if err != nil {
		return nil, err
	}
	if role == nil {
		return nil, errors.New("system role not found")
	}

	// Set defaults
	if page < 1 {
		page = 1
	}
	pageSize = utils.ClampPageSize(pageSize, 20, 100)

	// Lay users
	userSystemRoles, total, err := s.userSystemRoleRepo.FindBySystemRoleID(ctx, systemRoleID, page, pageSize, status)
	if err != nil {
		return nil, err
	}

	items := s.mapToResponseDTOs(userSystemRoles)
	// QA A4: chỉ endpoint admin này gắn định danh người giữ vai trò (các mapper dùng chung giữ nguyên).
	for i := range items {
		if u := userSystemRoles[i].User; u != nil {
			items[i].User = &dto.RoleMemberDTO{ID: u.ID, UserName: u.UserName, FullName: u.FullName, Email: u.Email, AvatarURL: u.AvatarURL}
		}
	}

	return &dto.UserSystemRoleListResponseDTO{
		UserSystemRoles: items,
		Total:           total,
		Page:            page,
		PageSize:        pageSize,
	}, nil
}

// Helper methods — delegate to package-level mappers in user_role_service.go

func (s *UserSystemRoleService) mapToResponseDTOs(userSystemRoles []model.UserSystemRole) []dto.UserSystemRoleResponseDTO {
	return mapUserSystemRoleDTOs(userSystemRoles)
}

func (s *UserSystemRoleService) mapToResponseDTO(usr model.UserSystemRole) dto.UserSystemRoleResponseDTO {
	return mapUserSystemRoleDTO(usr)
}
