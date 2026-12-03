package handler_test

// Lane BE-AI (contract C2): route THẬT (SetupAIRoutes) -> AuthMiddleware THẬT (miniredis) -> PermissionChecker
// THẬT (repo quyền giả) -> AIHandler -> AIAssistantService THẬT trên AI backend giả. Không cần Postgres.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	grpcclient "study.com/v1/internal/grpc"
	"study.com/v1/internal/grpc/ai"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

type aiFakeStream struct {
	events []*ai.ChatStreamResponse
	tail   error // trả sau khi hết events (nil = io.EOF)
}

func (s *aiFakeStream) Recv() (*ai.ChatStreamResponse, error) {
	if len(s.events) == 0 {
		if s.tail != nil {
			return nil, s.tail
		}
		return nil, io.EOF
	}
	ev := s.events[0]
	s.events = s.events[1:]
	return ev, nil
}

type aiFakeBackend struct {
	err    error
	stream *aiFakeStream
}

func (f *aiFakeBackend) Health(context.Context) (*ai.HealthResponse, error) {
	return &ai.HealthResponse{Healthy: true, ModelsStatus: map[string]string{"qwen": "loaded"}}, f.err
}
func (f *aiFakeBackend) Chat(_ context.Context, r *ai.ChatRequest) (*ai.ChatResponse, error) {
	return &ai.ChatResponse{Success: true, Response: "ok:" + r.Message, SessionId: r.SessionId, TokensUsed: 3}, f.err
}
func (f *aiFakeBackend) ChatStream(context.Context, *ai.ChatRequest) (grpcclient.AIChatStream, error) {
	return f.stream, nil
}
func (f *aiFakeBackend) GenerateQuiz(context.Context, *ai.GenerateQuizRequest) (*ai.GenerateQuizResponse, error) {
	return &ai.GenerateQuizResponse{Success: true, Questions: []*ai.Question{{Type: "true_false", Question: "Q", Choices: []string{"Đúng", "Sai"}, CorrectAnswer: "Đúng"}}}, f.err
}

type aiFakeHints struct{}

func (aiFakeHints) AssignmentProblem(context.Context, uuid.UUID, uuid.UUID, bool, *uuid.UUID) (*service.CodeHintProblem, error) {
	return &service.CodeHintProblem{Title: "T", LastVerdict: "compilation_error"}, nil
}
func (aiFakeHints) LessonExerciseProblem(context.Context, uuid.UUID, uuid.UUID, bool, *uuid.UUID) (*service.CodeHintProblem, error) {
	return &service.CodeHintProblem{Title: "T"}, nil
}

type aiEnv struct {
	app                    *fiber.App
	studentTok, teacherTok string
}

func newAIEnv(t *testing.T, backend service.AIBackend) *aiEnv {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "ai-route-test-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}

	studentID, teacherID := uuid.New(), uuid.New()
	studentRole, teacherRole := uuid.New(), uuid.New()
	sysRoles := &asFakeSystemRoleRepo{names: map[string]uuid.UUID{"STUDENT": studentRole, "TEACHER": teacherRole}, perms: map[uuid.UUID][]string{
		studentRole: {"COURSES_VIEW"},
		teacherRole: {"COURSES_CREATE", "COURSES_UPDATE_OWN"},
	}}
	userRoles := &asFakeUserSystemRoleRepo{byUser: map[uuid.UUID][]model.UserSystemRole{
		studentID: {{UserID: studentID, SystemRoleID: studentRole, Status: model.UserSystemRoleStatusActive}},
		teacherID: {{UserID: teacherID, SystemRoleID: teacherRole, Status: model.UserSystemRoleStatusActive}},
	}}
	pc := middleware.NewPermissionChecker(userRoles, sysRoles, nil, nil)
	tok := func(id uuid.UUID, role string) string {
		if err := rdb.Set(context.Background(), constants.KeyUserVersion(id.String()), int64(1), 0).Err(); err != nil {
			t.Fatalf("seed user_version: %v", err)
		}
		s, _, err := utils.GenerateTokens(cfg, id, uuid.New(), role, nil, 1)
		if err != nil {
			t.Fatalf("GenerateTokens: %v", err)
		}
		return s
	}
	app := fiber.New()
	svc := service.NewAIAssistantService(backend, aiFakeHints{})
	router.SetupAIRoutes(app.Group("/api"), cfg, handler.NewAIHandler(svc, pc), rdb, pc)
	return &aiEnv{app: app, studentTok: tok(studentID, "STUDENT"), teacherTok: tok(teacherID, "TEACHER")}
}

func (e *aiEnv) do(t *testing.T, method, path, token string, body interface{}) (int, string, []byte) {
	t.Helper()
	code, h, raw := e.doH(t, method, path, token, body)
	return code, h.Get("Content-Type"), raw
}

func (e *aiEnv) doH(t *testing.T, method, path, token string, body interface{}) (int, http.Header, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		r = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := e.app.Test(req, -1)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, raw
}

func decodeMap(t *testing.T, raw []byte) map[string]interface{} {
	t.Helper()
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("body không phải JSON: %s", raw)
	}
	return out
}

func TestAIRoutes_RequireAuth(t *testing.T) {
	env := newAIEnv(t, &aiFakeBackend{})
	for _, p := range []string{"/api/ai/chat", "/api/ai/chat/stream", "/api/ai/code-hint", "/api/ai/quiz/generate"} {
		if code, _, _ := env.do(t, "POST", p, "", map[string]string{"message": "hi"}); code != 401 {
			t.Fatalf("POST %s không token -> %d, muốn 401", p, code)
		}
	}
	if code, _, _ := env.do(t, "GET", "/api/ai/health", "", nil); code != 401 {
		t.Fatalf("GET health không token -> %d", code)
	}
}

func TestAIRoutes_AIDown(t *testing.T) {
	env := newAIEnv(t, nil) // AI_SERVICE_ADDR rỗng / không tạo được client
	code, _, raw := env.do(t, "GET", "/api/ai/health", env.studentTok, nil)
	data, _ := decodeMap(t, raw)["data"].(map[string]interface{})
	if code != 200 || data["healthy"] != false {
		t.Fatalf("health -> %d %s, muốn 200 healthy:false", code, raw)
	}
	code, _, raw = env.do(t, "POST", "/api/ai/chat", env.studentTok, map[string]string{"message": "hi"})
	body := decodeMap(t, raw)
	if code != 503 || body["error"] != "ai_unavailable" || body["code"] != "ai_unavailable" {
		t.Fatalf("chat -> %d %s", code, raw)
	}
	if code, _, raw = env.do(t, "POST", "/api/ai/chat/stream", env.studentTok, map[string]string{"message": "hi"}); code != 503 {
		t.Fatalf("stream -> %d %s", code, raw)
	}
	code, _, raw = env.do(t, "POST", "/api/ai/code-hint", env.studentTok, map[string]interface{}{
		"assignment_id": uuid.NewString(), "language": "cpp", "source_code": "int main(){", "hint_level": 1,
	})
	body = decodeMap(t, raw)
	if code != 503 || body["error"] != "ai_unavailable" || body["error_category"] != "syntax" {
		t.Fatalf("code-hint AI tắt -> %d %s, muốn 503 kèm error_category=syntax", code, raw)
	}
}

func TestAIRoutes_ChatAndValidation(t *testing.T) {
	env := newAIEnv(t, &aiFakeBackend{})
	code, _, raw := env.do(t, "POST", "/api/ai/chat", env.studentTok, map[string]string{"message": "xin chào", "session_id": "s1"})
	data, _ := decodeMap(t, raw)["data"].(map[string]interface{})
	if code != 200 || data["response"] != "ok:xin chào" || data["session_id"] != "s1" || data["tokens_used"] != float64(3) {
		t.Fatalf("chat -> %d %s", code, raw)
	}
	if code, _, raw = env.do(t, "POST", "/api/ai/chat", env.studentTok, map[string]string{"message": ""}); code != 400 {
		t.Fatalf("message rỗng -> %d %s", code, raw)
	}
}

func TestAIRoutes_QuizGenerateTeacherOnly(t *testing.T) {
	env := newAIEnv(t, &aiFakeBackend{})
	body := map[string]interface{}{"content": "Lịch sử", "num_questions": 1, "difficulty": "easy", "language": "vi"}
	if code, _, raw := env.do(t, "POST", "/api/ai/quiz/generate", env.studentTok, body); code != 403 {
		t.Fatalf("học viên tạo quiz -> %d %s, muốn 403", code, raw)
	}
	code, _, raw := env.do(t, "POST", "/api/ai/quiz/generate", env.teacherTok, body)
	data, _ := decodeMap(t, raw)["data"].(map[string]interface{})
	qs, _ := data["questions"].([]interface{})
	if code != 200 || len(qs) != 1 {
		t.Fatalf("giảng viên tạo quiz -> %d %s", code, raw)
	}
}

func sseEvents(t *testing.T, raw []byte) []map[string]interface{} {
	t.Helper()
	var out []map[string]interface{}
	for _, block := range strings.Split(strings.TrimSpace(string(raw)), "\n\n") {
		line := strings.TrimPrefix(block, "data: ")
		var ev map[string]interface{}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("event SSE hỏng %q trong %s", block, raw)
		}
		out = append(out, ev)
	}
	return out
}

func TestAIRoutes_ChatStream(t *testing.T) {
	env := newAIEnv(t, &aiFakeBackend{stream: &aiFakeStream{events: []*ai.ChatStreamResponse{{Chunk: "Xin "}, {Chunk: "chào", IsFinal: true}}}})
	code, hdr, raw := env.doH(t, "POST", "/api/ai/chat/stream", env.studentTok, map[string]string{"message": "hi", "session_id": "s-42"})
	if code != 200 || !strings.HasPrefix(hdr.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream -> %d %q %s", code, hdr.Get("Content-Type"), raw)
	}
	if hdr.Get("X-AI-Session-Id") != "s-42" {
		t.Fatalf("X-AI-Session-Id = %q, muốn id gốc s-42", hdr.Get("X-AI-Session-Id"))
	}
	evs := sseEvents(t, raw)
	if len(evs) != 2 || evs[0]["chunk"] != "Xin " || evs[0]["is_final"] != false || evs[1]["chunk"] != "chào" || evs[1]["is_final"] != true {
		t.Fatalf("events = %v", evs)
	}
	if _, has := evs[0]["session_id"]; has || evs[1]["session_id"] != "s-42" {
		t.Fatalf("session_id chỉ được có ở event cuối và là id gốc: %v", evs)
	}

	// Lỗi giữa chừng (sau chunk đầu): header 200 đã gửi, lỗi báo bằng event {"error":"ai_unavailable"}.
	env = newAIEnv(t, &aiFakeBackend{stream: &aiFakeStream{events: []*ai.ChatStreamResponse{{Chunk: "a"}}, tail: errors.New("rpc Unavailable")}})
	_, _, raw = env.do(t, "POST", "/api/ai/chat/stream", env.studentTok, map[string]string{"message": "hi"})
	evs = sseEvents(t, raw)
	if len(evs) != 2 || evs[1]["error"] != "ai_unavailable" {
		t.Fatalf("lỗi giữa chừng: events = %v", evs)
	}

	// AI không kết nối được ngay từ chunk đầu: 503 JSON, không phải SSE rỗng.
	env = newAIEnv(t, &aiFakeBackend{stream: &aiFakeStream{tail: errors.New("rpc Unavailable")}})
	code, ctype, raw := env.do(t, "POST", "/api/ai/chat/stream", env.studentTok, map[string]string{"message": "hi"})
	if code != 503 || strings.HasPrefix(ctype, "text/event-stream") {
		t.Fatalf("chunk đầu lỗi -> %d %q %s", code, ctype, raw)
	}
}

func TestAIRoutes_CodeHintRateLimitedPerUser(t *testing.T) {
	env := newAIEnv(t, &aiFakeBackend{})
	body := map[string]interface{}{"assignment_id": uuid.NewString(), "language": "go", "source_code": "x", "hint_level": 2}
	for i := 1; i <= 10; i++ {
		code, _, raw := env.do(t, "POST", "/api/ai/code-hint", env.studentTok, body)
		if code != 200 {
			t.Fatalf("lần %d -> %d %s", i, code, raw)
		}
		if i == 1 {
			data, _ := decodeMap(t, raw)["data"].(map[string]interface{})
			if data["error_category"] != "syntax" || data["hint_level"] != float64(2) {
				t.Fatalf("data = %v", data)
			}
		}
	}
	if code, _, _ := env.do(t, "POST", "/api/ai/code-hint", env.studentTok, body); code != 429 {
		t.Fatalf("lần 11 -> %d, muốn 429", code)
	}
	// Hạn mức tính theo user: giảng viên vẫn gọi được.
	if code, _, _ := env.do(t, "POST", "/api/ai/code-hint", env.teacherTok, body); code != 200 {
		t.Fatalf("user khác bị chặn chung hạn mức -> %d", code)
	}
}
