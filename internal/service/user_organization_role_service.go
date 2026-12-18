package service

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

type UserOrganizationRoleServiceInterface interface {
	GetMyOrgRoles(ctx context.Context, userID uuid.UUID, orgID *uuid.UUID) ([]dto.UserOrgRoleResponseDTO, error)
	GetUserOrgRoles(ctx context.Context, userID uuid.UUID, status string, activeOrgID *uuid.UUID, isAdmin bool) ([]dto.UserOrgRoleResponseDTO, error)
	AssignOrgRolesToUser(ctx context.Context, userID uuid.UUID, req dto.AssignOrgRolesToUserDTO, grantedBy uuid.UUID, activeOrgID *uuid.UUID, isAdmin bool) ([]dto.UserOrgRoleResponseDTO, error)
	RevokeOrgRoleFromUser(ctx context.Context, userID, orgRoleID, revokedBy uuid.UUID, activeOrgID *uuid.UUID, isAdmin bool) error
	GetUsersWithOrgRoleByRoleID(ctx context.Context, roleID uuid.UUID, page, pageSize int, status string, activeOrgID *uuid.UUID, isAdmin bool) (*dto.UserOrgRoleListResponseDTO, error)
	GetOrganizationMembers(ctx context.Context, organizationID uuid.UUID, page, pageSize int, status string) (*dto.UserOrgRoleListResponseDTO, error)
	GetUsersWithOrgRole(ctx context.Context, roleID, organizationID uuid.UUID, page, pageSize int, status string) (*dto.UsersWithOrgRoleResponseDTO, error)
	// LookupUserByEmail (QA-C-01): tra một user đang hoạt động theo email chính xác (trim, không phân biệt hoa thường).
	LookupUserByEmail(ctx context.Context, email string) (*dto.OrgUserLookupDTO, error)
	// QA4-A02: metadata nhật ký cho gán / thu hồi vai trò tổ chức (user_org_role_audit_meta.go).
	OrgMemberAuditMeta(ctx context.Context, targetUserID, organizationID uuid.UUID, roleIDs []uuid.UUID) (map[string]any, error)
	OrgAssignmentAuditMeta(ctx context.Context, assignmentID uuid.UUID) (map[string]any, error)
	// AssignmentOrganizationID (GD0 B0c): tổ chức của một bản gán (nil, nil khi không có). CHỈ để gắn organization_id
	// cho dòng nhật ký thu hồi, không phải kiểm tra quyền.
	AssignmentOrganizationID(ctx context.Context, assignmentID uuid.UUID) (*uuid.UUID, error)
}

// ErrLookupEmailInvalid / ErrLookupUserNotFound (QA-C-01): handler trả 400 INVALID_EMAIL / 404 USER_NOT_FOUND.
var (
	ErrLookupEmailInvalid = errors.New("a valid email is required")
	ErrLookupUserNotFound = errors.New("no active user with this email")
)

// ErrOrgRoleForbidden (H-01 residual, review vòng 1): route POST/DELETE
// "/users/:user_id/org-roles" chỉ có :user_id trên URL, organization_id nằm trong BODY
// (AssignOrgRolesToUserDTO) nên router không thể dùng RequireOrgPermission (middleware đó
// đọc org từ path param). Trước fix, route chỉ gate bằng permission "ORG_MEMBERS_MANAGE"
// (không so active_org_id) — một ORG_OWNER của tổ chức A gán/gỡ được org role cho user ở
// tổ chức B miễn org B cũng thấy ORG_OWNER đó có permission ORG_MEMBERS_MANAGE (permission
// hệ thống không gắn theo tổ chức cụ thể). Chặn ở tầng service: so req.OrganizationID (hoặc
// organization_id của bản ghi đang thao tác) với active_org_id trong JWT; SYSTEM_ADMIN
// (isAdmin=true, đã xác định qua SYSTEM_SETTINGS_MANAGE) được bỏ qua.
var ErrOrgRoleForbidden = errors.New("forbidden: organization does not match your active organization")

// ErrOrgRoleAlreadyAssigned (QA3-22): gán lại vai trò tổ chức đang active cho user. Trước đây trả 409 nhưng thông báo
// tiếng Anh thô ("roles already assigned to user: [..]"). Handler trả 409 ORG_ROLE_ALREADY_ASSIGNED, tên vai trò nối sau.
var ErrOrgRoleAlreadyAssigned = errors.New("Vai trò đã được gán cho người dùng này")

// requireOrgMatch (H-01 residual): admin bỏ qua kiểm tra; còn lại bắt buộc targetOrgID khớp
// đúng activeOrgID trong JWT.
func requireOrgMatch(targetOrgID uuid.UUID, activeOrgID *uuid.UUID, isAdmin bool) error {
	if isAdmin {
		return nil
	}
	if activeOrgID == nil || targetOrgID != *activeOrgID {
		return ErrOrgRoleForbidden
	}
	return nil
}

type UserOrganizationRoleService struct {
	repo        repository.UserOrganizationRoleRepositoryInterface
	userRepo    repository.UserRepositoryInterface
	roleRepo    repository.RoleRepositoryInterface
	orgRepo     repository.OrganizationRepositoryInterface
	redisClient *redis.Client
	notifier    OrgMemberNotifier
}

func NewUserOrganizationRoleService(
	repo repository.UserOrganizationRoleRepositoryInterface,
	userRepo repository.UserRepositoryInterface,
	roleRepo repository.RoleRepositoryInterface,
	orgRepo repository.OrganizationRepositoryInterface,
	redisClient *redis.Client,
) *UserOrganizationRoleService {
	return &UserOrganizationRoleService{
		repo:        repo,
		userRepo:    userRepo,
		roleRepo:    roleRepo,
		orgRepo:     orgRepo,
		redisClient: redisClient,
	}
}

// GetMyOrgRoles lay organization roles cua chinh minh
func (s *UserOrganizationRoleService) GetMyOrgRoles(ctx context.Context, userID uuid.UUID, orgID *uuid.UUID) ([]dto.UserOrgRoleResponseDTO, error) {
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, errors.New("user not found")
	}

	var userOrgRoles []model.UserOrganizationRole

	if orgID != nil {
		userOrgRoles, err = s.repo.FindByUserAndOrganization(ctx, userID, *orgID, model.UserOrgRoleStatusActive)
	} else {
		userOrgRoles, err = s.repo.FindByUserIDWithDetails(ctx, userID, model.UserOrgRoleStatusActive)
	}

	if err != nil {
		return nil, err
	}

	result := make([]dto.UserOrgRoleResponseDTO, len(userOrgRoles))
	for i, uor := range userOrgRoles {
		result[i] = *toUserOrgRoleResponseDTO(&uor)
	}

	return result, nil
}

// GetUserOrgRoles lay organization roles cua mot user.
// S6: người không phải admin chỉ thấy vai trò của user đó TRONG tổ chức đang active của mình — trước đây
// ai có ORG_MEMBERS_MANAGE ở tổ chức A cũng xem được mọi vai trò của bất kỳ user nào ở MỌI tổ chức.
func (s *UserOrganizationRoleService) GetUserOrgRoles(ctx context.Context, userID uuid.UUID, status string, activeOrgID *uuid.UUID, isAdmin bool) ([]dto.UserOrgRoleResponseDTO, error) {
	if !isAdmin && activeOrgID == nil {
		return nil, ErrOrgRoleForbidden
	}

	// Kiem tra user ton tai
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, errors.New("user not found")
	}

	userOrgRoles, err := s.repo.FindByUserIDWithDetails(ctx, userID, status)
	if err != nil {
		return nil, err
	}

	result := make([]dto.UserOrgRoleResponseDTO, 0, len(userOrgRoles))
	for _, uor := range userOrgRoles {
		if !isAdmin && uor.OrganizationID != *activeOrgID {
			continue
		}
		result = append(result, *toUserOrgRoleResponseDTO(&uor))
	}

	return result, nil
}

// ErrUseOwnershipTransfer (GD0): gán/gỡ vai ORG_OWNER qua API thành viên chỉ dành cho quản trị hệ thống.
var ErrUseOwnershipTransfer = apperr.ForbiddenCode("USE_OWNERSHIP_TRANSFER", "Không thể gán hoặc gỡ vai Chủ tổ chức tại đây. Hãy dùng chức năng chuyển quyền sở hữu tổ chức.")

// ErrLastOrgOwner (GD0): thao tác sẽ để tổ chức còn hoạt động không còn chủ tổ chức nào.
var ErrLastOrgOwner = apperr.ConflictCode("LAST_ORG_OWNER", "Đây là chủ tổ chức cuối cùng của tổ chức. Hãy chuyển quyền sở hữu cho người khác trước.")

// AssignOrgRolesToUser gan organization roles cho user
func (s *UserOrganizationRoleService) AssignOrgRolesToUser(ctx context.Context, userID uuid.UUID, req dto.AssignOrgRolesToUserDTO, grantedBy uuid.UUID, activeOrgID *uuid.UUID, isAdmin bool) ([]dto.UserOrgRoleResponseDTO, error) {
	// H-01 residual: organization_id đến từ body, không phải URL -> so với active_org_id ở đây.
	if err := requireOrgMatch(req.OrganizationID, activeOrgID, isAdmin); err != nil {
		return nil, err
	}

	// Kiem tra user ton tai
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, errors.New("user not found")
	}

	// Kiem tra organization ton tai
	org, err := s.orgRepo.GetOrganizationByID(ctx, req.OrganizationID)
	if err != nil {
		return nil, err
	}
	if org == nil {
		return nil, errors.New("organization not found")
	}

	// Validate cac roles ton tai va active va thuoc organization
	validRoles, err := s.roleRepo.GetRoleByIDs(ctx, req.RoleIDs)
	if err != nil {
		return nil, err
	}
	if len(validRoles) != len(req.RoleIDs) {
		return nil, errors.New("one or more roles not found")
	}

	for _, role := range validRoles {
		// GD0: trao quyền chủ tổ chức qua API thành viên chỉ dành cho quản trị hệ thống; chủ tổ chức chuyển quyền bằng luồng
		// chuyển quyền sở hữu (B0d). Nếu không, ai có ORG_MEMBERS_MANAGE (gồm ORG_ADMIN) tự biến mình/người khác thành chủ.
		if !isAdmin && isOrgOwnerRole(&role) {
			return nil, ErrUseOwnershipTransfer
		}
		if role.Status != "active" {
			return nil, errors.New("role is not active: " + role.Name)
		}
		// S6: role KHÔNG thuộc tổ chức nào (organization_id NULL) cũng bị từ chối — trước đây điều kiện
		// chỉ chặn role của tổ chức KHÁC nên role NULL gán được vào mọi tổ chức.
		if role.OrganizationID == nil || *role.OrganizationID != req.OrganizationID {
			return nil, errors.New("role does not belong to this organization: " + role.Name)
		}
	}

	// Load cac mapping hien co trong 1 query
	existingMappings, err := s.repo.FindByUserAndRoleIDsInOrg(ctx, userID, req.OrganizationID, req.RoleIDs)
	if err != nil {
		return nil, err
	}

	// Tao map de lookup O(1)
	existingMap := make(map[uuid.UUID]*model.UserOrganizationRole, len(existingMappings))
	for i := range existingMappings {
		existingMap[existingMappings[i].RoleID] = &existingMappings[i]
	}

	// Xu ly roles: reactivate inactive, error neu active, collect new
	var rolesToAssign []model.UserOrganizationRole
	var rolesToReactivate []*model.UserOrganizationRole
	var alreadyActiveRoles []string
	var grantedRoleNames []string
	now := time.Now()

	for _, role := range validRoles {
		existing, exists := existingMap[role.ID]

		if exists {
			if existing.Status == model.UserOrgRoleStatusInactive {
				existing.Status = model.UserOrgRoleStatusActive
				existing.GrantedAt = now
				existing.GrantedBy = &grantedBy
				existing.Notes = req.Notes
				existing.RevokedAt = nil
				existing.RevokedBy = nil
				rolesToReactivate = append(rolesToReactivate, existing)
				grantedRoleNames = append(grantedRoleNames, role.Name)
			} else {
				alreadyActiveRoles = append(alreadyActiveRoles, role.Name)
			}
			continue
		}

		rolesToAssign = append(rolesToAssign, model.UserOrganizationRole{
			UserID:         userID,
			RoleID:         role.ID,
			OrganizationID: req.OrganizationID,
			GrantedAt:      now,
			GrantedBy:      &grantedBy,
			Notes:          req.Notes,
			Status:         model.UserOrgRoleStatusActive,
		})
		grantedRoleNames = append(grantedRoleNames, role.Name)
	}

	// Tra loi neu co role da active
	if len(alreadyActiveRoles) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrOrgRoleAlreadyAssigned, strings.Join(alreadyActiveRoles, ", "))
	}

	// Thuc hien trong transaction
	if len(rolesToReactivate) > 0 || len(rolesToAssign) > 0 {
		wasMember := s.wasActiveOrgMember(ctx, userID, grantedBy, req.OrganizationID)
		if err := s.repo.AssignRolesWithTx(ctx, rolesToReactivate, rolesToAssign); err != nil {
			// Hai yêu cầu gán cùng lúc: yêu cầu thua đụng unique idx_uor_user_role_org, cùng ý nghĩa "đã được gán".
			if isUniqueViolation(err) {
				return nil, ErrOrgRoleAlreadyAssigned
			}
			return nil, err
		}
		s.notifyOrgRolesGranted(org, userID, grantedBy, grantedRoleNames, wasMember)
	}

	// Tra ve danh sach moi
	created, err := s.repo.FindByUserAndOrganization(ctx, userID, req.OrganizationID, model.UserOrgRoleStatusActive)
	if err != nil {
		return nil, err
	}

	result := make([]dto.UserOrgRoleResponseDTO, len(created))
	for i, uor := range created {
		result[i] = *toUserOrgRoleResponseDTO(&uor)
	}

	return result, nil
}

// RevokeOrgRoleFromUser thu hoi organization role tu user
// Security: Increments user_version to invalidate existing JWT tokens immediately
func (s *UserOrganizationRoleService) RevokeOrgRoleFromUser(ctx context.Context, userID, orgRoleID, revokedBy uuid.UUID, activeOrgID *uuid.UUID, isAdmin bool) error {
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if user == nil {
		return errors.New("user not found")
	}

	userOrgRole, err := s.repo.FindByID(ctx, orgRoleID)
	if err != nil {
		return err
	}
	if userOrgRole == nil {
		return errors.New("organization role assignment not found")
	}

	if userOrgRole.UserID != userID {
		return errors.New("role assignment does not belong to this user")
	}

	// H-01 residual: :org_role_id trên URL không mang organization_id -> so
	// userOrgRole.OrganizationID (đọc được sau khi FindByID) với active_org_id.
	if err := requireOrgMatch(userOrgRole.OrganizationID, activeOrgID, isAdmin); err != nil {
		return err
	}

	if userOrgRole.Status == model.UserOrgRoleStatusInactive {
		return errors.New("organization role already inactive for this user")
	}

	// GD0: gỡ quyền chủ tổ chức qua API thành viên chỉ dành cho quản trị hệ thống (xem AssignOrgRolesToUser).
	role, err := s.roleRepo.GetRoleByIDIncludingDeleted(ctx, userOrgRole.RoleID)
	if err != nil {
		return err
	}
	if role != nil && isOrgOwnerRole(role) && !isAdmin {
		return ErrUseOwnershipTransfer
	}

	// Thu hồi; chủ tổ chức cuối cùng của tổ chức còn sống thì không gỡ được, kể cả quản trị hệ thống (409 LAST_ORG_OWNER).
	if err := s.repo.RevokeGuardingLastOwner(ctx, orgRoleID, &revokedBy); err != nil {
		if errors.Is(err, repository.ErrLastOrgOwner) {
			return ErrLastOrgOwner
		}
		return err
	}

	// Security: Increment user_version to invalidate all existing tokens
	// This forces user to re-login with updated roles
	if s.redisClient != nil {
		userVersionKey := constants.KeyUserVersion(userID.String())
		s.redisClient.Incr(ctx, userVersionKey)
	}

	return nil
}

// GetUsersWithOrgRoleByRoleID lay users theo organization role
func (s *UserOrganizationRoleService) GetUsersWithOrgRoleByRoleID(ctx context.Context, roleID uuid.UUID, page, pageSize int, status string, activeOrgID *uuid.UUID, isAdmin bool) (*dto.UserOrgRoleListResponseDTO, error) {
	if page < 1 {
		page = 1
	}
	pageSize = utils.ClampPageSize(pageSize, 20, 100)

	role, err := s.roleRepo.GetRoleByID(ctx, roleID)
	if err != nil {
		return nil, err
	}
	if role == nil {
		return nil, errors.New("organization role not found")
	}
	// S6: role phải thuộc tổ chức đang active của người gọi (admin thì không giới hạn).
	if err := requireRoleOrgMatch(role, activeOrgID, isAdmin); err != nil {
		return nil, err
	}

	userOrgRoles, total, err := s.repo.FindByRoleID(ctx, roleID, page, pageSize, status)
	if err != nil {
		return nil, err
	}

	result := make([]dto.UserOrgRoleResponseDTO, len(userOrgRoles))
	for i, uor := range userOrgRoles {
		result[i] = *toUserOrgRoleResponseDTO(&uor)
	}

	return &dto.UserOrgRoleListResponseDTO{
		UserOrgRoles: result,
		Total:        total,
		Page:         page,
		PageSize:     pageSize,
	}, nil
}

// GetOrganizationMembers lay thanh vien cua organization
func (s *UserOrganizationRoleService) GetOrganizationMembers(ctx context.Context, organizationID uuid.UUID, page, pageSize int, status string) (*dto.UserOrgRoleListResponseDTO, error) {
	if page < 1 {
		page = 1
	}
	pageSize = utils.ClampPageSize(pageSize, 20, 100)

	// Kiem tra organization ton tai
	org, err := s.orgRepo.GetOrganizationByID(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	if org == nil {
		return nil, errors.New("organization not found")
	}

	userOrgRoles, total, err := s.repo.FindByOrganizationID(ctx, organizationID, page, pageSize, status)
	if err != nil {
		return nil, err
	}

	result := make([]dto.UserOrgRoleResponseDTO, len(userOrgRoles))
	for i, uor := range userOrgRoles {
		result[i] = *toUserOrgRoleResponseDTO(&uor)
	}

	return &dto.UserOrgRoleListResponseDTO{
		UserOrgRoles: result,
		Total:        total,
		Page:         page,
		PageSize:     pageSize,
	}, nil
}

// GetUsersWithOrgRole lay users theo role trong organization
func (s *UserOrganizationRoleService) GetUsersWithOrgRole(ctx context.Context, roleID, organizationID uuid.UUID, page, pageSize int, status string) (*dto.UsersWithOrgRoleResponseDTO, error) {
	if page < 1 {
		page = 1
	}
	pageSize = utils.ClampPageSize(pageSize, 20, 100)

	// Kiem tra organization ton tai
	org, err := s.orgRepo.GetOrganizationByID(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	if org == nil {
		return nil, errors.New("organization not found")
	}

	// Kiem tra role ton tai
	role, err := s.roleRepo.GetRoleByID(ctx, roleID)
	if err != nil {
		return nil, err
	}
	if role == nil {
		return nil, errors.New("role not found")
	}

	// Query voi ca role_id va organization_id
	userOrgRoles, total, err := s.repo.FindByRoleIDAndOrgID(ctx, roleID, organizationID, page, pageSize, status)
	if err != nil {
		return nil, err
	}

	users := make([]dto.UserWithOrgRolesResponseDTO, len(userOrgRoles))
	for i, uor := range userOrgRoles {
		users[i] = dto.UserWithOrgRolesResponseDTO{
			UserID:   uor.UserID,
			Username: uor.User.UserName,
			Email:    uor.User.Email,
			OrgRoles: []dto.UserOrgRoleResponseDTO{*toUserOrgRoleResponseDTO(&uor)},
		}
	}

	return &dto.UsersWithOrgRoleResponseDTO{
		RoleID:         roleID,
		RoleName:       role.Name,
		OrganizationID: organizationID,
		Users:          users,
		Total:          total,
		Page:           page,
		PageSize:       pageSize,
	}, nil
}

// Helper

// toUserOrgRoleResponseDTO — delegate to package-level mapper in user_role_service.go
func toUserOrgRoleResponseDTO(uor *model.UserOrganizationRole) *dto.UserOrgRoleResponseDTO {
	result := &dto.UserOrgRoleResponseDTO{
		ID:             uor.ID,
		UserID:         uor.UserID,
		RoleID:         uor.RoleID,
		OrganizationID: uor.OrganizationID,
		GrantedAt:      utils.FormatTimestamp(uor.GrantedAt),
		GrantedBy:      uor.GrantedBy,
		Notes:          uor.Notes,
		Status:         uor.Status,
		RevokedBy:      uor.RevokedBy,
		RevokedAt:      utils.FormatTimestampPtr(uor.RevokedAt),
		CreatedAt:      utils.FormatTimestamp(uor.CreatedAt),
		UpdatedAt:      utils.FormatTimestamp(uor.UpdatedAt),
	}

	if uor.Role != nil {
		var desc *string
		if uor.Role.Description.Valid {
			desc = &uor.Role.Description.String
		}
		result.Role = &dto.OrgRoleResponseDTO{
			ID:          uor.Role.ID,
			Name:        uor.Role.Name,
			Description: desc,
			Status:      uor.Role.Status,
		}
	}

	if uor.User != nil {
		result.User = &dto.OrgMemberUserDTO{
			ID:        uor.User.ID,
			UserName:  uor.User.UserName,
			FullName:  uor.User.FullName,
			Email:     uor.User.Email,
			AvatarURL: uor.User.AvatarURL,
		}
	}

	if uor.Organization != nil {
		result.Organization = &dto.OrgInfoResponseDTO{
			ID:   uor.Organization.ID,
			Name: uor.Organization.Name,
		}
	}

	return result
}

// LookupUserByEmail: chỉ khớp CẢ email (không tìm theo một phần chuỗi) để route không thành công cụ liệt kê người dùng;
// người gọi phải biết sẵn email. Chuỗi kiểu "Tên <a@b.c>" hay có khoảng trắng bên trong bị coi là sai định dạng.
func (s *UserOrganizationRoleService) LookupUserByEmail(ctx context.Context, email string) (*dto.OrgUserLookupDTO, error) {
	email = strings.TrimSpace(email)
	addr, err := mail.ParseAddress(email)
	if email == "" || err != nil || addr.Address != email || addr.Name != "" {
		return nil, ErrLookupEmailInvalid
	}
	user, err := s.userRepo.FindActiveUserByEmailCI(ctx, email)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrLookupUserNotFound
	}
	return &dto.OrgUserLookupDTO{ID: user.ID, UserName: user.UserName, FullName: user.FullName, AvatarURL: user.AvatarURL, Email: user.Email}, nil
}
