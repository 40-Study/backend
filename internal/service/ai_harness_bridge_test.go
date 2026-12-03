package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/aiharness"
	"study.com/v1/internal/dto"
	grpcclient "study.com/v1/internal/grpc"
	"study.com/v1/internal/grpc/ai"
)

// fakeHarness: server giả lập ai_harness, ghi lại payload theo flow và trả response cấu hình sẵn.
type fakeHarness struct {
	t        *testing.T
	payloads map[string]map[string]interface{}
	reply    map[string]func(w http.ResponseWriter)
}

func startHarness(t *testing.T, flows string, reply map[string]func(w http.ResponseWriter)) *fakeHarness {
	t.Helper()
	f := &fakeHarness{t: t, payloads: map[string]map[string]interface{}{}, reply: reply}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var sec int64
		fmt.Sscan(r.Header.Get("X-Harness-Timestamp"), &sec)
		if _, sig := aiharness.Sign("secret", body, time.Unix(sec, 0)); sig != r.Header.Get("X-Harness-Signature") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var in map[string]interface{}
		_ = json.Unmarshal(body, &in)
		key := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/v1/flows/"), "/v1/")
		f.payloads[key] = in
		if h, ok := f.reply[key]; ok {
			h(w)
			return
		}
		w.WriteHeader(http.StatusUnprocessableEntity)
	}))
	t.Cleanup(srv.Close)
	flowSet := map[string]bool{}
	for _, name := range strings.Split(flows, ",") {
		flowSet[name] = true
	}
	restore := aiharness.SetDefault(aiharness.Config{Enabled: true, URL: srv.URL, Secret: "secret", Flows: flowSet, Timeout: 5 * time.Second})
	t.Cleanup(restore)
	return f
}

func jsonReply(v interface{}) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { _ = json.NewEncoder(w).Encode(v) }
}

func TestHarnessFlagsOffKeepLegacyPaths(t *testing.T) {
	restore := aiharness.SetDefault(aiharness.Config{})
	defer restore()
	if _, ok := newSessionEvalLLM(nil).(*harnessSessionEvalLLM); ok {
		t.Fatal("flag off must keep the Viettel evaluator")
	}
	if _, ok := harnessCodeHint(context.Background(), uuid.New(), false, &CodeHintProblem{}, dto.AICodeHintRequest{}, false); ok {
		t.Fatal("flag off must not call harness")
	}
	if newHarnessChatStream(context.Background(), nil, uuid.New(), "STUDENT", dto.AIChatRequest{}, "s", nil) != nil {
		t.Fatal("flag off must not wrap stream")
	}
}

type fakeEvalLLM struct{ called bool }

func (f *fakeEvalLLM) Configured() bool  { return true }
func (f *fakeEvalLLM) ModelName() string { return "viettel-x" }
func (f *fakeEvalLLM) Evaluate(context.Context, sessionEvalPromptPayload) (*dto.SessionAIAnalysisDTO, error) {
	f.called = true
	return &dto.SessionAIAnalysisDTO{Headline: "legacy"}, nil
}

func TestHarnessSessionEvalUsesHarnessThenFallsBack(t *testing.T) {
	analysis := `{"headline":"An tập trung tốt","summary":"Tóm tắt.","strengths":["a"],"parent_action_items":["b"]}`
	startHarness(t, "session-evaluation", map[string]func(http.ResponseWriter){
		"session-evaluation": jsonReply(map[string]string{"content": analysis, "model": "DeepSeek-V4-Flash"}),
	})
	legacy := &fakeEvalLLM{}
	llm := &harnessSessionEvalLLM{flow: aiharness.ForFlow("session-evaluation").Flow, fallback: legacy}
	out, err := llm.Evaluate(context.Background(), sessionEvalPromptPayload{SourceType: "video", SessionTitle: "T"})
	if err != nil || out.Headline != "An tập trung tốt" || legacy.called {
		t.Fatalf("harness path: %v %+v called=%v", err, out, legacy.called)
	}
	if llm.ModelName() != "ai_harness|viettel-x" {
		t.Fatalf("model name %q", llm.ModelName())
	}

	broken := &harnessSessionEvalLLM{flow: func(context.Context, string, aiharness.RequestContext, interface{}, interface{}) error {
		return aiharness.ErrFlowFailed
	}, fallback: legacy}
	out, err = broken.Evaluate(context.Background(), sessionEvalPromptPayload{})
	if err != nil || out.Headline != "legacy" || !legacy.called {
		t.Fatalf("fallback path: %v %+v", err, out)
	}
}

func TestHarnessCodeHintStripsHiddenTestsAndSetsExamMode(t *testing.T) {
	f := startHarness(t, "code-hint", map[string]func(http.ResponseWriter){"code-hint": jsonReply(map[string]string{"hint": " Em xem lại điều kiện dừng. "})})
	problem := &CodeHintProblem{Title: "Tổng", SampleTests: []CodeHintSample{{Input: "1", ExpectedOutput: "1"}, {Input: "SECRET", ExpectedOutput: "X", Hidden: true}}}
	hint, ok := harnessCodeHint(context.Background(), uuid.New(), false, problem, dto.AICodeHintRequest{HintLevel: 2, SourceCode: "x", Language: "python"}, true)
	if !ok || hint != "Em xem lại điều kiện dừng." {
		t.Fatalf("hint %q ok=%v", hint, ok)
	}
	raw, _ := json.Marshal(f.payloads["code-hint"])
	if strings.Contains(string(raw), "SECRET") || !strings.Contains(string(raw), `"exam_mode":true`) || !strings.Contains(string(raw), `"active_role":"STUDENT"`) {
		t.Fatalf("payload %s", raw)
	}
}

type fakeLegacyStream struct{ sent bool }

func (s *fakeLegacyStream) Recv() (*ai.ChatStreamResponse, error) {
	if s.sent {
		return nil, io.EOF
	}
	s.sent = true
	return &ai.ChatStreamResponse{Chunk: "legacy", IsFinal: true}, nil
}

func TestHarnessChatStreamAnswersAndFallsBack(t *testing.T) {
	startHarness(t, "chat", map[string]func(http.ResponseWriter){"runs": jsonReply(map[string]interface{}{"status": "completed", "answer": "Xin chào"})})
	stream := newHarnessChatStream(context.Background(), nil, uuid.New(), "STUDENT", dto.AIChatRequest{Message: "hi"}, "s1", nil)
	first, err := stream.Recv()
	if err != nil || first.Chunk != "Xin chào" || !first.IsFinal {
		t.Fatalf("first %+v %v", first, err)
	}
	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("want EOF, got %v", err)
	}

	startHarness(t, "chat", nil) // every call -> 422
	legacy := &fakeLegacyStream{}
	stream = newHarnessChatStream(context.Background(), nil, uuid.New(), "STUDENT", dto.AIChatRequest{Message: "hi"}, "s1", func() (grpcclient.AIChatStream, error) { return legacy, nil })
	first, err = stream.Recv()
	if err != nil || first.Chunk != "legacy" {
		t.Fatalf("fallback %+v %v", first, err)
	}
}

func TestHarnessChatStreamStreamsThinkingEventsAndFinalAnswer(t *testing.T) {
	result, _ := json.Marshal(map[string]interface{}{
		"ok":     true,
		"result": map[string]interface{}{"status": "completed", "answer": "Vòng lặp for dùng để lặp qua phần tử."},
	})
	sse := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: ai.thinking\ndata: {\"type\":\"ai.thinking\",\"sequence\":1,\"data\":{\"phase\":\"context\",\"title\":\"Chuẩn bị ngữ cảnh\"}}\n\n")
		fmt.Fprint(w, "event: ai.tool_start\ndata: {\"type\":\"ai.tool_start\",\"sequence\":2,\"data\":{\"tool\":\"tutor_agent\",\"call_id\":\"c1\"}}\n\n")
		fmt.Fprint(w, "event: ai.tool_end\ndata: {\"type\":\"ai.tool_end\",\"sequence\":3,\"data\":{\"tool\":\"tutor_agent\",\"call_id\":\"c1\",\"status\":\"completed\",\"latency_ms\":85}}\n\n")
		fmt.Fprint(w, "event: ai.todo\ndata: {\"type\":\"ai.todo\",\"sequence\":4,\"data\":{\"todos\":[{\"id\":\"1\",\"content\":\"Giải thích ngắn\",\"status\":\"completed\"}]}}\n\n")
		fmt.Fprintf(w, "event: ai.result\ndata: %s\n\n", result)
	}
	f := startHarness(t, "chat", map[string]func(http.ResponseWriter){"runs": sse})
	raw := newHarnessChatStream(context.Background(), nil, uuid.New(), "TEACHER", dto.AIChatRequest{Message: "for là gì"}, "s2", nil)
	rich, ok := raw.(AIChatRichStream)
	if !ok {
		t.Fatal("harness stream must implement AIChatRichStream")
	}
	var got []*dto.AIChatStreamEvent
	for {
		ev, err := rich.RecvEvent()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("RecvEvent: %v", err)
		}
		got = append(got, ev)
	}
	if len(got) != 5 {
		t.Fatalf("want 5 events (4 thinking + 1 final), got %d: %+v", len(got), got)
	}
	if got[0].Thinking == nil || got[0].Thinking.Phase != "context" {
		t.Fatalf("ev[0] = %+v", got[0])
	}
	if got[1].Thinking == nil || got[1].Thinking.Tool != "tutor_agent" || got[1].Thinking.Status != "running" {
		t.Fatalf("ev[1] = %+v", got[1])
	}
	if got[2].Thinking == nil || got[2].Thinking.LatencyMs != 85 || got[2].Thinking.Status != "completed" {
		t.Fatalf("ev[2] = %+v", got[2])
	}
	if got[3].Thinking == nil || got[3].Thinking.Kind != "todo" || len(got[3].Thinking.Todos) != 1 {
		t.Fatalf("ev[3] = %+v", got[3])
	}
	if !got[4].IsFinal || got[4].Chunk != "Vòng lặp for dùng để lặp qua phần tử." {
		t.Fatalf("ev[4] = %+v", got[4])
	}
	rc, _ := f.payloads["runs"]["request_context"].(map[string]interface{})
	if rc["active_role"] != "TEACHER" {
		t.Fatalf("active_role = %v, want TEACHER", rc["active_role"])
	}
}

func TestHarnessChatJSON(t *testing.T) {
	f := startHarness(t, "chat", map[string]func(http.ResponseWriter){"runs": jsonReply(map[string]interface{}{"status": "completed", "answer": "OK"})})
	user := uuid.New()
	out, ok := harnessChat(context.Background(), nil, user, "STUDENT", dto.AIChatRequest{Message: "hi", SessionID: "abc", Context: "Bài 1"})
	if !ok || out.Response != "OK" || out.SessionID != "abc" {
		t.Fatalf("%+v %v", out, ok)
	}
	if f.payloads["runs"]["thread_id"] != user.String()+":abc" {
		t.Fatalf("thread must be user-scoped: %v", f.payloads["runs"]["thread_id"])
	}
}

func TestHarnessStudyPoolValidatedByGoParser(t *testing.T) {
	pool := `{"is_teachable":true,"summary":["a"],"questions":[{"question":"Q?","options":["a","b","c","d"],"correct_answer":1,"explanation":"e","difficulty":"easy","source_start":0,"source_end":20}]}`
	startHarness(t, "study-pool", map[string]func(http.ResponseWriter){"study-pool": jsonReply(map[string]string{"content": pool})})
	in := StudyGenerate{Count: 1, Segments: []StudySegment{{Start: 0, End: 30, Text: "for"}}}
	got, ok := harnessStudyPool(context.Background(), in)
	if !ok || len(got.Questions) != 1 || got.Questions[0].ID == "" {
		t.Fatalf("%+v %v", got, ok)
	}
	bad := strings.Replace(pool, `"source_end":20`, `"source_end":99`, 1)
	startHarness(t, "study-pool", map[string]func(http.ResponseWriter){"study-pool": jsonReply(map[string]string{"content": bad})})
	if _, ok := harnessStudyPool(context.Background(), in); ok {
		t.Fatal("out-of-range source must be rejected by Go validator")
	}
}

func TestHarnessStudioStreamsEventsAndValidatesArtifact(t *testing.T) {
	correct := 1
	artifact := TeachingArtifact{Kind: "quiz", Title: "Vòng lặp", Questions: []TeachingQuestion{{Question: "Q?", Options: []string{"a", "b", "c", "d"}, CorrectAnswer: &correct, Explanation: "e"}}}
	result, _ := json.Marshal(map[string]interface{}{"ok": true, "result": map[string]interface{}{"message": "Đã tạo.", "artifact": artifact}})
	sse := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: ai.tool_start\ndata: {\"type\":\"ai.tool_start\",\"sequence\":1,\"data\":{\"tool\":\"generate_quiz_artifact\",\"call_id\":\"c1\"}}\n\n")
		fmt.Fprint(w, "event: ai.tool_end\ndata: {\"type\":\"ai.tool_end\",\"sequence\":2,\"data\":{\"tool\":\"generate_quiz_artifact\",\"call_id\":\"c1\",\"status\":\"completed\",\"latency_ms\":12}}\n\n")
		fmt.Fprintf(w, "event: ai.result\ndata: %s\n\n", result)
	}
	f := startHarness(t, "studio", map[string]func(http.ResponseWriter){"studio": sse})
	var events []DesignEvent
	s := &OpenDesignService{}
	res, ok := s.runHarnessStudio(context.Background(), uuid.NewString(), DesignRequest{RequestID: "rq", Output: "quiz", Count: 1, Prompt: "1 câu"}, nil, newDesignTracker("rq", func(e DesignEvent) { events = append(events, e) }))
	if !ok || res.Artifact.Title != "Vòng lặp" || res.Message != "Đã tạo." {
		t.Fatalf("%+v %v", res, ok)
	}
	if len(res.Steps) < 2 || events[0].Tool != "generate_quiz_artifact" {
		t.Fatalf("events %+v", events)
	}
	// The run carries an actor token (teacher) so the studio tools can call the platform gateway back.
	payload, _ := f.payloads["studio"]["payload"].(map[string]interface{})
	actor, err := VerifyAIActorToken("secret", fmt.Sprint(payload["platform_actor"]), time.Now())
	if err != nil || actor.Role != "TEACHER" {
		t.Fatalf("studio payload must carry a teacher actor token: %v %+v", err, actor)
	}
	// Kind mismatch is rejected -> legacy loop runs.
	if _, ok := s.runHarnessStudio(context.Background(), uuid.NewString(), DesignRequest{RequestID: "rq2", Output: "slides", Count: 1}, nil, newDesignTracker("rq2", nil)); ok {
		t.Fatal("artifact of the wrong kind must not be accepted")
	}
	// Direct Q&A reply without artifact is accepted as conversational chat.
	chatResult, _ := json.Marshal(map[string]interface{}{"ok": true, "result": map[string]interface{}{"message": "Props là dữ liệu truyền từ component cha xuống con.", "artifact": nil}})
	startHarness(t, "studio", map[string]func(http.ResponseWriter){
		"studio": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: ai.result\ndata: %s\n\n", chatResult)
		},
	})
	chatRes, chatOK := s.runHarnessStudio(context.Background(), uuid.NewString(), DesignRequest{RequestID: "rq3", Output: "slides", Count: 5, Prompt: "Props là gì?"}, nil, newDesignTracker("rq3", nil))
	if !chatOK || chatRes.Artifact != nil || !strings.Contains(chatRes.Message, "Props") {
		t.Fatalf("expected direct chat answer without artifact, got %+v %v", chatRes, chatOK)
	}
}
