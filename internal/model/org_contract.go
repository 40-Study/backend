package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// Loại hợp đồng: cơ hữu / thỉnh giảng / cộng tác viên.
const (
	OrgContractFullTime     = "full_time"
	OrgContractVisiting     = "visiting"
	OrgContractCollaborator = "collaborator"
)

var OrgContractTypes = []string{OrgContractFullTime, OrgContractVisiting, OrgContractCollaborator}

// Cách trả công: lương tháng / theo buổi / % doanh thu.
const (
	OrgPayMonthlySalary = "monthly_salary"
	OrgPayPerSession    = "per_session"
	OrgPayRevenueShare  = "revenue_share"
)

var OrgPaySchemes = []string{OrgPayMonthlySalary, OrgPayPerSession, OrgPayRevenueShare}

// Trạng thái hợp đồng. "Sắp hết hạn" / "đã hết hạn" KHÔNG lưu: suy ra từ end_date và ngày hiện tại (không có dữ liệu cũ).
const (
	OrgContractActive     = "active"
	OrgContractTerminated = "terminated"
)

// OrgContract: hợp đồng của một nhân sự (org_staff_profiles) với tổ chức. File hợp đồng nằm trong bucket private của MinIO,
// cột file_key chỉ giữ object key (không lưu URL: URL ký hết hạn, bucket private không có URL công khai).
// Amount: lương tháng hoặc đơn giá một buổi (VND); RevenueSharePercent: % doanh thu (0 < p <= 100) khi trả theo doanh thu.
type OrgContract struct {
	ID                  uuid.UUID       `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	OrganizationID      uuid.UUID       `gorm:"type:uuid;not null;index:idx_org_contracts_org_end,priority:1" json:"organization_id"`
	StaffProfileID      uuid.UUID       `gorm:"type:uuid;not null;index" json:"staff_profile_id"`
	ContractType        string          `gorm:"type:varchar(20);not null;check:chk_org_contracts_type,contract_type IN ('full_time','visiting','collaborator')" json:"contract_type"`
	StartDate           time.Time       `gorm:"type:date;not null" json:"start_date"`
	EndDate             *time.Time      `gorm:"type:date;index:idx_org_contracts_org_end,priority:2;check:chk_org_contracts_dates,end_date IS NULL OR end_date >= start_date" json:"end_date,omitempty"`
	PayScheme           string          `gorm:"type:varchar(20);not null;check:chk_org_contracts_pay,pay_scheme IN ('monthly_salary','per_session','revenue_share')" json:"pay_scheme"`
	Amount              decimal.Decimal `gorm:"type:numeric(14,2);not null;default:0;check:chk_org_contracts_amount,amount >= 0" json:"amount"`
	RevenueSharePercent decimal.Decimal `gorm:"type:numeric(5,2);not null;default:0;check:chk_org_contracts_percent,revenue_share_percent >= 0 AND revenue_share_percent <= 100" json:"revenue_share_percent"`
	Status              string          `gorm:"type:varchar(20);not null;default:'active';check:chk_org_contracts_status,status IN ('active','terminated')" json:"status"`
	TerminatedAt        *time.Time      `json:"terminated_at,omitempty"`
	FileKey             *string         `gorm:"type:varchar(500)" json:"-"`
	FileName            *string         `gorm:"type:varchar(255)" json:"file_name,omitempty"`
	FileSizeBytes       *int64          `json:"file_size_bytes,omitempty"`
	Note                *string         `gorm:"type:text" json:"note,omitempty"`
	CreatedBy           *uuid.UUID      `gorm:"type:uuid" json:"created_by,omitempty"`
	CreatedAt           time.Time       `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt           time.Time       `gorm:"autoUpdateTime" json:"updated_at"`

	Organization *Organization    `gorm:"foreignKey:OrganizationID;constraint:OnDelete:CASCADE" json:"-"`
	StaffProfile *OrgStaffProfile `gorm:"foreignKey:StaffProfileID;constraint:OnDelete:CASCADE" json:"-"`
}

func (OrgContract) TableName() string { return "org_contracts" }
