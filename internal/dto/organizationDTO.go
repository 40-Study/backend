package dto

import "github.com/google/uuid"

type CreateOrganizationDTO struct {
	Name        string `json:"name" validate:"required,min=2,max=100"`
	Description string `json:"description" validate:"max=500"`
}

// UpdateOrganizationDTO: hồ sơ tổ chức sửa được (PUT /organizations/:id, ORG_PROFILE_MANAGE). Trạng thái tổ chức, phí sàn
// và các trường khác KHÔNG có ở đây: gửi kèm bị bỏ qua (kể cả quản trị hệ thống).
type UpdateOrganizationDTO struct {
	Name        *string `json:"name" validate:"omitempty,min=2,max=100"`
	Description *string `json:"description" validate:"omitempty,max=500"`
	// Timezone: tên múi giờ IANA (vd Asia/Ho_Chi_Minh), GD0 B0d.
	Timezone *string `json:"timezone" validate:"omitempty,max=50"`
}

// OrganizationProfileDTO: GET /organizations/:id/profile (GD0 B0d).
type OrganizationProfileDTO struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description *string   `json:"description,omitempty"`
	Status      string    `json:"status"`
	Timezone    *string   `json:"timezone,omitempty"`
	CreatedAt   string    `json:"created_at"`
	UpdatedAt   string    `json:"updated_at"`
}

type OrganizationResponseDTO struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description *string   `json:"description,omitempty"`
	Status      string    `json:"status"`
	Timezone    *string   `json:"timezone,omitempty"`
	CreatedAt   string    `json:"created_at"`
	UpdatedAt   string    `json:"updated_at"`
}

type OrganizationDetailResponseDTO struct {
	ID          uuid.UUID         `json:"id"`
	Name        string            `json:"name"`
	Description *string           `json:"description,omitempty"`
	Status      string            `json:"status"`
	Roles       []RoleResponseDTO `json:"roles"`
	CreatedAt   string            `json:"created_at"`
	UpdatedAt   string            `json:"updated_at"`
}

type OrganizationListResponseDTO struct {
	Organizations []OrganizationResponseDTO `json:"organizations"`
	Total         int64                     `json:"total"`
	Page          int                       `json:"page"`
	PageSize      int                       `json:"page_size"`
}
