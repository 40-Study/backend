package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type Order struct {
	ID             uuid.UUID       `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CreatedAt      time.Time       `gorm:"autoCreateTime;index:idx_orders_user_created,priority:2,sort:desc" json:"created_at"`
	UpdatedAt      time.Time       `gorm:"autoUpdateTime" json:"updated_at"`
	UserID         uuid.UUID       `gorm:"type:uuid;not null;index;index:idx_orders_user_created,priority:1" json:"user_id"`
	// BuyerID: người đặt và trả đơn. Bằng UserID khi học viên tự mua; là phụ huynh khi phụ huynh mua cho con
	// (POST /parent/children/:id/orders). BeneficiaryUserID: học viên được ghi danh, LUÔN bằng UserID (CHECK
	// chk_orders_beneficiary_is_owner): mọi chỗ đọc order.UserID (ghi danh, xếp lớp, voucher, giỏ, "Đơn hàng của tôi",
	// quyền xem đơn) vốn đã hiểu là người học, nên đơn phụ huynh mua thuộc về con và chạy qua đúng các luồng đó.
	// Cả hai NOT NULL sau RunPostMigrations (order_buyer_beneficiary_backfill.go); BeforeCreate điền mặc định = UserID.
	BuyerID           uuid.UUID `gorm:"type:uuid" json:"buyer_id"` // index idx_orders_buyer_created: RunPostMigrations
	BeneficiaryUserID uuid.UUID `gorm:"type:uuid" json:"beneficiary_user_id"`
	OrderNumber    string          `gorm:"type:varchar(50);uniqueIndex;not null" json:"order_number"`
	Subtotal       decimal.Decimal `gorm:"type:decimal(12,2);not null" json:"subtotal"`
	DiscountAmount decimal.Decimal `gorm:"type:decimal(12,2);default:0" json:"discount_amount"`
	TaxAmount      decimal.Decimal `gorm:"type:decimal(12,2);default:0" json:"tax_amount"`
	TotalAmount    decimal.Decimal `gorm:"type:decimal(12,2);not null" json:"total_amount"`
	Currency       string          `gorm:"type:varchar(3);default:'VND'" json:"currency"`
	// Status (B3-01, review vòng 4; I-01, review vòng 5): TRƯỚC ĐÂY thiếu 'expired' trong CHECK —
	// payment_service.go CheckAndProcessPayment (M2-02, vòng 3) chuyển đơn sang "expired" khi mã
	// thanh toán hết hạn, nhưng UPDATE đó vi phạm CHECK constraint ở DB (chk_orders_status) →
	// lỗi runtime 100%, đơn kẹt vĩnh viễn ở "processing", used_count không bao giờ được release.
	// AutoMigrate KHÔNG tự nới rộng constraint đã tồn tại trên DB cũ — sửa tag ở đây CHƯA đủ,
	// xem thêm RunPostMigrations (internal/database/migrations.go), SINH câu SQL constraint TỪ
	// OrderStatuses (order_status.go, NGUỒN SỰ THẬT DUY NHẤT — SỬA DANH SÁCH Ở ĐÓ TRƯỚC, rồi
	// cập nhật tag bên dưới cho khớp). Tag ở đây PHẢI khớp OrderStatuses cả hai chiều — pin bằng
	// TestOrderStatusTagMatchesSSOT (internal/model/order_status_test.go).
	Status               string     `gorm:"type:varchar(20);default:'pending';check:status IN ('pending', 'processing', 'completed', 'failed', 'refunded', 'cancelled', 'expired');index" json:"status"`
	PaymentMethod        *string    `gorm:"type:varchar(30)" json:"payment_method,omitempty"`
	PaymentGateway       *string    `gorm:"type:varchar(30)" json:"payment_gateway,omitempty"`
	PaymentTransactionID *string    `gorm:"type:varchar(255)" json:"payment_transaction_id,omitempty"`
	PaidAt               *time.Time `json:"paid_at,omitempty"`
	// CouponID (DEPRECATED — item 24, review web vòng 1): bảng "coupons" không còn route/
	// handler nào tạo dữ liệu (đã grep xác nhận zero caller của CreateCoupon), chỉ giữ cột này
	// để đọc dữ liệu đơn hàng CŨ đã tạo trước khi sửa. Đơn hàng MỚI dùng VoucherID.
	CouponID *uuid.UUID `gorm:"type:uuid" json:"coupon_id,omitempty"`
	// VoucherID (item 24): mã giảm giá áp dụng cho đơn — trỏ vào bảng "vouchers" (bảng web
	// thực sự dùng qua GET /vouchers/code/:code), thay cho CouponID ở trên.
	VoucherID *uuid.UUID `gorm:"type:uuid;index" json:"voucher_id,omitempty"`
	// PaymentCodeExpiredAt (item 25, review web vòng 1): thời điểm mã thanh toán
	// (PaymentTransactionID, dùng tạm để lưu payment code lúc status=processing — xem comment
	// tại payment_service.go CreatePaymentIntent) hết hạn. Trước đây không có cột nào lưu expiry
	// của payment intent — DTO tự tính "now + 24h" mỗi lần render, không khớp thời điểm THẬT sự
	// đã tạo payment intent.
	PaymentCodeExpiredAt *time.Time `json:"payment_code_expired_at,omitempty"`
	// PaymentCode (L6 review MAJOR): mã thanh toán (nội dung chuyển khoản) của đơn, BẤT BIẾN sau khi cấp.
	// Trước đây mã chỉ nằm ở payment_transaction_id, cột mà UpdatePaymentInfo ghi đè bằng mã giao dịch
	// ngân hàng khi đơn hoàn tất; sau đó không còn tra ngân hàng được (service Python khớp theo mã nằm trong
	// nội dung chuyển khoản, không phải mã giao dịch). Mọi lần tra ngân hàng dùng paymentCodeOf(order).
	// Đơn hoàn tất TRƯỚC khi có cột này đã mất mã và không khôi phục được (xem migration backfill).
	PaymentCode *string `gorm:"type:varchar(64)" json:"-"`
	// TransferReportedAt (Q8, QA3): lúc chủ đơn bấm "Tôi đã chuyển khoản" (POST /orders/:id/check-payment) lần đầu.
	// Chỉ dấu hiệu này mới cho biết họ nói là đã chuyển tiền; có mã thanh toán (processing) chưa có nghĩa là đã chuyển.
	// Huỷ đơn dựa vào nó khi ngân hàng không trả lời được: chưa báo chuyển khoản thì cho huỷ, đã báo thì giữ đơn.
	// Chỉ ghi một lần, không bao giờ xoá.
	TransferReportedAt *time.Time `gorm:"type:timestamptz" json:"-"`
	Notes       *string `gorm:"type:text" json:"notes,omitempty"`

	// PlatformFeePercent/PlatformFeeAmount (tính năng đơn hàng+hoàn tiền+doanh thu, quyết định
	// chủ dự án 27/09/2026 #2): tỉ lệ phí nền tảng % CHỐT vào đơn NGAY LÚC đơn chuyển "completed"
	// (PaymentService.CheckAndProcessPayment) — đổi cấu hình % (PlatformSetting) SAU đó KHÔNG
	// ảnh hưởng các đơn đã chốt trước đó. Mặc định 0 cho đơn chưa thanh toán và đơn tạo trước khi
	// có tính năng này (migrate an toàn — không hồi tố).
	PlatformFeePercent decimal.Decimal `gorm:"type:decimal(5,2);not null;default:0" json:"platform_fee_percent"`
	PlatformFeeAmount  decimal.Decimal `gorm:"type:decimal(12,2);not null;default:0" json:"platform_fee_amount"`

	// Refund* (quyết định #1: hoàn tiền = admin xác nhận ĐÃ chuyển khoản tay, không qua ví xu).
	// Chỉ có giá trị khi Status == "refunded"; ghi lại NGAY trong UPDATE chuyển trạng thái (cùng
	// transaction khoá dòng) để có dấu vết đối soát — xem AdminOrderService.RefundOrder.
	RefundReason *string    `gorm:"type:text" json:"refund_reason,omitempty"`
	RefundMethod *string    `gorm:"type:varchar(30)" json:"refund_method,omitempty"`
	RefundedAt   *time.Time `json:"refunded_at,omitempty"`
	RefundedBy   *uuid.UUID `gorm:"type:uuid" json:"refunded_by,omitempty"`
	// RefundTransactionRef (B6, QA vòng 2): mã giao dịch chuyển khoản hoàn tiền admin đã thực hiện
	// NGOÀI hệ thống — quyết định #1 yêu cầu "kèm ghi chú/mã giao dịch" để đối soát sao kê.
	RefundTransactionRef *string `gorm:"type:varchar(100)" json:"refund_transaction_ref,omitempty"`

	// Relationships
	User        User         `gorm:"foreignKey:UserID" json:"-"`
	Coupon      *Coupon      `gorm:"foreignKey:CouponID" json:"-"`
	Voucher     *Voucher     `gorm:"foreignKey:VoucherID" json:"-"`
	Items       []OrderItem  `gorm:"foreignKey:OrderID;constraint:OnDelete:CASCADE" json:"-"`
	CouponUsage *CouponUsage `gorm:"foreignKey:OrderID" json:"-"`
}

func (Order) TableName() string {
	return "orders"
}

// BeforeCreate: đơn tạo không ghi rõ người mua / người học thì cả hai là chủ đơn (học viên tự mua).
func (o *Order) BeforeCreate(*gorm.DB) error {
	if o.BuyerID == uuid.Nil {
		o.BuyerID = o.UserID
	}
	if o.BeneficiaryUserID == uuid.Nil {
		o.BeneficiaryUserID = o.UserID
	}
	return nil
}

// BoughtForSomeoneElse: người mua không phải người học (phụ huynh mua cho con).
func (o *Order) BoughtForSomeoneElse() bool {
	return o.BuyerID != uuid.Nil && o.BuyerID != o.UserID
}

type OrderItem struct {
	ID             uuid.UUID       `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CreatedAt      time.Time       `json:"created_at"`
	OrderID        uuid.UUID       `gorm:"type:uuid;not null;index" json:"order_id"`
	CourseID       uuid.UUID       `gorm:"type:uuid;not null;index" json:"course_id"`
	Price          decimal.Decimal `gorm:"type:decimal(12,2);not null" json:"price"`
	DiscountAmount decimal.Decimal `gorm:"type:decimal(12,2);default:0" json:"discount_amount"`
	FinalPrice     decimal.Decimal `gorm:"type:decimal(12,2);not null" json:"final_price"`
	// ClassID: lớp học viên chọn lúc mua (tuỳ chọn). Fulfillment xếp học viên vào lớp SAU khi ghi danh khoá; lỗi lớp
	// không làm hỏng đơn (class_selection_service.go). Xoá cứng lớp thì mất tham chiếu (SET NULL), đơn vẫn giữ nguyên.
	ClassID *uuid.UUID `gorm:"type:uuid;index" json:"class_id,omitempty"`
	// ClassAssignedAt: lúc bước xếp lớp của mục này XONG (xếp được, hoặc thất bại dứt khoát và đã báo học viên + giáo viên).
	// NULL khi mục có class_id mà bước xếp lớp chưa xong (tiến trình chết giữa chừng): đối soát chạy lại bước này
	// (ClassSelectionService.RecoverPending). Mục không chọn lớp không dùng cột này.
	ClassAssignedAt *time.Time `gorm:"column:class_assigned_at" json:"-"`

	// Relationships
	Order  Order  `gorm:"foreignKey:OrderID;constraint:OnDelete:CASCADE" json:"-"`
	Course Course `gorm:"foreignKey:CourseID" json:"-"`
	Class  *Class `gorm:"foreignKey:ClassID;constraint:OnDelete:SET NULL" json:"-"`
}

func (OrderItem) TableName() string {
	return "order_items"
}

type Coupon struct {
	BaseModel
	Code                string           `gorm:"type:varchar(50);uniqueIndex;not null" json:"code"`
	Description         *string          `gorm:"type:text" json:"description,omitempty"`
	DiscountType        string           `gorm:"type:varchar(20);not null;check:discount_type IN ('percentage', 'fixed_amount')" json:"discount_type"`
	DiscountValue       decimal.Decimal  `gorm:"type:decimal(12,2);not null" json:"discount_value"`
	MinPurchaseAmount   *decimal.Decimal `gorm:"type:decimal(12,2)" json:"min_purchase_amount,omitempty"`
	MaxDiscountAmount   *decimal.Decimal `gorm:"type:decimal(12,2)" json:"max_discount_amount,omitempty"`
	UsageLimit          *int             `json:"usage_limit,omitempty"`
	UsageCount          int              `gorm:"default:0" json:"usage_count"`
	PerUserLimit        int              `gorm:"default:1" json:"per_user_limit"`
	ApplicableCourseIDs pq.StringArray   `gorm:"type:uuid[]" json:"applicable_course_ids"`
	StartsAt            *time.Time       `json:"starts_at,omitempty"`
	ExpiresAt           *time.Time       `json:"expires_at,omitempty"`
	IsActive            bool             `gorm:"default:true" json:"is_active"`

	// Relationships
	Usages []CouponUsage `gorm:"foreignKey:CouponID;constraint:OnDelete:CASCADE" json:"-"`
}

func (Coupon) TableName() string {
	return "coupons"
}

type CouponUsage struct {
	ID             uuid.UUID       `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CreatedAt      time.Time       `json:"created_at"`
	CouponID       uuid.UUID       `gorm:"type:uuid;not null;index" json:"coupon_id"`
	UserID         uuid.UUID       `gorm:"type:uuid;not null;index" json:"user_id"`
	OrderID        uuid.UUID       `gorm:"type:uuid;not null;index" json:"order_id"`
	DiscountAmount decimal.Decimal `gorm:"type:decimal(12,2);not null" json:"discount_amount"`

	// Relationships
	Coupon Coupon `gorm:"foreignKey:CouponID;constraint:OnDelete:CASCADE" json:"-"`
	User   User   `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
	Order  Order  `gorm:"foreignKey:OrderID;constraint:OnDelete:CASCADE" json:"-"`
}

func (CouponUsage) TableName() string {
	return "coupon_usages"
}

// OrderStatusHistory - Track status changes for orders
type InstructorPayout struct {
	BaseModel
	InstructorID      uuid.UUID       `gorm:"type:uuid;not null;index" json:"instructor_id"`
	Amount            decimal.Decimal `gorm:"type:decimal(12,2);not null" json:"amount"`
	Currency          string          `gorm:"type:varchar(3);default:'VND'" json:"currency"`
	Status            string          `gorm:"type:varchar(20);default:'pending';check:status IN ('pending', 'approved', 'rejected', 'completed', 'cancelled')" json:"status"` // phải khớp PayoutStatuses (payout_status.go), pin bằng TestPayoutStatusTagMatchesSSOT
	PaymentMethod     *string         `gorm:"type:varchar(50)" json:"payment_method,omitempty"`
	BankName          *string         `gorm:"type:varchar(100)" json:"bank_name,omitempty"`
	BankAccountNumber *string         `gorm:"type:varchar(50)" json:"bank_account_number,omitempty"`
	BankAccountName   *string         `gorm:"type:varchar(255)" json:"bank_account_name,omitempty"`
	TransactionID     *string         `gorm:"type:varchar(255)" json:"transaction_id,omitempty"`
	PeriodStart       *time.Time      `gorm:"type:date" json:"period_start,omitempty"`
	PeriodEnd         *time.Time      `gorm:"type:date" json:"period_end,omitempty"`
	ProcessedAt       *time.Time      `json:"processed_at,omitempty"`
	Notes             *string         `gorm:"type:text" json:"notes,omitempty"`
	RejectionReason   *string         `gorm:"type:text" json:"rejection_reason,omitempty"` // lý do admin từ chối (Phase 4)

	// Relationships
	Instructor User `gorm:"foreignKey:InstructorID" json:"-"`
}

func (InstructorPayout) TableName() string {
	return "instructor_payouts"
}

// ============================================================
// VOUCHER MODELS
// ============================================================

// DiscountUnit - Unit for discount (MONEY or POINT)
type DiscountUnit string

const (
	DiscountUnitMoney DiscountUnit = "MONEY"
	DiscountUnitPoint DiscountUnit = "POINT"
)

// DiscountMethod - Method for discount (FIXED or PERCENT)
type DiscountMethod string

const (
	DiscountMethodFixed   DiscountMethod = "FIXED"
	DiscountMethodPercent DiscountMethod = "PERCENT"
)

// VoucherApplicableType - Type of entity the voucher applies to
type VoucherApplicableType string

const (
	VoucherApplicableTypeUser     VoucherApplicableType = "USER"
	VoucherApplicableTypeRole     VoucherApplicableType = "ROLE"
	VoucherApplicableTypeTier     VoucherApplicableType = "TIER"
	VoucherApplicableTypeGroup    VoucherApplicableType = "GROUP"
	VoucherApplicableTypeProduct  VoucherApplicableType = "PRODUCT"
	VoucherApplicableTypeCategory VoucherApplicableType = "CATEGORY"
	VoucherApplicableTypeAll      VoucherApplicableType = "ALL"
	VoucherApplicableTypeService  VoucherApplicableType = "SERVICE"
	VoucherApplicableTypeBranch   VoucherApplicableType = "BRANCH"
)

// Voucher - Main voucher model
type Voucher struct {
	ID          uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	Code        string    `gorm:"type:varchar(50);uniqueIndex;not null" json:"code"`
	Name        string    `gorm:"type:varchar(255);not null" json:"name"`
	Description string    `gorm:"type:text" json:"description"`

	// Discount configuration
	DiscountUnit   DiscountUnit   `gorm:"type:varchar(20);not null" json:"discount_unit"`
	DiscountMethod DiscountMethod `gorm:"type:varchar(20);not null" json:"discount_method"`

	// Discount values - depending on unit and method
	DiscountAmountMoney  *decimal.Decimal `gorm:"type:decimal(12,2)" json:"discount_amount_money,omitempty"` // MONEY + FIXED
	DiscountAmountPoints int32            `gorm:"type:int" json:"discount_amount_points,omitempty"`          // POINT + FIXED
	DiscountPercent      *decimal.Decimal `gorm:"type:decimal(5,2)" json:"discount_percent,omitempty"`       // PERCENT

	// Max discount caps
	MaxDiscountMoney  *decimal.Decimal `gorm:"type:decimal(12,2)" json:"max_discount_money,omitempty"` // PERCENT + MONEY
	MaxDiscountPoints int32            `gorm:"type:int" json:"max_discount_points,omitempty"`          // PERCENT + POINT

	// Minimum purchase requirements
	MinPurchaseMoney  *decimal.Decimal `gorm:"type:decimal(12,2)" json:"min_purchase_money,omitempty"`
	MinPurchasePoints int32            `gorm:"type:int" json:"min_purchase_points,omitempty"`

	// Payment method restrictions
	AcceptAllPaymentMethods bool     `gorm:"type:bool;default:true" json:"accept_all_payment_methods"`
	PaymentMethodsAccepted  []string `gorm:"type:text[]" json:"payment_methods_accepted"`

	// Usage limits — quy ước: 0 (hoặc âm) = KHÔNG giới hạn. Xem VoucherUnlimitedUsage và các
	// helper HasUsageLimit / HasPerUserLimit / IsUsageLimitReached bên dưới; KHÔNG so sánh tay.
	UsedCount    int32 `gorm:"type:int;default:0" json:"used_count"`     // số lượt đã dùng (toàn hệ thống)
	UsageLimit   int32 `gorm:"type:int" json:"usage_limit"`              // tổng số lượt toàn hệ thống; 0 = không giới hạn
	UsagePerUser int32 `gorm:"type:int;default:1" json:"usage_per_user"` // số lượt cho TỪNG user; 0 = không giới hạn

	// Stacking
	CanStack bool `gorm:"type:bool;default:false" json:"can_stack"`

	// Date range
	StartDate *time.Time `gorm:"type:timestamptz" json:"start_date,omitempty"`
	EndDate   *time.Time `gorm:"type:timestamptz" json:"end_date,omitempty"`

	// Status
	IsActive bool `gorm:"type:bool;default:true" json:"is_active"`

	// HoldersOnly (L1, quyết định 02/10): true = voucher "dành riêng" — chỉ user đã được cấp (vd
	// phần thưởng cuộc thi) hoặc đã lưu vào ví (bảng user_vouchers) mới áp dụng được. Người khác
	// nhập mã nhận đúng lỗi của mã không tồn tại, nên không dò ra mã có thật. Không nằm trong
	// danh sách /vouchers/public. not null + default false: voucher cũ vẫn công khai như trước.
	HoldersOnly bool `gorm:"type:bool;not null;default:false" json:"holders_only"`

	// FirstOrderOnly (QA2 F-02): true = voucher "đơn hàng đầu tiên" — chỉ user CHƯA từng có đơn thành
	// công (xem repository.VoucherRepository.CountUserPriorOrders) mới áp dụng được. Là cờ dữ liệu của
	// từng voucher, KHÔNG gắn với tên mã nào. not null + default false: voucher cũ giữ nguyên hành vi.
	FirstOrderOnly bool `gorm:"type:bool;not null;default:false" json:"first_order_only"`

	// Soft delete
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	// Relationships
	Applicabilities []VoucherApplicability `gorm:"foreignKey:VoucherID;constraint:OnDelete:CASCADE" json:"-"`
	Logs            []VoucherLog           `gorm:"foreignKey:VoucherID;constraint:OnDelete:CASCADE" json:"-"`
}

// SeededFirstOrderVoucherCode: mã voucher demo mà seed đánh dấu first_order_only (mô tả "đơn hàng đầu tiên"). MỘT hằng
// dùng chung cho seed (seeds/demo_vouchers.go) và bước sửa dữ liệu cũ (database.runFirstOrderVoucherBackfill) để hai nơi
// không lệch nhau; luật first_order_only bản thân vẫn là cờ dữ liệu của từng voucher, không gắn với tên mã.
const SeededFirstOrderVoucherCode = "WELCOME20"

func (Voucher) TableName() string {
	return "vouchers"
}

// VoucherUnlimitedUsage là giá trị "không giới hạn" cho Voucher.UsageLimit và Voucher.UsagePerUser.
// Quy ước duy nhất trong codebase: 0 (và mọi giá trị âm) = KHÔNG giới hạn; chỉ giá trị > 0 mới là
// giới hạn thật. Mọi chỗ cần biết voucher còn lượt hay không PHẢI đi qua 3 helper bên dưới thay vì
// viết tay `> 0` / `<= 0` / `!= 0` (đã từng lệch nhau 3 bản sao — xem
// repository.VoucherUsageAvailableCondition, là dạng SQL của cùng quy ước này).
const VoucherUnlimitedUsage int32 = 0

// HasUsageLimit: voucher có giới hạn TỔNG số lượt dùng toàn hệ thống hay không.
func (v *Voucher) HasUsageLimit() bool { return v.UsageLimit > VoucherUnlimitedUsage }

// HasPerUserLimit: voucher có giới hạn số lượt dùng cho TỪNG user hay không.
func (v *Voucher) HasPerUserLimit() bool { return v.UsagePerUser > VoucherUnlimitedUsage }

// IsUsageLimitReached: đã dùng hết tổng số lượt. Luôn false khi không có giới hạn tổng.
func (v *Voucher) IsUsageLimitReached() bool {
	return v.HasUsageLimit() && v.UsedCount >= v.UsageLimit
}

// UserVoucherSourceContestReward: user_vouchers.source của voucher phát khi chốt kết quả cuộc thi
// (contract "Cuộc thi" §1.6, §5). Cột source không có CHECK nên chỉ cần hằng này.
const UserVoucherSourceContestReward = "contest_reward"

// UserVoucher - User's saved/bookmarked voucher
type UserVoucher struct {
	ID        uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	UserID    uuid.UUID `gorm:"type:uuid;not null;index" json:"user_id"`
	VoucherID uuid.UUID `gorm:"type:uuid;not null;index" json:"voucher_id"`
	Source    string    `gorm:"type:varchar(50)" json:"source"` // manual, admin_grant, event_reward
	SavedAt   time.Time `gorm:"type:timestamptz;not null" json:"saved_at"`
	Notes     string    `gorm:"type:text" json:"notes"`

	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`

	// Relationships
	User User `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
	// Voucher (item 27, review web vòng 1): TRƯỚC ĐÂY có json:"-" nên GET /vouchers/me chỉ
	// trả {id, user_id, voucher_id, source, saved_at, notes} — trang /my-vouchers phía web
	// phải tự gọi thêm GET /vouchers/:id (route admin-only, user thường bị 403) cho TỪNG
	// voucher để lấy chi tiết. Bỏ json:"-" + Preload("Voucher") ở GetUserVouchers
	// (voucher_repository.go) để trả sẵn chi tiết voucher trong 1 lần gọi.
	//
	// M2-04 (review vòng 3): đổi sang CON TRỎ *Voucher — omitempty trên struct-value KHÔNG BAO
	// GIỜ có tác dụng trong encoding/json (struct value không bao giờ "empty" dù mọi field đều
	// zero-value), nên khi Preload("Voucher") thất bại/voucher đã bị xoá, field này vẫn serialize
	// thành {"voucher": {"id":"00000000-...", ...toàn zero-value}} thay vì bị lược bỏ/null như
	// tên field "omitempty" ngụ ý — client dễ nhầm zero-UUID là voucher thật.
	Voucher *Voucher `gorm:"foreignKey:VoucherID;constraint:OnDelete:CASCADE" json:"voucher,omitempty"`
}

func (UserVoucher) TableName() string {
	return "user_vouchers"
}

// VoucherApplicability - Rules for where voucher can be applied
type VoucherApplicability struct {
	ID             uuid.UUID             `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	VoucherID      uuid.UUID             `gorm:"type:uuid;not null;index" json:"voucher_id"`
	ApplicableType VoucherApplicableType `gorm:"type:varchar(20);not null" json:"applicable_type"`
	ApplicableID   uuid.UUID             `gorm:"type:uuid;not null;index" json:"applicable_id"`

	CreatedAt time.Time `json:"created_at"`

	// Relationships
	Voucher Voucher `gorm:"foreignKey:VoucherID;constraint:OnDelete:CASCADE" json:"-"`
}

func (VoucherApplicability) TableName() string {
	return "voucher_applicabilities"
}

// VoucherLog - Audit trail for voucher usage
type VoucherLog struct {
	ID          uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	UserID      uuid.UUID `gorm:"type:uuid;not null;index" json:"user_id"`
	VoucherID   uuid.UUID `gorm:"type:uuid;not null;index" json:"voucher_id"`
	VoucherCode string    `gorm:"type:varchar(50);not null" json:"voucher_code"`
	OrderID     uuid.UUID `gorm:"type:uuid;not null;index" json:"order_id"`
	OrderType   string    `gorm:"type:varchar(50)" json:"order_type"`
	Action      string    `gorm:"type:varchar(20);not null" json:"action"` // used, refunded
	Amount      int64     `gorm:"type:bigint;not null" json:"amount"`      // Discount amount

	CreatedAt time.Time              `json:"created_at"`
	Metadata  map[string]interface{} `gorm:"type:jsonb" json:"metadata,omitempty"`

	// Relationships
	User    User    `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
	Voucher Voucher `gorm:"foreignKey:VoucherID;constraint:OnDelete:CASCADE" json:"-"`
}

func (VoucherLog) TableName() string {
	return "voucher_logs"
}
