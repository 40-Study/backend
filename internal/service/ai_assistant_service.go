package service

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"study.com/v1/internal/aiharness"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	grpcclient "study.com/v1/internal/grpc"
	"study.com/v1/internal/grpc/ai"
	"study.com/v1/internal/repository"
)

// AIBackend là seam tới service AI (repo 40-Study/AI): *grpc.AIClient thật, fake trong test. nil = chưa cấu hình.
type AIBackend interface {
	Health(ctx context.Context) (*ai.HealthResponse, error)
	Chat(ctx context.Context, req *ai.ChatRequest) (*ai.ChatResponse, error)
	ChatStream(ctx context.Context, req *ai.ChatRequest) (grpcclient.AIChatStream, error)
	GenerateQuiz(ctx context.Context, req *ai.GenerateQuizRequest) (*ai.GenerateQuizResponse, error)
}

// AIUnavailableCode: mã lỗi ổn định (contract C2) khi service AI chưa cấu hình, không kết nối được, quá giờ
// hoặc tự báo thất bại (success=false). Web hiện "Trợ lý AI tạm không khả dụng" + nút thử lại.
const AIUnavailableCode = "ai_unavailable"

// ErrAIUnavailable -> 503 ai_unavailable. Không bao giờ lộ lỗi gRPC/Python ra client (chỉ log).
var ErrAIUnavailable = &apperr.KnownError{Status: http.StatusServiceUnavailable, Code: AIUnavailableCode, Message: "Trợ lý AI tạm không khả dụng, vui lòng thử lại sau."}

const (
	aiHealthTimeout = 3 * time.Second
	// Qwen 3B chạy CPU trả lời chậm: 60 s cho một câu trả lời trọn, 120 s cho cả luồng stream / tạo quiz.
	aiChatTimeout   = 60 * time.Second
	aiStreamTimeout = 120 * time.Second
	aiQuizTimeout   = 120 * time.Second

	aiMessageMaxRunes = 4000
	aiContextMaxRunes = 8000
	aiSessionIDMaxLen = 100
	aiQuizContentMax  = 20000
)

// aiChatSystemPrompt: vai trò mặc định của trợ lý học tập. Người dùng KHÔNG gửi được system_prompt (contract
// không có trường đó) để không ai tự gỡ giới hạn của trợ lý.
const aiChatSystemPrompt = "Bạn là trợ lý học tập của nền tảng 40Study. Trả lời bằng tiếng Việt (trừ khi người học hỏi bằng ngôn ngữ khác), " +
	"ngắn gọn, đúng trọng tâm, giải thích từng bước để người học tự hiểu. Không bịa thông tin; không chắc thì nói rõ."

// AIAssistantService: chat, stream, health, tạo quiz và gợi ý code (ai_code_hint.go) qua AIBackend.
type AIAssistantService struct {
	backend AIBackend
	hints   CodeHintContextSource
	// platform (tuỳ chọn): cổng tool nền tảng — kiểm đính kèm của lượt chat và thẻ hành động AI đề xuất.
	platform *AIPlatformToolService
	// history (tuỳ chọn): lịch sử chat do server giữ, để nạp lại phiên cho harness khi checkpoint của nó trống (ai_chat_history.go).
	history repository.AIChatTurnRepositoryInterface
}

// SetPlatformTools nối cổng tool nền tảng cho chat qua AI harness (nil = chat không có ngữ cảnh trang/đính kèm/hành động).
func (s *AIAssistantService) SetPlatformTools(p *AIPlatformToolService) { s.platform = p }

// NewAIAssistantService: backend nil = AI chưa cấu hình (mọi route trừ health trả 503 ai_unavailable).
func NewAIAssistantService(backend AIBackend, hints CodeHintContextSource) *AIAssistantService {
	return &AIAssistantService{backend: backend, hints: hints}
}

// logAIError ghi lỗi gốc từ AI để debug; client chỉ nhận ErrAIUnavailable.
func logAIError(op string, err error) error {
	log.Printf("[AI] %s: %v", op, err)
	return ErrAIUnavailable
}

// Health: AI tắt/chưa cấu hình -> healthy:false (200, không 503) để web hiển thị trạng thái thay vì lỗi.
func (s *AIAssistantService) Health(ctx context.Context) dto.AIHealthResponse {
	out := dto.AIHealthResponse{Healthy: false, ModelsStatus: map[string]string{}}
	if client := aiharness.ForFlow(harnessFlowChat); client != nil {
		hctx, cancel := context.WithTimeout(ctx, aiHealthTimeout)
		ok := client.Healthy(hctx)
		cancel()
		if ok {
			out.Healthy = true
			out.ModelsStatus["ai_harness"] = "ready"
		}
	}
	if s.backend == nil {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, aiHealthTimeout)
	defer cancel()
	resp, err := s.backend.Health(ctx)
	if err != nil || resp == nil {
		if err != nil {
			log.Printf("[AI] health: %v", err)
		}
		return out
	}
	if resp.GetHealthy() {
		out.Healthy = true
	}
	for k, v := range resp.GetModelsStatus() {
		out.ModelsStatus[k] = v
	}
	return out
}

// validateChat chuẩn hoá và kiểm body chat (dùng chung cho chat thường và stream).
func validateChat(req *dto.AIChatRequest) error {
	req.Message = strings.TrimSpace(req.Message)
	n := utf8.RuneCountInString(req.Message)
	if n == 0 || n > aiMessageMaxRunes {
		return aiInvalid("Tin nhắn phải từ 1 đến 4000 ký tự.")
	}
	if utf8.RuneCountInString(req.Context) > aiContextMaxRunes {
		return aiInvalid("Ngữ cảnh tối đa 8000 ký tự.")
	}
	req.SessionID = strings.TrimSpace(req.SessionID)
	if len(req.SessionID) > aiSessionIDMaxLen {
		return aiInvalid("session_id tối đa 100 ký tự.")
	}
	if len(req.Attachments) > AIChatMaxAttachments {
		return aiInvalid("Mỗi câu hỏi chỉ đính kèm tối đa 5 mục.")
	}
	return nil
}

// scopedAISessionID: id phiên gửi sang AI = "<user_id>:<session_id của client>". Service AI lưu lịch sử chat theo
// session_id; nếu chuyển nguyên id client thì hai tài khoản gửi cùng session_id sẽ đọc chung lịch sử của nhau.
// Client chỉ thấy id gốc của nó, không bao giờ thấy id đã ghép.
func scopedAISessionID(userID uuid.UUID, clientSessionID string) string {
	return userID.String() + ":" + clientSessionID
}

// chatRequest trả request gửi AI và session_id của client (cấp mới nếu client không gửi).
func chatRequest(userID uuid.UUID, req dto.AIChatRequest) (*ai.ChatRequest, string) {
	sessionID := req.SessionID
	if sessionID == "" {
		// Phiên mới: backend tự cấp id để client gửi lại ở lượt sau.
		sessionID = uuid.NewString()
	}
	in := &ai.ChatRequest{SessionId: scopedAISessionID(userID, sessionID), UserId: userID.String(), Message: req.Message, Context: req.Context, SystemPrompt: aiChatSystemPrompt}
	return in, sessionID
}

// Chat: một câu hỏi -> một câu trả lời trọn.
func (s *AIAssistantService) Chat(ctx context.Context, userID uuid.UUID, req dto.AIChatRequest) (*dto.AIChatResponse, error) {
	return s.ChatWithRole(ctx, userID, "STUDENT", req)
}

// ChatWithRole: như Chat nhưng truyền vai trò đã xác thực cho AI harness.
func (s *AIAssistantService) ChatWithRole(ctx context.Context, userID uuid.UUID, role string, req dto.AIChatRequest) (*dto.AIChatResponse, error) {
	if err := validateChat(&req); err != nil {
		return nil, err
	}
	s.loadHistory(ctx, userID, &req)
	if out, ok := harnessChat(ctx, s.platform, userID, role, req); ok { // AI harness khi cờ "chat" bật
		s.recordExchange(userID, out.SessionID, req.Message, out.Response)
		return out, nil
	}
	if s.backend == nil {
		return nil, ErrAIUnavailable
	}
	in, sessionID := chatRequest(userID, req)
	ctx, cancel := context.WithTimeout(ctx, aiChatTimeout)
	defer cancel()
	resp, err := s.backend.Chat(ctx, in)
	if err != nil {
		return nil, logAIError("chat", err)
	}
	if !resp.GetSuccess() {
		return nil, logAIError("chat", errString(resp.GetError()))
	}
	s.recordExchange(userID, sessionID, req.Message, resp.GetResponse())
	// Không dùng session_id AI trả về: đó là id đã ghép user, client chỉ được nhận id gốc của nó.
	return &dto.AIChatResponse{SessionID: sessionID, Response: resp.GetResponse(), TokensUsed: int(resp.GetTokensUsed())}, nil
}

// OpenChatStream kiểm body rồi mở luồng với ctx riêng (stream sống tới khi handler ghi xong, sau khi handler
// Fiber đã return). Người gọi PHẢI gọi cancel khi kết thúc. Trả kèm session_id gốc của client (header
// X-AI-Session-Id + event cuối).
func (s *AIAssistantService) OpenChatStream(userID uuid.UUID, req dto.AIChatRequest) (grpcclient.AIChatStream, string, context.CancelFunc, error) {
	return s.OpenChatStreamWithRole(userID, "STUDENT", req)
}

// OpenChatStreamWithRole: như OpenChatStream nhưng truyền active_role đã xác thực từ JWT cho AI harness.
func (s *AIAssistantService) OpenChatStreamWithRole(userID uuid.UUID, role string, req dto.AIChatRequest) (grpcclient.AIChatStream, string, context.CancelFunc, error) {
	if err := validateChat(&req); err != nil {
		return nil, "", nil, err
	}
	in, sessionID := chatRequest(userID, req)
	s.loadHistory(context.Background(), userID, &req)
	ctx, cancel := context.WithTimeout(context.Background(), aiStreamTimeout)
	// AI harness khi cờ "chat" bật; lỗi harness -> mở luồng gRPC cũ ngay trong Recv đầu tiên.
	var legacy func() (grpcclient.AIChatStream, error)
	if s.backend != nil {
		legacy = func() (grpcclient.AIChatStream, error) { return s.backend.ChatStream(ctx, in) }
	}
	if stream := newHarnessChatStream(ctx, s.platform, userID, role, req, sessionID, legacy); stream != nil {
		return s.recordStream(stream, userID, sessionID, req.Message), sessionID, cancel, nil
	}
	if s.backend == nil {
		cancel()
		return nil, "", nil, ErrAIUnavailable
	}
	stream, err := s.backend.ChatStream(ctx, in)
	if err != nil {
		cancel()
		return nil, "", nil, logAIError("chat stream", err)
	}
	return s.recordStream(stream, userID, sessionID, req.Message), sessionID, cancel, nil
}

type errString string

func (e errString) Error() string { return "ai reported failure: " + string(e) }
