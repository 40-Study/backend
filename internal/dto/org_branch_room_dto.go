package dto

import (
	"time"

	"github.com/google/uuid"
)

// CreateOrgBranchDTO / UpdateOrgBranchDTO: POST / PUT /organizations/:organization_id/branches[/:branchId].
type CreateOrgBranchDTO struct {
	Name    string  `json:"name"`
	Address *string `json:"address"`
}

type UpdateOrgBranchDTO struct {
	Name     *string `json:"name"`
	Address  *string `json:"address"` // chuỗi rỗng = xoá địa chỉ
	IsActive *bool   `json:"is_active"`
}

// CreateOrgRoomDTO / UpdateOrgRoomDTO: POST / PUT .../branches/:branchId/rooms và PUT .../rooms/:roomId.
type CreateOrgRoomDTO struct {
	Name     string `json:"name"`
	Capacity *int   `json:"capacity"`
}

type UpdateOrgRoomDTO struct {
	Name     *string `json:"name"`
	Capacity *int    `json:"capacity"` // 0 = bỏ giới hạn sức chứa
	IsActive *bool   `json:"is_active"`
}

type OrgRoomResponseDTO struct {
	ID             uuid.UUID `json:"id"`
	OrganizationID uuid.UUID `json:"organization_id"`
	BranchID       uuid.UUID `json:"branch_id"`
	Name           string    `json:"name"`
	Capacity       *int      `json:"capacity,omitempty"`
	IsActive       bool      `json:"is_active"`
	CreatedAt      time.Time `json:"created_at"`
}

// OrgBranchResponseDTO: chi nhánh kèm các phòng (GET .../branches trả cả cây một lần).
type OrgBranchResponseDTO struct {
	ID             uuid.UUID            `json:"id"`
	OrganizationID uuid.UUID            `json:"organization_id"`
	Name           string               `json:"name"`
	Address        *string              `json:"address,omitempty"`
	IsActive       bool                 `json:"is_active"`
	CreatedAt      time.Time            `json:"created_at"`
	Rooms          []OrgRoomResponseDTO `json:"rooms"`
}
