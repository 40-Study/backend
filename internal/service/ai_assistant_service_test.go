package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	grpcclient "study.com/v1/internal/grpc"
	"study.com/v1/internal/grpc/ai"
)

// fakeAIBackend ghi lại request cuối để test soi prompt; err != nil giả lập AI tắt / gRPC Unavailable.
type fakeAIBackend struct {
	err        error
	health     *ai.HealthResponse
	chat       *ai.ChatResponse
	quiz       *ai.GenerateQuizResponse
	lastChat   *ai.ChatRequest
	lastStream *ai.ChatRequest
	lastQuiz   *ai.GenerateQuizRequest
	chatCalls  int
}

func (f *fakeAIBackend) Health(context.Context) (*ai.HealthResponse, error) { return f.health, f.err }
func (f *fakeAIBackend) Chat(_ context.Context, r *ai.ChatRequest) (*ai.ChatResponse, error) {
	f.chatCalls++
	f.lastChat = r
	return f.chat, f.err
}
func (f *fakeAIBackend) ChatStream(_ context.Context, r *ai.ChatRequest) (grpcclient.AIChatStream, error) {
	f.lastStream = r
	return nil, f.err
}
func (f *fakeAIBackend) GenerateQuiz(_ context.Context, r *ai.GenerateQuizRequest) (*ai.GenerateQuizResponse, error) {
	f.lastQuiz = r
	return f.quiz, f.err
}

func assertKnownStatus(t *testing.T, err error, status int, code string) {
	t.Helper()
	var known *apperr.KnownError
	if !errors.As(err, &known) {
		t.Fatalf("lỗi %v không phải KnownError", err)
	}
	if known.Status != status || known.Code != code {
		t.Fatalf("status/code = %d/%s, muốn %d/%s", known.Status, known.Code, status, code)
	}
}

func TestAIHealth_BackendDownOrMissing_ReportsUnhealthy(t *testing.T) {
	for name, backend := range map[string]AIBackend{
		"chưa cấu hình": nil,
		"AI tắt":        &fakeAIBackend{err: errors.New("connection refused")},
	} {
		got := NewAIAssistantService(backend, nil).Health(context.Background())
		if got.Healthy || got.ModelsStatus == nil {
			t.Fatalf("%s: health = %+v, muốn healthy=false và models_status là map rỗng", name, got)
		}
	}
	up := &fakeAIBackend{health: &ai.HealthResponse{Healthy: true, ModelsStatus: map[string]string{"qwen": "loaded"}}}
	got := NewAIAssistantService(up, nil).Health(context.Background())
	if !got.Healthy || got.ModelsStatus["qwen"] != "loaded" {
		t.Fatalf("health = %+v", got)
	}
}

func TestAIChat_Success_SendsUserAndSystemPrompt(t *testing.T) {
	user := uuid.New()
	b := &fakeAIBackend{chat: &ai.ChatResponse{Success: true, Response: "Xin chào", TokensUsed: 7}}
	out, err := NewAIAssistantService(b, nil).Chat(context.Background(), user, dto.AIChatRequest{Message: "  chào  ", Context: "bài 1"})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if out.Response != "Xin chào" || out.TokensUsed != 7 || out.SessionID == "" {
		t.Fatalf("out = %+v", out)
	}
	if b.lastChat.UserId != user.String() || b.lastChat.Message != "chào" || b.lastChat.Context != "bài 1" || b.lastChat.SystemPrompt == "" {
		t.Fatalf("request gửi AI = %+v", b.lastChat)
	}
	// Phiên mới: client nhận id gốc, AI nhận id đã ghép user.
	if b.lastChat.SessionId != user.String()+":"+out.SessionID {
		t.Fatalf("AI nhận session %q, client nhận %q", b.lastChat.SessionId, out.SessionID)
	}
}

// Bảo mật: hai tài khoản gửi CÙNG session_id không được dùng chung lịch sử phía AI, và mỗi bên chỉ nhận lại id
// gốc của mình (kể cả khi AI echo id đã ghép).
func TestAIChat_SameSessionIDTwoUsers_IsolatedAtAI(t *testing.T) {
	alice, bob := uuid.New(), uuid.New()
	var sent []string
	for _, u := range []uuid.UUID{alice, bob} {
		b := &fakeAIBackend{chat: &ai.ChatResponse{Success: true, SessionId: u.String() + ":shared"}}
		out, err := NewAIAssistantService(b, nil).Chat(context.Background(), u, dto.AIChatRequest{Message: "hi", SessionID: "shared"})
		if err != nil {
			t.Fatalf("Chat: %v", err)
		}
		if out.SessionID != "shared" {
			t.Fatalf("client nhận session %q, muốn id gốc \"shared\"", out.SessionID)
		}
		sent = append(sent, b.lastChat.SessionId)

		sb := &fakeAIBackend{}
		_, sid, cancel, err := NewAIAssistantService(sb, nil).OpenChatStream(u, dto.AIChatRequest{Message: "hi", SessionID: "shared"})
		if err != nil {
			t.Fatalf("OpenChatStream: %v", err)
		}
		cancel()
		if sid != "shared" || sb.lastStream.SessionId != u.String()+":shared" {
			t.Fatalf("stream: client %q, AI %q", sid, sb.lastStream.SessionId)
		}
	}
	if sent[0] == sent[1] {
		t.Fatalf("hai user cùng session_id gửi AI cùng id %q", sent[0])
	}
}

func TestAIChat_Unavailable_Returns503(t *testing.T) {
	cases := map[string]AIBackend{
		"chưa cấu hình":   nil,
		"gRPC lỗi":        &fakeAIBackend{err: errors.New("rpc error: code = Unavailable")},
		"AI báo thất bại": &fakeAIBackend{chat: &ai.ChatResponse{Success: false, Error: "model not loaded"}},
	}
	for name, b := range cases {
		_, err := NewAIAssistantService(b, nil).Chat(context.Background(), uuid.New(), dto.AIChatRequest{Message: "hi"})
		if !errors.Is(err, ErrAIUnavailable) {
			t.Fatalf("%s: err = %v, muốn ErrAIUnavailable", name, err)
		}
		assertKnownStatus(t, err, http.StatusServiceUnavailable, AIUnavailableCode)
	}
}

func TestAIChat_Validation(t *testing.T) {
	b := &fakeAIBackend{chat: &ai.ChatResponse{Success: true}}
	svc := NewAIAssistantService(b, nil)
	for name, req := range map[string]dto.AIChatRequest{
		"rỗng":           {Message: "   "},
		"quá 4000 ký tự": {Message: strings.Repeat("ă", 4001)},
		"session dài":    {Message: "hi", SessionID: strings.Repeat("x", 101)},
	} {
		_, err := svc.Chat(context.Background(), uuid.New(), req)
		if err == nil {
			t.Fatalf("%s: không bị từ chối", name)
		}
		assertKnownStatus(t, err, http.StatusBadRequest, "ERR_VALIDATION")
	}
	if b.chatCalls != 0 {
		t.Fatalf("body sai vẫn gọi AI %d lần", b.chatCalls)
	}
	// Đúng 4000 ký tự tiếng Việt (đếm theo rune, không theo byte) phải qua.
	if _, err := svc.Chat(context.Background(), uuid.New(), dto.AIChatRequest{Message: strings.Repeat("ă", 4000)}); err != nil {
		t.Fatalf("4000 rune bị từ chối: %v", err)
	}
}

func TestAIGenerateQuiz_ValidatesAndMaps(t *testing.T) {
	b := &fakeAIBackend{quiz: &ai.GenerateQuizResponse{Success: true, Questions: []*ai.Question{
		{Type: "fill_blank", Question: "2+2=?", CorrectAnswer: "4"},
	}}}
	svc := NewAIAssistantService(b, nil)
	ok := dto.AIQuizGenerateRequest{Content: "Phép cộng", NumQuestions: 1, Difficulty: "easy", Language: "vi"}
	out, err := svc.GenerateQuiz(context.Background(), ok)
	if err != nil {
		t.Fatalf("GenerateQuiz: %v", err)
	}
	if len(out.Questions) != 1 || out.Questions[0].Choices == nil || out.Questions[0].CorrectAnswer != "4" {
		t.Fatalf("questions = %+v (choices phải là [] chứ không nil)", out.Questions)
	}
	if b.lastQuiz.NumQuestions != 1 || b.lastQuiz.Language != "vi" {
		t.Fatalf("request gửi AI = %+v", b.lastQuiz)
	}
	for name, mut := range map[string]func(r *dto.AIQuizGenerateRequest){
		"0 câu":        func(r *dto.AIQuizGenerateRequest) { r.NumQuestions = 0 },
		"21 câu":       func(r *dto.AIQuizGenerateRequest) { r.NumQuestions = 21 },
		"độ khó sai":   func(r *dto.AIQuizGenerateRequest) { r.Difficulty = "extreme" },
		"ngôn ngữ sai": func(r *dto.AIQuizGenerateRequest) { r.Language = "fr" },
		"rỗng":         func(r *dto.AIQuizGenerateRequest) { r.Content = " " },
	} {
		r := ok
		mut(&r)
		if _, err := svc.GenerateQuiz(context.Background(), r); err == nil {
			t.Fatalf("%s: không bị từ chối", name)
		}
	}
	if _, err := NewAIAssistantService(nil, nil).GenerateQuiz(context.Background(), ok); !errors.Is(err, ErrAIUnavailable) {
		t.Fatalf("AI chưa cấu hình: err = %v", err)
	}
}
