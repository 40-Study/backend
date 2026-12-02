package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
)

type fakeDesignWorkspace struct{ lesson uuid.UUID }

func (f fakeDesignWorkspace) Outline(context.Context, uuid.UUID) ([]DesignCourseOutline, error) {
	return []DesignCourseOutline{{ID: "c1", Title: "Toán 7", Status: "published", Sections: []DesignSectionOutline{{ID: "s1", Title: "Chương 1", Lessons: []DesignLessonRef{{ID: f.lesson.String(), Title: "Góc đồng vị", ContentTypes: []string{"article"}}}}}}}, nil
}
func (f fakeDesignWorkspace) Lesson(_ context.Context, _ uuid.UUID, id uuid.UUID) (*DesignLessonBrief, error) {
	if id != f.lesson {
		return nil, ErrDesignLessonNotFound
	}
	return &DesignLessonBrief{ID: id.String(), Title: "Góc đồng vị", CourseTitle: "Toán 7", SectionTitle: "Chương 1", Contents: []DesignLessonContentBrief{{Type: "article", Text: "Hai góc đồng vị bằng nhau khi a ∥ b."}}}, nil
}

func sseChunks(w http.ResponseWriter, deltas ...map[string]interface{}) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, d := range deltas {
		raw, _ := json.Marshal(map[string]interface{}{"choices": []interface{}{map[string]interface{}{"delta": d}}})
		fmt.Fprintf(w, "data: %s\n\n", raw)
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func toolDelta(id, name, args string) map[string]interface{} {
	return map[string]interface{}{"tool_calls": []interface{}{map[string]interface{}{"index": 0, "id": id, "type": "function", "function": map[string]string{"name": name, "arguments": args}}}}
}

func TestOpenDesignAgentToolLoop(t *testing.T) {
	lesson := uuid.New()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []map[string]interface{} `json:"messages"`
			Tools    []interface{}            `json:"tools"`
			Stream   bool                     `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if !body.Stream || len(body.Tools) != 4 {
			t.Errorf("expected streaming request with 4 tools, got stream=%v tools=%d", body.Stream, len(body.Tools))
		}
		switch calls.Add(1) {
		case 1:
			sseChunks(w, map[string]interface{}{"reasoning_content": "Giáo viên muốn trắc nghiệm về góc đồng vị. "}, toolDelta("c1", "read_lesson", fmt.Sprintf(`{"lesson_id":"%s"}`, lesson)))
		case 2:
			last := body.Messages[len(body.Messages)-1]
			if !strings.Contains(fmt.Sprint(last["content"]), "a ∥ b") {
				t.Errorf("lesson content not returned to model: %v", last["content"])
			}
			// Lần nộp đầu sai số lượng -> server phải trả lỗi để model sửa.
			sseChunks(w, toolDelta("c2", "submit_artifact", `{"kind":"quiz","title":"Góc đồng vị","questions":[]}`))
		case 3:
			if !strings.Contains(fmt.Sprint(body.Messages[len(body.Messages)-1]["content"]), "CHƯA hợp lệ") {
				t.Error("validation feedback missing")
			}
			sseChunks(w,
				toolDelta("c3", "suggest_save_location", fmt.Sprintf(`{"lesson_id":"%s","reason":"Đúng chủ đề"}`, lesson)),
			)
		default:
			args := `{"kind":"quiz","title":"Góc đồng vị","message":"Đã tạo 1 câu từ bài Góc đồng vị.","questions":[{"question":"Hai đường thẳng song song a, b bị c cắt. Hai góc đồng vị có quan hệ gì?","options":["Bằng nhau","Bù nhau","Phụ nhau","Không xác định"],"correct_answer":0,"explanation":"Tính chất hai đường thẳng song song.","difficulty":"easy","topic":"Góc đồng vị"}]}`
			sseChunks(w, map[string]interface{}{"tool_calls": []interface{}{map[string]interface{}{"index": 0, "id": "c4", "type": "function", "function": map[string]string{"name": "submit_artifact", "arguments": args[:40]}}}},
				map[string]interface{}{"tool_calls": []interface{}{map[string]interface{}{"index": 0, "function": map[string]string{"arguments": args[40:]}}}})
		}
	}))
	defer server.Close()

	var mu sync.Mutex
	var events []DesignEvent
	input := DesignRequest{RequestID: uuid.NewString(), Output: "quiz", Prompt: "Tạo 1 câu trắc nghiệm từ bài góc đồng vị của tôi", Count: 1}
	result, err := designTestService(server).RunAgent(context.Background(), uuid.NewString(), input, fakeDesignWorkspace{lesson: lesson}, func(ev DesignEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})
	if err != nil {
		t.Fatalf("agent failed: %v", err)
	}
	if result.Artifact == nil || result.Artifact.Questions[0].Difficulty != "easy" || result.Message != "Đã tạo 1 câu từ bài Góc đồng vị." {
		t.Fatalf("unexpected result %+v", result)
	}
	if result.SaveTarget == nil || result.SaveTarget.LessonID != lesson.String() {
		t.Fatalf("save target missing: %+v", result.SaveTarget)
	}
	if !strings.Contains(result.Thinking, "góc đồng vị") {
		t.Fatalf("thinking not captured: %q", result.Thinking)
	}
	seen := map[string]bool{}
	for i, ev := range events {
		if ev.Sequence != i+1 {
			t.Fatalf("sequence gap at %d: %+v", i, ev)
		}
		seen[ev.EventType+":"+ev.Tool+":"+ev.Status] = true
	}
	for _, want := range []string{"reasoning::running", "tool:read_lesson:completed", "tool:submit_artifact:failed", "tool:submit_artifact:completed", "save_suggestion::completed", "artifact::completed", "done::completed"} {
		if !seen[want] {
			t.Errorf("missing event %s (have %v)", want, seen)
		}
	}
}

func TestOpenDesignAgentFallsBackWithoutTools(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(400)
			return
		}
		_, _ = w.Write([]byte(providerResult(teachingTestSlides)))
	}))
	defer server.Close()
	result, err := designTestService(server).RunAgent(context.Background(), uuid.NewString(), designTestInput(), nil, nil)
	if err != nil || result.Artifact.Kind != "slides" || calls.Load() != 2 {
		t.Fatalf("fallback failed: %+v %v calls=%d", result, err, calls.Load())
	}
}
