package dto

// DTO của /api/ai/* (contract C2, plans/261129-1800-web-gap-fill/contracts.md). JSON snake_case.

type AIHealthResponse struct {
	Healthy      bool              `json:"healthy"`
	ModelsStatus map[string]string `json:"models_status"`
}

// AIChatRequest: body của POST /api/ai/chat và /api/ai/chat/stream.
type AIChatRequest struct {
	SessionID string `json:"session_id"`
	Message   string `json:"message"`
	Context   string `json:"context"`
}

type AIChatResponse struct {
	SessionID  string `json:"session_id"`
	Response   string `json:"response"`
	TokensUsed int    `json:"tokens_used"`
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
type AIChatStreamEvent struct {
	Chunk     string               `json:"chunk"`
	IsFinal   bool                 `json:"is_final"`
	SessionID string               `json:"session_id,omitempty"`
	Thinking  *AIChatThinkingEvent `json:"thinking,omitempty"`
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
