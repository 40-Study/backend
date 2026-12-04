package dto

// DTO của /api/ai/* (contract C2, plans/261129-1800-web-gap-fill/contracts.md). JSON snake_case.

type AIHealthResponse struct {
	Healthy      bool              `json:"healthy"`
	ModelsStatus map[string]string `json:"models_status"`
}

// AIChatRequest: body của POST /api/ai/chat và /api/ai/chat/stream. Page và Attachments là tuỳ chọn (client cũ không gửi).
type AIChatRequest struct {
	SessionID string `json:"session_id"`
	Message   string `json:"message"`
	Context   string `json:"context"`
	// Page: màn hình người dùng đang mở khi hỏi (chỉ để AI biết bối cảnh, không cấp quyền gì).
	Page *AIChatPage `json:"page,omitempty"`
	// Attachments: đối tượng người dùng gắn vào câu hỏi, tối đa 5. Backend kiểm quyền từng cái, cái không hợp lệ bị bỏ.
	Attachments []AIChatAttachment `json:"attachments,omitempty"`
	// History: các lượt gần nhất của phiên này do SERVER đọc từ ai_chat_turns (json:"-": client không gửi được, nên không ai giả
	// được lượt "assistant" để lái model). Chỉ dùng để nạp lại phiên khi phía AI chưa có lịch sử; phiên đã có thì bị bỏ qua.
	History []AIChatTurn `json:"-"`
}

// AIChatTurn.Role: user | assistant.
type AIChatTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// AIChatPage.Kind: home | course | lesson | video | live_session | schedule | parent | parent_child | teacher |
// teacher_class | studio | other.
type AIChatPage struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Path string `json:"path"`
}

// AIChatAttachment.Kind: course | lesson | video | session | child | class.
type AIChatAttachment struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// AIChatAction: thẻ hành động AI đề xuất, đã được backend kiểm đích hợp lệ. Backend không tự thực hiện: open_* chỉ điều
// hướng tới Href; message_* chỉ gửi Text tới RecipientUserID qua API nhắn tin sẵn có sau khi người dùng bấm xác nhận.
type AIChatAction struct {
	Kind            string `json:"kind"` // message_teacher | message_child | message_parent | open_course | create_class_session | ...
	TargetID        string `json:"target_id"`
	Label           string `json:"label"`
	Href            string `json:"href,omitempty"`
	Text            string `json:"text,omitempty"`
	RecipientUserID string `json:"recipient_user_id,omitempty"`
	// Payload: dữ liệu ĐÃ CHUẨN HOÁ để web gửi nguyên vào API sẵn có sau khi người dùng xác nhận (vd lịch buổi học:
	// class_id, date, start_time, end_time). Backend dựng lại từ đề xuất của AI sau khi kiểm quyền; không bao giờ là bản sao thô.
	Payload map[string]interface{} `json:"payload,omitempty"`
}

type AIChatResponse struct {
	SessionID  string         `json:"session_id"`
	Response   string         `json:"response"`
	TokensUsed int            `json:"tokens_used"`
	Actions    []AIChatAction `json:"actions,omitempty"`
}

// AIChatThinkingEvent: một bước trong tiến trình suy nghĩ của AI harness (giống ThinkingProcess của AIZ),
// stream realtime qua SSE trước khi câu trả lời cuối xuất hiện.
type AIChatThinkingEvent struct {
	ID        string                   `json:"id"`
	Kind      string                   `json:"kind"` // thinking | tool | todo | ask_user | done | error
	Phase     string                   `json:"phase,omitempty"`
	Status    string                   `json:"status"` // running | completed | failed | waiting
	Title     string                   `json:"title"`
	Detail    string                   `json:"detail,omitempty"`
	Tool      string                   `json:"tool,omitempty"`
	Agent     string                   `json:"agent,omitempty"`
	CallID    string                   `json:"call_id,omitempty"`
	LatencyMs int64                    `json:"latency_ms,omitempty"`
	Todos     []map[string]interface{} `json:"todos,omitempty"`
}

// AIChatStreamEvent: một event SSE `data: {...}`. Error chỉ có khi luồng hỏng giữa chừng ("ai_unavailable").
// SessionID chỉ có ở event cuối (is_final=true): id phiên gốc để client gửi lại ở lượt sau.
// Thinking chỉ có khi AI harness phát sự kiện tiến trình suy nghĩ / gọi công cụ / kế hoạch.
// Actions chỉ có ở event cuối, khi AI đề xuất thẻ hành động hợp lệ.
type AIChatStreamEvent struct {
	Chunk     string               `json:"chunk"`
	IsFinal   bool                 `json:"is_final"`
	SessionID string               `json:"session_id,omitempty"`
	Thinking  *AIChatThinkingEvent `json:"thinking,omitempty"`
	Actions   []AIChatAction       `json:"actions,omitempty"`
}

// AICodeHintRequest: assignment_id (bài tập lớp/phiên) HOẶC lesson_content_id (bài tập trong bài học).
type AICodeHintRequest struct {
	AssignmentID     *string `json:"assignment_id"`
	LessonContentID  *string `json:"lesson_content_id"`
	Language         string  `json:"language"`
	SourceCode       string  `json:"source_code"`
	LastSubmissionID *string `json:"last_submission_id"`
	HintLevel        int     `json:"hint_level"`
}

// AICodeHintResponse: ErrorCategory nil khi chưa có bài nộp đã chấm hoặc bài nộp cuối đã đúng.
type AICodeHintResponse struct {
	Hint          string  `json:"hint"`
	ErrorCategory *string `json:"error_category"`
	HintLevel     int     `json:"hint_level"`
}

type AIQuizGenerateRequest struct {
	Content      string `json:"content"`
	NumQuestions int    `json:"num_questions"`
	Difficulty   string `json:"difficulty"`
	Language     string `json:"language"`
}

type AIQuizQuestion struct {
	Type          string   `json:"type"`
	Question      string   `json:"question"`
	Choices       []string `json:"choices"`
	CorrectAnswer string   `json:"correct_answer"`
	Explanation   string   `json:"explanation"`
}

type AIQuizGenerateResponse struct {
	Questions []AIQuizQuestion `json:"questions"`
}
