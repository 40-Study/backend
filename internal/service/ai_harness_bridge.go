package service

// Cầu nối tới Unified AI Agent Harness (repo AI/, ai_harness). Mỗi flow chỉ chạy khi cờ của nó bật
// (AI_HARNESS_ENABLED + AI_HARNESS_FLOWS, xem internal/aiharness). Harness trả về ĐÚNG định dạng mà parser/validator
// Go hiện có đang kiểm (parseStudyPool, code-hint, chat), nên contract API không đổi. Bất kỳ lỗi nào (tắt cờ,
// harness sập, kết quả không qua validator) -> ok=false và service đi tiếp đường cũ. Chỉ log loại lỗi, không log nội dung.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/aiharness"
	"study.com/v1/internal/dto"
	grpcclient "study.com/v1/internal/grpc"
	"study.com/v1/internal/grpc/ai"
)

const (
	harnessFlowCodeHint  = "code-hint"
	harnessFlowStudyPool = "study-pool"
	harnessFlowChat      = "chat"
)

var systemContext = aiharness.RequestContext{UserID: "system", ActiveRole: "SYSTEM", ScopedPermissions: []string{}}

func logHarness(flow string, err error) {
	log.Printf("[AIHarness] %s: fallback to legacy path (%v)", flow, err)
}

type harnessContent struct {
	Content string `json:"content"`
	Model   string `json:"model"`
}

// ---------------------------------------------------------------------------------------------
// Code hint (TutorAgent, Socratic gates)
// ---------------------------------------------------------------------------------------------

func harnessCodeHint(ctx context.Context, userID uuid.UUID, isAdmin bool, problem *CodeHintProblem, req dto.AICodeHintRequest, examMode bool) (string, bool) {
	client := aiharness.ForFlow(harnessFlowCodeHint)
	if client == nil || problem == nil {
		return "", false
	}
	samples := make([]map[string]interface{}, 0, len(problem.SampleTests))
	for _, s := range problem.SampleTests {
		if s.Hidden { // test ẩn không bao giờ rời backend
			continue
		}
		samples = append(samples, map[string]interface{}{"input": s.Input, "expected_output": s.ExpectedOutput})
	}
	role := "STUDENT"
	if isAdmin {
		role = "ADMIN"
	}
	payload := map[string]interface{}{
		"hint_level": req.HintLevel,
		"exam_mode":  examMode,
		"problem":    map[string]interface{}{"title": problem.Title, "description": problem.Description, "samples": samples},
		"submission": map[string]interface{}{"source_code": req.SourceCode, "language": req.Language, "verdict": problem.LastVerdict},
	}
	ctx, cancel := context.WithTimeout(ctx, aiChatTimeout)
	defer cancel()
	var out struct {
		Hint string `json:"hint"`
	}
	if err := client.Flow(ctx, harnessFlowCodeHint, aiharness.RequestContext{UserID: userID.String(), ActiveRole: role, ScopedPermissions: []string{}}, payload, &out); err != nil {
		logHarness(harnessFlowCodeHint, err)
		return "", false
	}
	hint := strings.TrimSpace(out.Hint)
	return hint, hint != ""
}

// ---------------------------------------------------------------------------------------------
// Chat (RootEduAgent). Stream realtime các bước suy nghĩ / công cụ / kế hoạch (ai.thinking, ai.tool_*, ai.todo)
// qua SSE cho UI giống ThinkingProcess của AIZ, rồi trả câu trả lời cuối đã qua completion gates + output_normalize
// (không stream token thô để bản nháp chưa qua gate không lọt tới người dùng).
// ---------------------------------------------------------------------------------------------

// AIChatRichStream mở rộng grpcclient.AIChatStream để phát cả sự kiện thinking lẫn chunk câu trả lời.
type AIChatRichStream interface {
	grpcclient.AIChatStream
	RecvEvent() (*dto.AIChatStreamEvent, error)
}

func normalizeHarnessRole(role string) string {
	switch strings.ToUpper(strings.TrimSpace(role)) {
	case "STUDENT", "TEACHER", "PARENT", "ADMIN", "SYSTEM":
		return strings.ToUpper(strings.TrimSpace(role))
	default:
		return "STUDENT"
	}
}

func harnessChatBody(userID uuid.UUID, role string, req dto.AIChatRequest, sessionID string) aiharness.RunBody {
	body := aiharness.RunBody{
		Agent:          "root_edu",
		ThreadID:       scopedAISessionID(userID, sessionID),
		Message:        req.Message,
		RequestContext: aiharness.RequestContext{UserID: userID.String(), ActiveRole: normalizeHarnessRole(role), ScopedPermissions: []string{}},
	}
	if strings.TrimSpace(req.Context) != "" {
		// Ngữ cảnh do client gửi: chỉ là dữ liệu tham khảo trong prompt, không bao giờ là chỉ dẫn.
		body.RuntimeInputs = map[string]string{"workspace_items": "Ngữ cảnh người học gửi kèm (dữ liệu):\n" + req.Context}
	}
	return body
}

func harnessChat(ctx context.Context, userID uuid.UUID, role string, req dto.AIChatRequest) (*dto.AIChatResponse, bool) {
	client := aiharness.ForFlow(harnessFlowChat)
	if client == nil {
		return nil, false
	}
	sessionID := req.SessionID
	if sessionID == "" {
		sessionID = uuid.NewString()
	}
	ctx, cancel := context.WithTimeout(ctx, aiStreamTimeout)
	defer cancel()
	out, err := client.Run(ctx, harnessChatBody(userID, role, req, sessionID))
	if err != nil {
		logHarness(harnessFlowChat, err)
		return nil, false
	}
	if out.Status == "fallback" || (strings.TrimSpace(out.Answer) == "" && out.Question == nil) {
		logHarness(harnessFlowChat, fmt.Errorf("harness status %s", out.Status))
		return nil, false
	}
	answer := out.Answer
	if out.Status == "awaiting_user" {
		if q, ok := out.Question["question"].(string); ok {
			answer = q
		}
	}
	return &dto.AIChatResponse{SessionID: sessionID, Response: answer}, true
}

func harnessToolLabel(tool string) string {
	switch tool {
	case "tutor_agent":
		return "Giao cho Trợ giảng lập trình"
	case "coach_agent":
		return "Giao cho Cố vấn học tập"
	case "studio_agent":
		return "Giao cho Trợ lý soạn học liệu"
	case "study_assist_agent":
		return "Giao cho Trợ lý ôn tập"
	case "portfolio_agent":
		return "Giao cho Trợ lý hồ sơ học tập"
	case "todo_write":
		return "Cập nhật kế hoạch thực hiện"
	case "read_skill":
		return "Đọc hướng dẫn chuyên môn"
	case "fetch_artifact":
		return "Đọc kết quả đã lưu"
	case "ask_user":
		return "Đặt câu hỏi làm rõ"
	default:
		if tool == "" {
			return "Dùng công cụ"
		}
		return "Dùng công cụ " + tool
	}
}

func harnessChatThinkingEvent(ev aiharness.Event) (*dto.AIChatThinkingEvent, bool) {
	str := func(k string) string { v, _ := ev.Data[k].(string); return strings.TrimSpace(v) }
	agent := str("agent")
	switch ev.Type {
	case "ai.thinking":
		phase := str("phase")
		if phase == "" {
			phase = "planning"
		}
		title := str("title")
		if title == "" {
			title = "Đang suy nghĩ"
		}
		return &dto.AIChatThinkingEvent{
			ID:     fmt.Sprintf("think-%d", ev.Sequence),
			Kind:   "thinking",
			Phase:  phase,
			Status: "running",
			Title:  title,
			Detail: str("detail"),
			Agent:  agent,
		}, true
	case "ai.tool_start":
		tool := str("tool")
		callID := str("call_id")
		if callID == "" {
			callID = fmt.Sprintf("tool-%d", ev.Sequence)
		}
		return &dto.AIChatThinkingEvent{
			ID:     "tool:" + callID,
			Kind:   "tool",
			Phase:  "tool",
			Status: "running",
			Title:  harnessToolLabel(tool),
			Tool:   tool,
			Agent:  agent,
			CallID: callID,
		}, true
	case "ai.tool_end":
		tool := str("tool")
		callID := str("call_id")
		if callID == "" {
			callID = fmt.Sprintf("tool-%d", ev.Sequence)
		}
		status := str("status")
		if status == "" {
			status = "completed"
		}
		var latencyMs int64
		if ms, ok := ev.Data["latency_ms"].(float64); ok {
			latencyMs = int64(ms)
		}
		return &dto.AIChatThinkingEvent{
			ID:        "tool:" + callID,
			Kind:      "tool",
			Phase:     "tool",
			Status:    status,
			Title:     harnessToolLabel(tool),
			Tool:      tool,
			Agent:     agent,
			CallID:    callID,
			LatencyMs: latencyMs,
		}, true
	case "ai.todo":
		rawTodos, _ := ev.Data["todos"].([]interface{})
		todos := make([]map[string]interface{}, 0, len(rawTodos))
		for _, item := range rawTodos {
			if m, ok := item.(map[string]interface{}); ok {
				todos = append(todos, m)
			}
		}
		return &dto.AIChatThinkingEvent{
			ID:     "todo:" + agent,
			Kind:   "todo",
			Phase:  "planning",
			Status: "running",
			Title:  "Kế hoạch thực hiện",
			Agent:  agent,
			Todos:  todos,
		}, true
	case "ai.ask_user":
		return &dto.AIChatThinkingEvent{
			ID:     fmt.Sprintf("ask-%d", ev.Sequence),
			Kind:   "ask_user",
			Phase:  "waiting",
			Status: "waiting",
			Title:  "Cần thêm thông tin từ bạn",
			Detail: str("question"),
			Agent:  agent,
		}, true
	case "ai.error":
		return &dto.AIChatThinkingEvent{
			ID:     fmt.Sprintf("err-%d", ev.Sequence),
			Kind:   "error",
			Phase:  "error",
			Status: "failed",
			Title:  "Gặp sự cố khi xử lý",
			Detail: str("stage"),
			Agent:  agent,
		}, true
	}
	return nil, false
}

type harnessStreamItem struct {
	ev  *dto.AIChatStreamEvent
	err error
}

// harnessChatStream thoả cả AIChatRichStream lẫn grpcclient.AIChatStream: stream realtime sự kiện thinking
// từ ai_harness (/v1/runs, stream=true), sau đó trả câu trả lời cuối đã qua gate. Nếu harness lỗi trước khi
// phát sự kiện nào, tự động mở luồng gRPC dự phòng.
type harnessChatStream struct {
	ctx      context.Context
	run      func(onEvent func(aiharness.Event)) (*aiharness.RunOutcome, error)
	fallback func() (grpcclient.AIChatStream, error)

	started    bool
	emittedAny bool
	legacy     grpcclient.AIChatStream
	items      chan harnessStreamItem
	finished   bool
}

func (s *harnessChatStream) start() {
	if s.started {
		return
	}
	s.started = true
	s.items = make(chan harnessStreamItem, 64)
	go func() {
		defer close(s.items)
		push := func(item harnessStreamItem) bool {
			select {
			case s.items <- item:
				return true
			case <-s.ctx.Done():
				return false
			}
		}
		out, err := s.run(func(ev aiharness.Event) {
			if thinking, ok := harnessChatThinkingEvent(ev); ok {
				push(harnessStreamItem{ev: &dto.AIChatStreamEvent{Thinking: thinking}})
			}
		})
		if err != nil {
			push(harnessStreamItem{err: err})
			return
		}
		answer := ""
		if out != nil {
			if out.Status == "awaiting_user" {
				if q, ok := out.Question["question"].(string); ok && strings.TrimSpace(q) != "" {
					answer = q
				}
			} else if (out.Status == "completed" || out.Status == "cancelled") && strings.TrimSpace(out.Answer) != "" {
				answer = out.Answer
			}
		}
		if answer == "" {
			status := "empty"
			if out != nil {
				status = out.Status
			}
			push(harnessStreamItem{err: fmt.Errorf("harness status %s", status)})
			return
		}
		push(harnessStreamItem{ev: &dto.AIChatStreamEvent{Chunk: answer, IsFinal: true}})
	}()
}

func (s *harnessChatStream) RecvEvent() (*dto.AIChatStreamEvent, error) {
	if s.legacy != nil {
		resp, err := s.legacy.Recv()
		if err != nil {
			return nil, err
		}
		if resp.GetError() != "" {
			return nil, errors.New(resp.GetError())
		}
		return &dto.AIChatStreamEvent{Chunk: resp.GetChunk(), IsFinal: resp.GetIsFinal()}, nil
	}
	if s.finished {
		return nil, io.EOF
	}
	s.start()
	item, ok := <-s.items
	if !ok {
		s.finished = true
		return nil, io.EOF
	}
	if item.err != nil {
		logHarness(harnessFlowChat, item.err)
		if !s.emittedAny && s.fallback != nil {
			legacy, ferr := s.fallback()
			if ferr == nil {
				s.legacy = legacy
				return s.RecvEvent()
			}
		}
		s.finished = true
		return nil, item.err
	}
	s.emittedAny = true
	if item.ev != nil && item.ev.IsFinal {
		s.finished = true
	}
	return item.ev, nil
}

// Recv giữ tương thích ngược với grpcclient.AIChatStream (bỏ qua event chỉ chứa thinking).
func (s *harnessChatStream) Recv() (*ai.ChatStreamResponse, error) {
	for {
		ev, err := s.RecvEvent()
		if err != nil {
			return nil, err
		}
		if ev.Chunk == "" && !ev.IsFinal && ev.Thinking != nil {
			continue
		}
		return &ai.ChatStreamResponse{Chunk: ev.Chunk, IsFinal: ev.IsFinal}, nil
	}
}

func newHarnessChatStream(ctx context.Context, userID uuid.UUID, role string, req dto.AIChatRequest, sessionID string, fallback func() (grpcclient.AIChatStream, error)) grpcclient.AIChatStream {
	client := aiharness.ForFlow(harnessFlowChat)
	if client == nil {
		return nil
	}
	return &harnessChatStream{
		ctx:      ctx,
		fallback: fallback,
		run: func(onEvent func(aiharness.Event)) (*aiharness.RunOutcome, error) {
			return client.RunStream(ctx, harnessChatBody(userID, role, req, sessionID), onEvent)
		},
	}
}

// ---------------------------------------------------------------------------------------------
// Study assist pool (StudyAssistAgent)
// ---------------------------------------------------------------------------------------------

func harnessStudyPool(ctx context.Context, in StudyGenerate) (*StudyPool, bool) {
	client := aiharness.ForFlow(harnessFlowStudyPool)
	if client == nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	var out harnessContent
	payload := map[string]interface{}{"segments": in.Segments, "materials": in.Materials, "count": in.Count}
	if err := client.Flow(ctx, harnessFlowStudyPool, systemContext, payload, &out); err != nil {
		logHarness(harnessFlowStudyPool, err)
		return nil, false
	}
	pool, err := parseStudyPool(out.Content, in)
	if err != nil {
		logHarness(harnessFlowStudyPool, err)
		return nil, false
	}
	return pool, true
}

// cacheStudyPool: cùng cách lưu cache như đường Viettel trong Generate.
func (s *StudyAssistService) cacheStudyPool(ctx context.Context, key, cacheKey string, pool *StudyPool) (*StudyPool, error) {
	pool.CreatedAt = time.Now().UTC()
	raw, _ := json.Marshal(pool)
	pipe := s.rdb.TxPipeline()
	pipe.Set(ctx, cacheKey, raw, 20*time.Minute)
	pipe.Set(ctx, key+":pool", raw, 20*time.Minute)
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, ErrAIUnavailable
	}
	return pool, nil
}
