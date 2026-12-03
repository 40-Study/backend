package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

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
	invalid := map[string]string{
		"payload of another kind":       strings.Replace(teachingTestOutline, `"kind":"outline"`, `"kind":"reading"`, 1),
		"outline without objectives":    strings.Replace(teachingTestOutline, `["Viết được vòng lặp for"]`, `[]`, 1),
		"reading section without body":  `{"kind":"reading","title":"x","reading":{"sections":[{"heading":"Rỗng"}]}}`,
		"every test hidden":             strings.Replace(teachingTestExercise, `"is_hidden":false`, `"is_hidden":true`, 1),
		"language the judge cannot run": strings.Replace(teachingTestExercise, `"python","cpp"`, `"dart"`, 1),
		"same language twice":           strings.Replace(teachingTestExercise, `"python","cpp"`, `"cpp","c++"`, 1),
		"empty expected output":         strings.Replace(teachingTestExercise, `"expected_output":"6"`, `"expected_output":""`, 1),
		"slides carrying an exercise":   strings.Replace(teachingTestSlides, `"kind":"slides",`, `"kind":"slides","exercise":{"description":"x"},`, 1),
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
