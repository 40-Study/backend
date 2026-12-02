package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// Phí sàn theo kỳ (Discord "Chưa có phí sàn theo kỳ", đã chốt 02/12/2026): giảng viên độc lập và trung tâm (tổ chức)
// đóng phí theo tháng / quý / năm, mức do admin sàn gán theo quy mô; hết hạn thì bị khoá trừ chức năng đóng phí.
// Phí % trên mỗi đơn bán (platform_settings) vẫn giữ nguyên, hai loại phí cùng áp dụng.

// Đối tượng đóng phí. Một mức phí thuộc đúng một đối tượng; một đăng ký trỏ tới user (TEACHER) hoặc tổ chức (ORG).
const (
	PlatformFeeTargetTeacher = "TEACHER"
	PlatformFeeTargetOrg     = "ORG"
)

// PlatformFeeTargets — SSOT cho CHECK target/owner_type (tag `check:` bên dưới phải khớp).
var PlatformFeeTargets = []string{PlatformFeeTargetTeacher, PlatformFeeTargetOrg}

// Kỳ đóng phí.
const (
	PlatformFeePeriodMonthly   = "MONTHLY"
	PlatformFeePeriodQuarterly = "QUARTERLY"
	PlatformFeePeriodYearly    = "YEARLY"
)

// PlatformFeePeriods — SSOT cho CHECK period.
var PlatformFeePeriods = []string{PlatformFeePeriodMonthly, PlatformFeePeriodQuarterly, PlatformFeePeriodYearly}

// PlatformFeeTier — mức phí admin định nghĩa: đối tượng + quy mô + giá ba kỳ. Kỳ dài hơn phải rẻ hơn tính theo tháng
// (kiểm ở service). Xoá mềm: đăng ký đang gán mức này vẫn đọc được giá cũ qua hoá đơn đã chốt giá.
type PlatformFeeTier struct {
	ID             uuid.UUID       `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
	DeletedAt      gorm.DeletedAt  `gorm:"index" json:"-"`
	Target         string          `gorm:"type:varchar(10);not null;index;check:target IN ('TEACHER', 'ORG')" json:"target"`
	Name           string          `gorm:"type:varchar(100);not null" json:"name"`
	Scale          string          `gorm:"type:varchar(255);not null" json:"scale"`
	Description    *string         `gorm:"type:text" json:"description,omitempty"`
	MonthlyPrice   decimal.Decimal `gorm:"type:decimal(12,2);not null" json:"monthly_price"`
	QuarterlyPrice decimal.Decimal `gorm:"type:decimal(12,2);not null" json:"quarterly_price"`
	YearlyPrice    decimal.Decimal `gorm:"type:decimal(12,2);not null" json:"yearly_price"`
	IsActive       bool            `gorm:"not null;default:true" json:"is_active"`
}

func (PlatformFeeTier) TableName() string { return "platform_fee_tiers" }

// Trạng thái đăng ký. Khoá được tính trực tiếp từ paid_until (paid_until <= now), không phụ thuộc job; cột status
// chỉ là bản ghi của job kỳ để lọc danh sách và để gửi thông báo khoá đúng một lần.
const (
	PlatformSubscriptionActive = "ACTIVE"
	PlatformSubscriptionLocked = "LOCKED"
)

// PlatformSubscriptionStatuses — SSOT cho CHECK status của platform_subscriptions.
var PlatformSubscriptionStatuses = []string{PlatformSubscriptionActive, PlatformSubscriptionLocked}

// PlatformSubscription — một đối tác (giảng viên hoặc tổ chức) được admin gán mức phí. Đối tác CHƯA có dòng nào thì
// không bị tính phí và không bị khoá (dữ liệu cũ an toàn khi migrate): chỉ khi admin gán mức thì luật phí mới áp dụng.
type PlatformSubscription struct {
	ID        uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// OwnerType + OwnerID: users.id khi TEACHER, organizations.id khi ORG. Không có FK vì trỏ hai bảng.
	OwnerType string    `gorm:"type:varchar(10);not null;uniqueIndex:idx_platform_subscription_owner,priority:1;check:owner_type IN ('TEACHER', 'ORG')" json:"owner_type"`
	OwnerID   uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_platform_subscription_owner,priority:2" json:"owner_id"`
	TierID    uuid.UUID `gorm:"type:uuid;not null;index" json:"tier_id"`
	// Period: kỳ mặc định job dùng để tạo hoá đơn gia hạn. Đối tác vẫn tự chọn kỳ khác khi tạo hoá đơn.
	Period string `gorm:"type:varchar(10);not null;default:'MONTHLY';check:period IN ('MONTHLY', 'QUARTERLY', 'YEARLY')" json:"period"`
	Status string `gorm:"type:varchar(10);not null;default:'ACTIVE';index;check:status IN ('ACTIVE', 'LOCKED')" json:"status"`
	// PaidUntil: hết thời điểm này mà chưa gia hạn thì đối tác bị khoá. Mỗi hoá đơn đã trả cộng dồn số tháng của kỳ.
	PaidUntil  time.Time  `gorm:"type:timestamptz;not null;index" json:"paid_until"`
	LockedAt   *time.Time `gorm:"type:timestamptz" json:"locked_at,omitempty"`
	AssignedBy *uuid.UUID `gorm:"type:uuid" json:"assigned_by,omitempty"`
	// NoticePaidUntil + NoticeLevel: mốc nhắc hạn đã gửi cho đúng hạn paid_until hiện tại (30, 7, 1 ngày; 0 = đã báo
	// khoá). Gia hạn làm paid_until đổi nên chuỗi nhắc bắt đầu lại; job không gửi trùng một mốc.
	NoticePaidUntil *time.Time `gorm:"type:timestamptz" json:"-"`
	NoticeLevel     *int       `json:"-"`

	Tier *PlatformFeeTier `gorm:"foreignKey:TierID" json:"tier,omitempty"`
}

func (PlatformSubscription) TableName() string { return "platform_subscriptions" }

// Trạng thái hoá đơn phí sàn.
const (
	PlatformInvoicePending   = "PENDING"
	PlatformInvoicePaid      = "PAID"
	PlatformInvoiceCancelled = "CANCELLED"
)

// PlatformInvoiceStatuses — SSOT cho CHECK status của platform_fee_invoices.
var PlatformInvoiceStatuses = []string{PlatformInvoicePending, PlatformInvoicePaid, PlatformInvoiceCancelled}

// PlatformFeeInvoice — hoá đơn một kỳ phí sàn, trả bằng chuyển khoản QR có mã thanh toán (cùng cơ chế đối soát MB như
// đơn hàng và nạp xu, loại tham chiếu "platform_fee_invoice" trong bank_transaction_usages). Giá CHỐT lúc tạo hoá đơn:
// admin đổi giá mức phí sau đó không đổi số tiền hoá đơn đang chờ. Kỳ được tính lúc trả: paid_until mới =
// max(paid_until cũ, lúc trả) + số tháng của kỳ, ghi lại vào PeriodStart/PeriodEnd.
type PlatformFeeInvoice struct {
	ID             uuid.UUID       `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
	SubscriptionID uuid.UUID       `gorm:"type:uuid;not null;index:idx_platform_invoice_sub_status,priority:1" json:"subscription_id"`
	OwnerType      string          `gorm:"type:varchar(10);not null" json:"owner_type"`
	OwnerID        uuid.UUID       `gorm:"type:uuid;not null;index" json:"owner_id"`
	TierID         uuid.UUID       `gorm:"type:uuid;not null" json:"tier_id"`
	TierName       string          `gorm:"type:varchar(100);not null" json:"tier_name"`
	Period         string          `gorm:"type:varchar(10);not null;check:period IN ('MONTHLY', 'QUARTERLY', 'YEARLY')" json:"period"`
	Months         int             `gorm:"not null" json:"months"`
	Amount         decimal.Decimal `gorm:"type:decimal(12,2);not null" json:"amount"`
	Currency       string          `gorm:"type:varchar(3);not null;default:'VND'" json:"currency"`
	Status         string          `gorm:"type:varchar(10);not null;default:'PENDING';index:idx_platform_invoice_sub_status,priority:2;check:status IN ('PENDING', 'PAID', 'CANCELLED')" json:"status"`
	PaymentCode    string          `gorm:"type:varchar(64);not null;uniqueIndex" json:"payment_code"`
	// CreatedBy: người bấm tạo (đối tác hoặc admin); NULL = job kỳ tự tạo trước hạn.
	CreatedBy         *uuid.UUID `gorm:"type:uuid" json:"created_by,omitempty"`
	PaidAt            *time.Time `gorm:"type:timestamptz" json:"paid_at,omitempty"`
	BankTransactionID *string    `gorm:"type:varchar(255)" json:"-"`
	PeriodStart       *time.Time `gorm:"type:timestamptz" json:"period_start,omitempty"`
	PeriodEnd         *time.Time `gorm:"type:timestamptz" json:"period_end,omitempty"`
}

func (PlatformFeeInvoice) TableName() string { return "platform_fee_invoices" }

// BankTransactionReferencePlatformInvoice — reference_type trong bank_transaction_usages của hoá đơn phí sàn.
const BankTransactionReferencePlatformInvoice = "platform_fee_invoice"
