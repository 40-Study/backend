package dto

import (
	"time"

	"github.com/google/uuid"
)

// Ngày trong DTO nhân sự / hợp đồng / bảng công là chuỗi "YYYY-MM-DD" (tháng: "YYYY-MM"), không kèm giờ và múi giờ, để
// client không bị lệch ngày khi đổi múi giờ.

// OrgStaffCreateRequest: POST /organizations/:organization_id/staff.
type OrgStaffCreateRequest struct {
	UserID     uuid.UUID `json:"user_id"`
	Title      *string   `json:"title"`
	Department *string   `json:"department"`
	JoinedAt   *string   `json:"joined_at"`
	Status     string    `json:"status"`
	Note       *string   `json:"note"`
}

// OrgStaffUpdateRequest: PUT /organizations/:organization_id/staff/:id. Thay thế toàn bộ trường hồ sơ (trường vắng = xoá
// giá trị); user_id không đổi được. status rỗng = giữ nguyên.
type OrgStaffUpdateRequest struct {
	Title      *string `json:"title"`
	Department *string `json:"department"`
	JoinedAt   *string `json:"joined_at"`
	Status     string  `json:"status"`
	Note       *string `json:"note"`
}

type OrgStaffResponse struct {
	ID             uuid.UUID `json:"id"`
	OrganizationID uuid.UUID `json:"organization_id"`
	UserID         uuid.UUID `json:"user_id"`
	FullName       string    `json:"full_name"`
	UserName       string    `json:"user_name"`
	Email          string    `json:"email"`
	AvatarURL      *string   `json:"avatar_url,omitempty"`
	Title          *string   `json:"title,omitempty"`
	Department     *string   `json:"department,omitempty"`
	JoinedAt       *string   `json:"joined_at,omitempty"`
	Status         string    `json:"status"`
	Note           *string   `json:"note,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type OrgStaffListResponse struct {
	Items    []OrgStaffResponse `json:"items"`
	Total    int64              `json:"total"`
	Page     int                `json:"page"`
	PageSize int                `json:"page_size"`
}
