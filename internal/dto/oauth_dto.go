package dto

import "time"

// OAuthState — dữ liệu lưu trong Redis khi bắt đầu OAuth flow
// Chứa thông tin provider + device để sau khi callback có thể tạo session
type OAuthState struct {
	Provider   string `json:"provider"` // "github", "google", "facebook"
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
	OS         string `json:"os"`

	// Ba trường dưới chỉ có ở luồng app mobile (04/12/2026). Lưu phía server, không đi qua URL: provider chỉ thấy
	// chuỗi state ngẫu nhiên, nên kẻ tấn công không sửa được redirect_uri/code_challenge khi lượt đang chạy.
	// RedirectURI rỗng = luồng web (giữ nguyên hành vi cũ).
	RedirectURI   string `json:"redirect_uri,omitempty"`
	CodeChallenge string `json:"code_challenge,omitempty"` // PKCE S256 (RFC 7636), base64url không padding
}

// IsMobile: lượt OAuth do app mobile mở (có redirect_uri đã qua allowlist lúc bắt đầu).
func (s *OAuthState) IsMobile() bool { return s != nil && s.RedirectURI != "" }

// OAuthStartOptions — tham số query của GET /auth/oauth/:provider ngoài thông tin thiết bị.
// RedirectURI rỗng = luồng web.
type OAuthStartOptions struct {
	RedirectURI         string
	CodeChallenge       string
	CodeChallengeMethod string
	Mode                string // "" hoặc "login"; "link" bị từ chối (chưa có luồng liên kết có xác thực)
}

// OAuthExchangeRequestDto — body POST /auth/oauth/exchange: app mobile đổi mã một lần lấy phiên đăng nhập.
type OAuthExchangeRequestDto struct {
	Code         string `json:"code" validate:"required,max=128"`
	CodeVerifier string `json:"code_verifier" validate:"required,min=43,max=128"`
	RedirectURI  string `json:"redirect_uri" validate:"required,max=512"`
}

// LinkedAccountDTO — thông tin một provider đã liên kết với user
type LinkedAccountDTO struct {
	Provider    string    `json:"provider"`
	Email       *string   `json:"email,omitempty"`
	ConnectedAt time.Time `json:"connected_at"`
}
