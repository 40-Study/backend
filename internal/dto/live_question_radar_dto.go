package dto

// Radar câu hỏi trong chat của buổi live: gom các câu hỏi học sinh gõ vào chat thành vài chủ đề kèm số lượng để
// giảng viên thấy ngay cả lớp đang vướng ở đâu. Mode "ai" = mô hình ngôn ngữ gom nhóm; "fallback" = gom bằng từ khoá
// tại server (chưa cấu hình AI, AI lỗi hoặc trả kết quả không hợp lệ).

const (
	QuestionRadarModeAI       = "ai"
	QuestionRadarModeFallback = "fallback"
)

// QuestionRadarSampleDTO: một tin nhắn mẫu của chủ đề (tên hiển thị như phòng học đang hiện, không có email/id người dùng).
type QuestionRadarSampleDTO struct {
	MessageID string `json:"message_id"`
	UserName  string `json:"user_name"`
	Message   string `json:"message"`
}

type QuestionRadarClusterDTO struct {
	Label string `json:"label"`
	Count int    `json:"count"`
	// AskerCount: số người hỏi khác nhau trong chủ đề (một người gõ lặp lại không làm chủ đề nổi hơn).
	AskerCount     int                      `json:"asker_count"`
	SampleMessages []QuestionRadarSampleDTO `json:"sample_messages"`
	MessageIDs     []string                 `json:"message_ids"`
}

// QuestionRadarDTO: kết quả radar. Count của mỗi chủ đề luôn do server đếm lại từ message_ids hợp lệ.
type QuestionRadarDTO struct {
	SessionID      string                    `json:"session_id"`
	Mode           string                    `json:"mode"`
	Clusters       []QuestionRadarClusterDTO `json:"clusters"`
	TotalQuestions int                       `json:"total_questions"`
	// AnalyzedMessages: số tin nhắn chat (chưa xoá, không phải của giảng viên) đã đưa vào phân tích.
	AnalyzedMessages int `json:"analyzed_messages"`
	// Since: mốc lọc RFC3339 người gọi gửi; bỏ trống = cả buổi.
	Since       string `json:"since,omitempty"`
	GeneratedAt string `json:"generated_at"`
}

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
