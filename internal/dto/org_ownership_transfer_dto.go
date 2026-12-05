package dto

// Chuyển quyền sở hữu tổ chức (GD0 B0d).

// Giá trị keep_as: người chuyển giữ vai ORG_ADMIN sau khi chuyển, hoặc không giữ vai quản trị nào ("none").
const (
	OwnershipKeepAsAdmin = "ORG_ADMIN"
	OwnershipKeepAsNone  = "none"
)

// OrgOwnershipTransferRequestDTO: POST /organizations/:id/ownership-transfer.
type OrgOwnershipTransferRequestDTO struct {
	TargetUserID string `json:"target_user_id" validate:"required,uuid"`
	KeepAs       string `json:"keep_as" validate:"required,oneof=ORG_ADMIN none"`
	// Password (review M2): mật khẩu của người chuyển; bắt buộc khi tài khoản có mật khẩu (tài khoản chỉ đăng nhập
	// Google/Facebook bỏ trống). Không bao giờ ghi log/nhật ký.
	Password string `json:"password" validate:"omitempty,max=128"`
	// InitiatorOTP (review verify): mã 6 số gửi tới email người chuyển khi tài khoản chưa có mật khẩu (lần gửi đầu không có
	// trường này trả 202 INITIATOR_OTP_SENT). Tài khoản có mật khẩu: bỏ qua. Không bao giờ ghi log/nhật ký.
	InitiatorOTP string `json:"initiator_otp" validate:"omitempty,len=6,numeric"`
}

// OrgOwnershipTransferAcceptDTO: POST /organizations/:id/ownership-transfer/accept.
type OrgOwnershipTransferAcceptDTO struct {
	OTP string `json:"otp" validate:"required,len=6,numeric"`
}

// OrgOwnershipTransferUserDTO: người trong yêu cầu chuyển quyền (không có email).
type OrgOwnershipTransferUserDTO struct {
	ID       string  `json:"id"`
	UserName string  `json:"user_name"`
	FullName *string `json:"full_name,omitempty"`
}

// OrgOwnershipTransferDTO: yêu cầu chuyển quyền đang chờ (không bao giờ chứa OTP hay hash của nó).
type OrgOwnershipTransferDTO struct {
	OrganizationID string                      `json:"organization_id"`
	From           OrgOwnershipTransferUserDTO `json:"from"`
	To             OrgOwnershipTransferUserDTO `json:"to"`
	KeepAs         string                      `json:"keep_as"`
	ExpiresAt      string                      `json:"expires_at"`
}
