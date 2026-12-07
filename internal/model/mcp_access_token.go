package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

// MCPAccessToken: token cá nhân để người dùng nối AI agent của mình (Claude, Cursor, ChatGPT...) với nền tảng qua MCP.
// Chỉ lưu SHA-256 của token (token có 256 bit ngẫu nhiên nên băm nhanh là đủ, không cần bcrypt); bản rõ chỉ hiện một lần
// lúc tạo. Token gắn với MỘT vai trò của người dùng lúc tạo và một tập phạm vi (scope) con của vai trò đó: mỗi lời gọi
// tool kiểm lại vai trò còn hiệu lực, tài khoản còn hoạt động, token chưa thu hồi/hết hạn, rồi mới tới quyền nghiệp vụ.
type MCPAccessToken struct {
	ID          uuid.UUID      `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	UserID      uuid.UUID      `gorm:"type:uuid;not null;index" json:"user_id"`
	Name        string         `gorm:"type:varchar(80);not null" json:"name"`
	Role        string         `gorm:"type:varchar(20);not null" json:"role"`
	TokenPrefix string         `gorm:"type:varchar(24);not null" json:"token_prefix"`
	TokenHash   string         `gorm:"type:char(64);not null;uniqueIndex" json:"-"`
	Scopes      pq.StringArray `gorm:"type:text[];not null" json:"scopes"`
	ExpiresAt   *time.Time     `json:"expires_at"`
	LastUsedAt  *time.Time     `json:"last_used_at"`
	RevokedAt   *time.Time     `gorm:"index" json:"revoked_at"`
	// GrantID: token truy cập ngắn hạn (1 giờ) cấp qua OAuth cho một ứng dụng đã được đồng ý; nil = token cá nhân.
	GrantID   *uuid.UUID `gorm:"type:uuid;index" json:"-"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`

	User  *User          `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
	Grant *MCPOAuthGrant `gorm:"foreignKey:GrantID;constraint:OnDelete:CASCADE" json:"-"`
}

func (MCPAccessToken) TableName() string { return "mcp_access_tokens" }

// MCPToolCallLog: nhật ký từng lời gọi tool qua MCP để chủ token xem agent đã đọc gì. KHÔNG lưu tham số hay kết quả
// (có thể chứa dữ liệu của con, điểm số...): chỉ tên tool, kết quả ok/mã lỗi và thời điểm.
type MCPToolCallLog struct {
	ID        uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	TokenID   uuid.UUID  `gorm:"type:uuid;not null;index:idx_mcp_call_token_time,priority:1" json:"token_id"`
	GrantID   *uuid.UUID `gorm:"type:uuid;index" json:"-"`
	UserID    uuid.UUID  `gorm:"type:uuid;not null;index" json:"-"`
	Tool      string     `gorm:"type:varchar(64);not null" json:"tool"`
	OK        bool       `gorm:"not null" json:"ok"`
	ErrorCode string     `gorm:"type:varchar(40)" json:"error_code,omitempty"`
	CreatedAt time.Time  `gorm:"index:idx_mcp_call_token_time,priority:2,sort:desc" json:"created_at"`

	Token *MCPAccessToken `gorm:"foreignKey:TokenID;constraint:OnDelete:CASCADE" json:"-"`
}

func (MCPToolCallLog) TableName() string { return "mcp_tool_call_logs" }

// MCPOAuthClient: ứng dụng AI tự đăng ký qua Dynamic Client Registration (RFC 7591), ví dụ Claude, ChatGPT, Cursor.
// Chỉ client công khai (không có client secret, bắt buộc PKCE); redirect URI phải khớp chính xác lúc xin quyền.
type MCPOAuthClient struct {
	ID           string         `gorm:"type:varchar(64);primaryKey" json:"client_id"`
	Name         string         `gorm:"type:varchar(120);not null" json:"client_name"`
	RedirectURIs pq.StringArray `gorm:"type:text[];not null" json:"redirect_uris"`
	CreatedAt    time.Time      `json:"created_at"`
}

func (MCPOAuthClient) TableName() string { return "mcp_oauth_clients" }

// MCPOAuthGrant: một lần người dùng đồng ý cho một ứng dụng truy cập (vai trò + phạm vi đã chọn). Giữ refresh token
// (băm) xoay vòng một lần dùng; dùng lại refresh token cũ thì thu hồi cả grant. Grant không sống quá AbsoluteExpiresAt.
type MCPOAuthGrant struct {
	ID                uuid.UUID      `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	UserID            uuid.UUID      `gorm:"type:uuid;not null;index" json:"-"`
	ClientID          string         `gorm:"type:varchar(64);not null;index" json:"client_id"`
	ClientName        string         `gorm:"type:varchar(120);not null" json:"client_name"`
	Role              string         `gorm:"type:varchar(20);not null" json:"role"`
	Scopes            pq.StringArray `gorm:"type:text[];not null" json:"scopes"`
	RefreshHash       string         `gorm:"type:char(64);not null;uniqueIndex" json:"-"`
	PrevRefreshHash   string         `gorm:"type:char(64);index" json:"-"`
	RefreshExpiresAt  time.Time      `gorm:"not null" json:"-"`
	AbsoluteExpiresAt time.Time      `gorm:"not null" json:"expires_at"`
	LastUsedAt        *time.Time     `json:"last_used_at"`
	RevokedAt         *time.Time     `gorm:"index" json:"-"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"-"`

	User   *User           `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
	Client *MCPOAuthClient `gorm:"foreignKey:ClientID;constraint:OnDelete:CASCADE" json:"-"`
}

func (MCPOAuthGrant) TableName() string { return "mcp_oauth_grants" }
