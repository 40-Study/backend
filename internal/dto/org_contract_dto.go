package dto

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// OrgContractRequest: POST (staff_profile_id bắt buộc) / PUT (staff_profile_id bị bỏ qua) hợp đồng. Amount là lương tháng
// hoặc đơn giá một buổi (VND), RevenueSharePercent chỉ dùng khi pay_scheme = revenue_share.
type OrgContractRequest struct {
	StaffProfileID      uuid.UUID       `json:"staff_profile_id"`
	ContractType        string          `json:"contract_type"`
	StartDate           string          `json:"start_date"`
	EndDate             *string         `json:"end_date"`
	PayScheme           string          `json:"pay_scheme"`
	Amount              decimal.Decimal `json:"amount"`
	RevenueSharePercent decimal.Decimal `json:"revenue_share_percent"`
	Note                *string         `json:"note"`
}

// OrgContractResponse: ExpiryState = none (không hạn) | ok | expiring_soon (còn <= OrgContractExpiringDays ngày) | expired |
// terminated. Hợp đồng đã chấm dứt không còn cảnh báo.
type OrgContractResponse struct {
	ID                  uuid.UUID       `json:"id"`
	OrganizationID      uuid.UUID       `json:"organization_id"`
	StaffProfileID      uuid.UUID       `json:"staff_profile_id"`
	UserID              uuid.UUID       `json:"user_id"`
	StaffName           string          `json:"staff_name"`
	ContractType        string          `json:"contract_type"`
	StartDate           string          `json:"start_date"`
	EndDate             *string         `json:"end_date,omitempty"`
	PayScheme           string          `json:"pay_scheme"`
	Amount              decimal.Decimal `json:"amount"`
	RevenueSharePercent decimal.Decimal `json:"revenue_share_percent"`
	Status              string          `json:"status"`
	TerminatedAt        *time.Time      `json:"terminated_at,omitempty"`
	ExpiryState         string          `json:"expiry_state"`
	DaysUntilExpiry     *int            `json:"days_until_expiry,omitempty"`
	HasFile             bool            `json:"has_file"`
	FileName            *string         `json:"file_name,omitempty"`
	FileSizeBytes       *int64          `json:"file_size_bytes,omitempty"`
	Note                *string         `json:"note,omitempty"`
	CreatedAt           time.Time       `json:"created_at"`
	UpdatedAt           time.Time       `json:"updated_at"`
}

type OrgContractListResponse struct {
	Items    []OrgContractResponse `json:"items"`
	Total    int64                 `json:"total"`
	Page     int                   `json:"page"`
	PageSize int                   `json:"page_size"`
}

// OrgContractSummary: số hợp đồng cần chú ý cho thẻ tổng quan.
type OrgContractSummary struct {
	ExpiringSoon int64 `json:"expiring_soon"`
	Expired      int64 `json:"expired"`
	Active       int64 `json:"active"`
	WindowDays   int   `json:"window_days"`
}

// OrgContractFileURL: link tải ký sẵn (hết hạn ngắn); lấy lại bằng cách gọi lại endpoint.
type OrgContractFileURL struct {
	URL          string    `json:"url"`
	URLExpiresAt time.Time `json:"url_expires_at"`
	FileName     string    `json:"file_name"`
}
