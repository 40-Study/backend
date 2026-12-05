package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

// ErrOrgNameExists (QA8): tên tổ chức đã dùng (không phân biệt hoa thường). Mã ổn định để web hiện dưới ô tên.
var ErrOrgNameExists = apperr.ConflictCode("ERR_ORG_NAME_EXISTS", "Tên tổ chức đã tồn tại. Vui lòng chọn tên khác.")

// ErrOrgNameTooShort: tên chỉ toàn khoảng trắng (hoặc ngắn hơn 2 ký tự sau khi cắt) qua được validate min=2 nên chặn lại ở đây.
var ErrOrgNameTooShort = apperr.BadRequestCode("ERR_VALIDATION", "Tên tổ chức phải có ít nhất 2 ký tự.")

const orgNameMinRunes = 2

func trimOrgName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if len([]rune(name)) < orgNameMinRunes {
		return "", ErrOrgNameTooShort
	}
	return name, nil
}

type OrganizationServiceInterface interface {
	CreateOrganization(ctx context.Context, creatorUserID uuid.UUID, req dto.CreateOrganizationDTO) (*dto.OrganizationResponseDTO, error)
	GetOrganizationByID(ctx context.Context, id uuid.UUID) (*dto.OrganizationDetailResponseDTO, error)
	GetAllOrganizations(ctx context.Context, page, pageSize int, keyword string, status string) (*dto.OrganizationListResponseDTO, error)
	UpdateOrganization(ctx context.Context, id uuid.UUID, req dto.UpdateOrganizationDTO) (*dto.OrganizationResponseDTO, error)
	DeleteOrganization(ctx context.Context, id uuid.UUID, hardDelete bool) error
	// GetOrganizationProfile (GD0 B0d): hồ sơ tổ chức cho màn cài đặt tổ chức (ORG_PROFILE_MANAGE).
	GetOrganizationProfile(ctx context.Context, id uuid.UUID) (*dto.OrganizationProfileDTO, error)
}

// ErrOrgTimezoneInvalid (GD0 B0d): múi giờ không phải tên IANA hợp lệ.
var ErrOrgTimezoneInvalid = apperr.BadRequestCode("ERR_VALIDATION", "Múi giờ không hợp lệ (cần tên IANA, vd Asia/Ho_Chi_Minh).")

// ErrOrganizationNotFound (GD0 B0d): tổ chức không tồn tại hoặc đã xoá.
var ErrOrganizationNotFound = apperr.NotFound("Không tìm thấy tổ chức.")

// normalizeOrgTimezone: tên IANA đã cắt khoảng trắng, nạp được bằng time.LoadLocation. "Local" và chuỗi rỗng bị từ chối.
func normalizeOrgTimezone(tz string) (string, error) {
	tz = strings.TrimSpace(tz)
	if tz == "" || tz == "Local" {
		return "", ErrOrgTimezoneInvalid
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return "", ErrOrgTimezoneInvalid
	}
	return tz, nil
}

type OrganizationService struct {
	repo repository.OrganizationRepositoryInterface
}

func NewOrganizationService(repo repository.OrganizationRepositoryInterface) *OrganizationService {
	return &OrganizationService{repo: repo}
}

// CreateOrganization (M-01/23a, review vòng 1): TRƯỚC ĐÂY chỉ INSERT bản ghi Organization,
// không cấp role nào cho người tạo. PUT/DELETE /organizations/:id yêu cầu ORG_ROLES_MANAGE
// VÀ active_org_id khớp org đó (RequireOrgPermission, organization_router.go) — một TEACHER
// (có permission ORG_CREATE) tạo xong tổ chức thì KHÔNG sửa/xóa được chính nó, vì không có
// cách nào tự cấp org role cho mình (route cấp org role đòi hỏi ORG_MEMBERS_MANAGE, mà chưa
// ai có permission đó trong tổ chức vừa tạo — vòng lặp chết, chỉ SYSTEM_ADMIN gỡ được).
//
// Sửa: trong CÙNG một transaction với việc tạo Organization, tìm-hoặc-tạo một Role tên
// "ORG_OWNER" RIÊNG cho tổ chức này (bảng "roles", OrganizationID = org mới, PHÂN BIỆT với
// SystemRole "ORG_OWNER" toàn cục dùng cho luồng B-01/self-service — hai bảng khác nhau: role
// tổ chức này chỉ có hiệu lực khi active_org_id khớp, không cấp quyền toàn hệ thống), gán đúng
// bộ permission của ORG_OWNER (SSOT data/permissions/org_owner_permissions.json), rồi tạo UserOrganizationRole cho người tạo.
// Người tạo cần chuyển active_org_id sang tổ chức mới (SwitchOrg/SelectOrg, luồng đã có sẵn)
// để permission có hiệu lực — không cần sửa gì thêm ở đó.
func (s *OrganizationService) CreateOrganization(ctx context.Context, creatorUserID uuid.UUID, req dto.CreateOrganizationDTO) (*dto.OrganizationResponseDTO, error) {
	// QA8 review L4: "Trung tâm A " và "Trung tâm A" là cùng một tên.
	name, err := trimOrgName(req.Name)
	if err != nil {
		return nil, err
	}
	req.Name = name
	existing, err := s.repo.GetOrganizationByName(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, ErrOrgNameExists
	}

	org := &model.Organization{
		Name: req.Name,
	}
	if req.Description != "" {
		org.Description.String = req.Description
		org.Description.Valid = true
	}

	err = s.repo.WithTransaction(ctx, func(tx *gorm.DB) error {
		if err := tx.Create(org).Error; err != nil {
			return err
		}

		// QA-C-01 + GD0: tạo đủ bộ vai mặc định (ORG_OWNER đủ quyền tổ chức, ORG_ADMIN, ORG_ACADEMIC, ORG_ACCOUNTANT,
		// ORG_TEACHER, ORG_STUDENT) bằng cùng đường code với backfill lúc khởi động. Xem repository/default_org_roles.go.
		if _, err := repository.EnsureDefaultOrgRoles(tx, org.ID); err != nil {
			return err
		}
		var ownerRole model.Role
		if err := tx.Where("name = ? AND organization_id = ?", repository.OrgOwnerRoleName, org.ID).
			First(&ownerRole).Error; err != nil {
			return err
		}

		uor := &model.UserOrganizationRole{
			UserID:         creatorUserID,
			RoleID:         ownerRole.ID,
			OrganizationID: org.ID,
			GrantedAt:      time.Now(),
			GrantedBy:      &creatorUserID,
			Status:         model.UserOrgRoleStatusActive,
		}
		return tx.Create(uor).Error
	})
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrOrgNameExists // hai request đồng thời cùng tên
		}
		return nil, err
	}

	return toOrganizationResponseDTO(org), nil
}

func (s *OrganizationService) GetOrganizationByID(ctx context.Context, id uuid.UUID) (*dto.OrganizationDetailResponseDTO, error) {
	org, err := s.repo.GetOrganizationWithRoles(ctx, id)
	if err != nil {
		return nil, err
	}
	if org == nil {
		return nil, errors.New("organization not found")
	}

	return toOrganizationDetailResponseDTO(org), nil
}

func (s *OrganizationService) GetAllOrganizations(ctx context.Context, page, pageSize int, keyword string, status string) (*dto.OrganizationListResponseDTO, error) {
	if page < 1 {
		page = 1
	}
	pageSize = utils.ClampPageSize(pageSize, 20, 100)

	orgs, total, err := s.repo.GetAllOrganizations(ctx, page, pageSize, keyword, status)
	if err != nil {
		return nil, err
	}

	orgDTOs := make([]dto.OrganizationResponseDTO, len(orgs))
	for i, org := range orgs {
		orgDTOs[i] = *toOrganizationResponseDTO(&org)
	}

	return &dto.OrganizationListResponseDTO{
		Organizations: orgDTOs,
		Total:         total,
		Page:          page,
		PageSize:      pageSize,
	}, nil
}

func (s *OrganizationService) UpdateOrganization(ctx context.Context, id uuid.UUID, req dto.UpdateOrganizationDTO) (*dto.OrganizationResponseDTO, error) {
	org, err := s.repo.GetOrganizationByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if org == nil {
		return nil, errors.New("organization not found")
	}

	if req.Name != nil {
		trimmed, err := trimOrgName(*req.Name)
		if err != nil {
			return nil, err
		}
		req.Name = &trimmed
		existing, err := s.repo.GetOrganizationByName(ctx, *req.Name)
		if err != nil {
			return nil, err
		}
		if existing != nil && existing.ID != id {
			return nil, ErrOrgNameExists
		}
		org.Name = *req.Name
	}

	if req.Description != nil {
		org.Description.String = *req.Description
		org.Description.Valid = true
	}

	if req.Timezone != nil {
		tz, err := normalizeOrgTimezone(*req.Timezone)
		if err != nil {
			return nil, err
		}
		org.Timezone = &tz
	}

	if err := s.repo.UpdateOrganization(ctx, org); err != nil {
		if isUniqueViolation(err) {
			return nil, ErrOrgNameExists
		}
		return nil, err
	}

	return toOrganizationResponseDTO(org), nil
}

func (s *OrganizationService) DeleteOrganization(ctx context.Context, id uuid.UUID, hardDelete bool) error {
	org, err := s.repo.GetOrganizationByID(ctx, id)
	if err != nil {
		return err
	}
	if org == nil {
		return errors.New("organization not found")
	}

	// QA-C-20 (261110): KHÔNG tăng user_version của thành viên. Bản cũ (QA3-02) tăng user_version để token đang chọn
	// tổ chức này hết hiệu lực, nhưng user_version là khoá "đăng xuất mọi nơi": mọi access token VÀ refresh token của
	// người đó trên mọi thiết bị bị từ chối, nên admin vừa xoá tổ chức mình tạo (tự thành chủ) văng ra /login ngay.
	// Không cần cho bảo mật: quyền của org role được tính lại từ DB ở MỖI request (PermissionChecker.
	// resolveOrgRolePermissions, không có cache quyền), mà repo đã gỡ user_organization_roles (xoá mềm) hoặc xoá vai
	// (xoá cứng) trong cùng transaction, nên token còn mang active_org_id của tổ chức đã xoá không được quyền tổ chức
	// nào nữa. Claim active_role chỉ dùng cho giao diện/giới hạn theo vai, không cấp quyền tổ chức.
	if err := s.repo.DeleteOrganization(ctx, id, hardDelete); err != nil {
		if errors.Is(err, repository.ErrOrgWalletHasLedger) {
			return ErrOrgHardDeleteHasWallet
		}
		return err
	}
	return nil
}

// ErrOrgHardDeleteHasWallet: xoá cứng bị từ chối vì tổ chức đã có bút toán ví doanh thu (xoá mềm vẫn được).
var ErrOrgHardDeleteHasWallet = apperr.ConflictCode("ERR_ORG_HAS_WALLET",
	"Tổ chức đã có giao dịch trong ví doanh thu nên không xoá cứng được. Hãy xoá mềm tổ chức.")

func (s *OrganizationService) GetOrganizationProfile(ctx context.Context, id uuid.UUID) (*dto.OrganizationProfileDTO, error) {
	org, err := s.repo.GetOrganizationByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if org == nil {
		return nil, ErrOrganizationNotFound
	}
	r := toOrganizationResponseDTO(org)
	return &dto.OrganizationProfileDTO{ID: r.ID, Name: r.Name, Description: r.Description, Status: r.Status,
		Timezone: r.Timezone, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}, nil
}

// ============ Helper Methods ============

func toOrganizationResponseDTO(org *model.Organization) *dto.OrganizationResponseDTO {
	var desc *string
	if org.Description.Valid {
		desc = &org.Description.String
	}

	return &dto.OrganizationResponseDTO{
		ID:          org.ID,
		Name:        org.Name,
		Description: desc,
		Status:      org.Status,
		Timezone:    org.Timezone,
		CreatedAt:   utils.FormatTimestamp(org.CreatedAt),
		UpdatedAt:   utils.FormatTimestamp(org.UpdatedAt),
	}
}

func toOrganizationDetailResponseDTO(org *model.Organization) *dto.OrganizationDetailResponseDTO {
	var desc *string
	if org.Description.Valid {
		desc = &org.Description.String
	}

	roleDTOs := make([]dto.RoleResponseDTO, len(org.Roles))
	for i, role := range org.Roles {
		roleDTOs[i] = *toRoleResponseDTO(&role)
	}

	return &dto.OrganizationDetailResponseDTO{
		ID:          org.ID,
		Name:        org.Name,
		Description: desc,
		Status:      org.Status,
		Roles:       roleDTOs,
		CreatedAt:   utils.FormatTimestamp(org.CreatedAt),
		UpdatedAt:   utils.FormatTimestamp(org.UpdatedAt),
	}
}
