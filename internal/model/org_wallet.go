package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// org_wallet.go (ORG-3.1, ORG-3.2): ví doanh thu của tổ chức. Doanh thu bán khoá của tổ chức (courses.organization_id
// khác NULL) vào ví tổ chức, không vào thu nhập giảng viên.
//
// org_wallet_transactions là SỔ CÁI CHỈ GHI THÊM: không có đường nào sửa hay xoá dòng; hoàn tiền ghi thêm dòng âm. Số dư
// KHÔNG lưu, luôn tính bằng SUM(amount) của sổ. Không FK tới tổ chức/đơn/khoá (như org_branches): sổ tiền không được bị
// kéo đi theo một lần xoá dữ liệu nghiệp vụ.

// Loại bút toán của ví tổ chức.
const (
	OrgWalletEntrySale   = "sale"   // khoá của tổ chức được bán: amount > 0 (sau phí nền tảng)
	OrgWalletEntryRefund = "refund" // đơn đã hoàn tiền: amount < 0, đối xứng đúng dòng sale cùng order_item
)

// OrgWallet: một dòng cho mỗi tổ chức, tạo khi có bút toán đầu tiên.
type OrgWallet struct {
	ID             uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	OrganizationID uuid.UUID `gorm:"type:uuid;not null;uniqueIndex" json:"organization_id"`
	Currency       string    `gorm:"type:varchar(3);not null;default:'VND'" json:"currency"`
	CreatedAt      time.Time `gorm:"autoCreateTime" json:"created_at"`
}

func (OrgWallet) TableName() string { return "org_wallets" }

// OrgWalletTransaction: một bút toán theo từng order_item. Duy nhất (order_item_id, type): webhook / đối soát lặp lại
// không ghi có hai lần. GrossAmount = giá thực trả của item, PlatformFee = phần phí nền tảng đã chốt chia cho item,
// Amount = phần tổ chức nhận (Gross − Fee) mang dấu: dương cho sale, âm cho refund (cả ba cột đều đảo dấu khi hoàn).
type OrgWalletTransaction struct {
	ID             uuid.UUID       `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	WalletID       uuid.UUID       `gorm:"type:uuid;not null;index" json:"wallet_id"`
	OrganizationID uuid.UUID       `gorm:"type:uuid;not null;index:idx_org_wallet_tx_org_time,priority:1" json:"organization_id"`
	OrderID        uuid.UUID       `gorm:"type:uuid;not null;index" json:"order_id"`
	OrderItemID    uuid.UUID       `gorm:"type:uuid;not null;uniqueIndex:uq_org_wallet_tx_item_type,priority:1" json:"order_item_id"`
	CourseID       uuid.UUID       `gorm:"type:uuid;not null" json:"course_id"`
	Type           string          `gorm:"type:varchar(10);not null;uniqueIndex:uq_org_wallet_tx_item_type,priority:2;check:chk_org_wallet_tx_type,type IN ('sale','refund')" json:"type"`
	GrossAmount    decimal.Decimal `gorm:"type:decimal(14,2);not null" json:"gross_amount"`
	PlatformFee    decimal.Decimal `gorm:"type:decimal(14,2);not null;default:0" json:"platform_fee"`
	Amount         decimal.Decimal `gorm:"type:decimal(14,2);not null;check:chk_org_wallet_tx_amount_sign,(type = 'sale' AND amount >= 0) OR (type = 'refund' AND amount <= 0)" json:"amount"`
	Currency       string          `gorm:"type:varchar(3);not null;default:'VND'" json:"currency"`
	OccurredAt     time.Time       `gorm:"not null;index:idx_org_wallet_tx_org_time,priority:2,sort:desc" json:"occurred_at"`
	CreatedAt      time.Time       `gorm:"autoCreateTime" json:"created_at"`
}

func (OrgWalletTransaction) TableName() string { return "org_wallet_transactions" }
