package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/aiharness"
	"study.com/v1/internal/config"
)

const teachingTestOutline = `{"kind":"outline","title":"Vòng lặp for","outline":{"summary":"Buổi 3","objectives":["Viết được vòng lặp for"],"sections":[{"title":"Khởi động","minutes":10,"points":["Ôn biến"],"activity":"Hỏi nhanh"}]}}`
const teachingTestReading = `{"kind":"reading","title":"Vòng lặp for","reading":{"summary":"Cú pháp và cách dùng","sections":[{"heading":"Cú pháp <for>","paragraphs":["for duyệt từng phần tử."],"bullets":["Thụt lề thân lặp"],"code":{"language":"python","content":"for x in ds:\n    print(x)"}}],"key_takeaways":["for duyệt dãy"]}}`
const teachingTestExercise = `{"kind":"exercise","title":"Tổng dãy số","exercise":{"description":"Đọc n số, in tổng.","difficulty":"easy","languages":["python","cpp"],"starter_code":"n = int(input())\n","test_cases":[{"input":"3\n1 2 3\n","expected_output":"6","is_hidden":false},{"input":"1\n-5\n","expected_output":"-5","is_hidden":true}]}}`

func mustTeachingArtifact(t *testing.T, raw string) *TeachingArtifact {
	t.Helper()
	var a TeachingArtifact
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		t.Fatal(err)
	}
	return &a
}

func TestLessonPartArtifactsValidate(t *testing.T) {
	for _, raw := range []string{teachingTestOutline, teachingTestReading, teachingTestExercise} {
		if err := ValidateTeachingArtifact(mustTeachingArtifact(t, raw)); err != nil {
			t.Fatalf("valid artifact rejected: %s", raw[:40])
		}
	}
	if err := ValidateTeachingArtifact(mustTeachingArtifact(t, strings.Replace(teachingTestExercise, `"python","cpp"`, `"JS"," python3","C++","ts"`, 1))); err != nil {
		t.Fatalf("judge aliases rejected: %v", err)
	}
	invalid := map[string]string{
		"payload of another kind":         strings.Replace(teachingTestOutline, `"kind":"outline"`, `"kind":"reading"`, 1),
		"outline without objectives":      strings.Replace(teachingTestOutline, `["Viết được vòng lặp for"]`, `[]`, 1),
		"reading section without body":    `{"kind":"reading","title":"x","reading":{"sections":[{"heading":"Rỗng"}]}}`,
		"every test hidden":               strings.Replace(teachingTestExercise, `"is_hidden":false`, `"is_hidden":true`, 1),
		"language the judge cannot run":   strings.Replace(teachingTestExercise, `"python","cpp"`, `"dart"`, 1),
		"language outside the studio set": strings.Replace(teachingTestExercise, `"python","cpp"`, `"c#"`, 1),
		"same language twice":             strings.Replace(teachingTestExercise, `"python","cpp"`, `"cpp","c++"`, 1),
		"empty expected output":           strings.Replace(teachingTestExercise, `"expected_output":"6"`, `"expected_output":""`, 1),
		"slides carrying an exercise":     strings.Replace(teachingTestSlides, `"kind":"slides",`, `"kind":"slides","exercise":{"description":"x"},`, 1),
	}
	for name, raw := range invalid {
		if ValidateTeachingArtifact(mustTeachingArtifact(t, raw)) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestLessonPartOutputsNeedTheAgent(t *testing.T) {
	for _, kind := range []string{"outline", "reading", "exercise"} {
		input := designTestInput()
		input.Output = kind
		if err := validateDesignInput(input); err != nil {
			t.Fatalf("%s rejected as output: %v", kind, err)
		}
		// One-shot provider path only knows slides and quiz: it must refuse instead of returning a wrong draft.
		s := NewOpenDesignService(&config.Config{ViettelAIAPIKey: "k", ViettelAIBaseURL: "http://127.0.0.1:1/v1", ViettelAIModel: "m"})
		if _, err := s.Generate(context.Background(), "u", input); !errors.Is(err, ErrDesignNeedsAgent) {
			t.Fatalf("%s: one-shot = %v", kind, err)
		}
		if _, err := s.RunAgent(context.Background(), "u", input, nil, nil); !errors.Is(err, ErrDesignNeedsAgent) {
			t.Fatalf("%s: agent fallback = %v", kind, err)
		}
	}
	bad := designTestInput()
	bad.Output = "video"
	if !errors.Is(validateDesignInput(bad), ErrDesignInput) {
		t.Fatal("unknown output accepted")
	}
}

func TestLessonPartArticlesEscapeHTML(t *testing.T) {
	reading := renderReadingArticle(mustTeachingArtifact(t, teachingTestReading).Reading)
	for _, want := range []string{"<h2>Cú pháp &lt;for&gt;</h2>", "<pre><code>for x in ds:", "<h2>Ghi nhớ</h2>"} {
		if !strings.Contains(reading, want) {
			t.Errorf("reading article missing %q in %s", want, reading)
		}
	}
	outline := renderOutlineArticle(mustTeachingArtifact(t, teachingTestOutline).Outline)
	for _, want := range []string{"<h2>Mục tiêu bài học</h2>", "<h2>1. Khởi động (10 phút)</h2>", "<strong>Hoạt động:</strong> Hỏi nhanh"} {
		if !strings.Contains(outline, want) {
			t.Errorf("outline article missing %q in %s", want, outline)
		}
	}
}

func TestDesignVTTText(t *testing.T) {
	vtt := "\xef\xbb\xbfWEBVTT\n\nNOTE ghi chú nội bộ\nkhông đưa vào\n\n1\n00:00:05.000 --> 00:00:09.000\n<v GV>Hôm nay học <b>vòng lặp</b>\n\n01:02:03.500 --> 01:02:08.000 align:start\nDùng range để sinh dãy số\ndòng thứ hai\n"
	got := designVTTText(vtt)
	want := "[00:05] Hôm nay học vòng lặp\n[1:02:03] Dùng range để sinh dãy số\n[1:02:03] dòng thứ hai"
	if got != want {
		t.Fatalf("got %q", got)
	}
	if designVTTText("không phải phụ đề") != "" {
		t.Fatal("non-cue text leaked")
	}
}

// Khi trợ lý AI lỗi, dòng "chuyển sang chế độ soạn dự phòng" chỉ hiện cho loại học liệu thật sự có chế độ đó.
func TestHarnessFailureAnnouncesFallbackOnlyForSlidesAndQuiz(t *testing.T) {
	startHarness(t, "studio", map[string]func(http.ResponseWriter){"studio": func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: ai.result\ndata: {\"ok\":true,\"result\":{\"message\":\"\",\"artifact\":null}}\n\n")
	}})
	s := &OpenDesignService{}
	for output, announced := range map[string]bool{"slides": true, "quiz": true, "outline": false, "reading": false, "exercise": false} {
		fallback := false
		tracker := newDesignTracker("rq-"+output, func(e DesignEvent) { fallback = fallback || strings.HasSuffix(e.EventID, ":harness-fallback") })
		if _, ok := s.runHarnessStudio(context.Background(), uuid.NewString(), DesignRequest{RequestID: "rq-" + output, Output: output, Count: 1, Prompt: "soạn"}, nil, tracker); ok {
			t.Fatalf("%s: empty harness reply accepted", output)
		}
		if fallback != announced {
			t.Errorf("%s: fallback announced = %v, want %v", output, fallback, announced)
		}
	}
}

// Dòng thời gian của AI Studio chỉ hiện nhãn tiếng Việt, kể cả với công cụ chưa có nhãn.
func TestStudioToolStepsNeverShowToolNames(t *testing.T) {
	for _, tool := range []string{"get_course_outline", "extract_document_chunks", "todo_write", "generate_outline_artifact", "verify_exercise_tests", "validate_artifact_schema", "tool_added_later"} {
		ev, ok := harnessStudioEvent("rq", aiharness.Event{Type: "ai.tool_start", Data: map[string]interface{}{"tool": tool, "call_id": "c1"}})
		if !ok || ev.Title == "" || strings.Contains(ev.Title, tool) || strings.Contains(ev.Title, "_") {
			t.Errorf("%s: title %q", tool, ev.Title)
		}
	}
	if got := designToolTitle("tool_added_later"); got != "Đang xử lý" {
		t.Errorf("fallback title = %q", got)
	}
}

// Mọi công cụ soạn học liệu của StudioAgent (configs/agent_config.yml của repo AI) phải có nhãn riêng, không rơi vào câu chung.
func TestEveryStudioDraftToolHasItsOwnLabel(t *testing.T) {
	for _, tool := range []string{
		"extract_document_chunks", "get_course_outline", "get_lesson_brief", "list_live_sessions", "get_live_session_material",
		"get_teaching_insights", "get_course_stats", "run_slide_python", "generate_slides_artifact", "generate_quiz_artifact",
		"generate_outline_artifact", "generate_reading_artifact", "generate_exercise_artifact", "verify_exercise_tests",
		"validate_artifact_schema", "patch_artifact", "todo_write", "ask_user", "read_skill", "fetch_artifact",
	} {
		if designToolTitle(tool) == designToolFallbackTitle {
			t.Errorf("%s has no label", tool)
		}
	}
}

// Bước suy nghĩ không bao giờ hiện mã nội bộ của engine như "max_correction_turns".
func TestStudioThinkingStepsHideEngineTokens(t *testing.T) {
	thinking := func(data map[string]interface{}) DesignEvent {
		ev, ok := harnessStudioEvent("rq", aiharness.Event{Type: "ai.thinking", Sequence: 1, Data: data})
		if !ok {
			t.Fatalf("thinking event dropped: %v", data)
		}
		return ev
	}
	forced := thinking(map[string]interface{}{"phase": "forced_finish", "title": "Tổng hợp câu trả lời", "detail": "max_correction_turns"})
	if forced.Title != "Đang hoàn thiện câu trả lời" || forced.Detail != "" {
		t.Errorf("forced finish = %q / %q", forced.Title, forced.Detail)
	}
	if compaction := thinking(map[string]interface{}{"phase": "compaction", "title": "Rút gọn ngữ cảnh", "detail": "summarize,trim"}); compaction.Title != "Rút gọn ngữ cảnh" || compaction.Detail != "" {
		t.Errorf("compaction = %q / %q", compaction.Title, compaction.Detail)
	}
	if plain := thinking(map[string]interface{}{"phase": "planning", "title": "Lập kế hoạch xử lý", "detail": "Đọc 2 bài giảng"}); plain.Title != "Lập kế hoạch xử lý" || plain.Detail != "Đọc 2 bài giảng" {
		t.Errorf("readable step changed: %q / %q", plain.Title, plain.Detail)
	}
	if bare := thinking(map[string]interface{}{"phase": "planning", "title": "max_wall_clock"}); bare.Title != "Đang xử lý" {
		t.Errorf("token title shown: %q", bare.Title)
	}
}
