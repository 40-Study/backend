package dto

// LiveChatMessageDTO: tin nhắn chat của buổi live cho tool MCP, chỉ có những gì phòng học vốn đang hiện.
type LiveChatMessageDTO struct {
	ID        string  `json:"id"`
	UserName  string  `json:"user_name"`
	Message   string  `json:"message"`
	CreatedAt string  `json:"created_at"`
	IsPinned  bool    `json:"is_pinned"`
	ParentID  *string `json:"parent_id,omitempty"`
}

type LiveChatDTO struct {
	SessionID string               `json:"session_id"`
	Messages  []LiveChatMessageDTO `json:"messages"`
	Count     int                  `json:"count"`
}
