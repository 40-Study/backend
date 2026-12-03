package service

// Lỗi lộ đáp án trắc nghiệm: starter_code của bài trắc nghiệm (web ExercisePanel) chứa correctIndex và trước đây được
// trả nguyên cho học viên. RedactAnswerKey là hàm thuần gỡ đáp án; test ở đây chốt định dạng nào bị gỡ, định dạng nào
// phải giữ nguyên.

import (
	"encoding/json"
	"strings"
	"testing"
)

const mcStarter = `{"type":"multiple_choice","questions":[{"question":"1+1","answers":["1","2"],"correctIndex":1,"explanation":"vì 2"},{"question":"2+2","answers":["4","5"],"correct_index":0}]}`

func TestRedactAnswerKey_MultipleChoiceStripsKeyKeepsQuestions(t *testing.T) {
	got := RedactAnswerKey(mcStarter)
	for _, leak := range []string{"correctIndex", "correct_index", "explanation", "vì 2"} {
		if strings.Contains(got, leak) {
			t.Fatalf("còn lộ %q: %s", leak, got)
		}
	}
	var cfg struct {
		Type      string `json:"type"`
		Questions []struct {
			Question string   `json:"question"`
			Answers  []string `json:"answers"`
		} `json:"questions"`
	}
	if err := json.Unmarshal([]byte(got), &cfg); err != nil {
		t.Fatalf("kết quả không còn là JSON hợp lệ: %v (%s)", err, got)
	}
	if cfg.Type != "multiple_choice" || len(cfg.Questions) != 2 || cfg.Questions[0].Question != "1+1" || len(cfg.Questions[1].Answers) != 2 {
		t.Fatalf("đề/phương án bị mất: %+v", cfg)
	}
}

func TestRedactAnswerKey_FormatsAndPassThrough(t *testing.T) {
	cases := []struct {
		name, in string
		redacted bool
	}{
		{"định dạng cũ một câu", `{"answers":["a","b"],"correctIndex":1}`, true},
		{"có questions nhưng thiếu type", `{"questions":[{"question":"q","answers":["a"],"correctIndex":0}]}`, true},
		{"phương án dạng object có is_correct", `{"type":"multiple_choice","questions":[{"question":"q","answers":[{"text":"a","is_correct":true}]}]}`, true},
		// Grader đọc JSON không phân biệt hoa thường: mọi biến thể tên khoá đều phải bị gỡ.
		{"Questions/CorrectIndex hoa", `{"Questions":[{"question":"q","answers":["a","b"],"CorrectIndex":1}]}`, true},
		{"TYPE và CORRECTINDEX", `{"TYPE":"Multiple_Choice","questions":[{"question":"q","answers":["a"],"CORRECTINDEX":0}]}`, true},
		{"định dạng cũ CorrectIndex", `{"Answers":["a","b"],"CorrectIndex":1}`, true},
		{"chữ ſ gập thành s như encoding/json", "{\"queſtionſ\":[{\"question\":\"q\",\"answers\":[\"a\"],\"correctIndex\":0}]}", true},
		{"mã nguồn mẫu", "def solve():\n    pass\n", false},
		{"JSON không phải trắc nghiệm", `{"files":{"main.py":"print(1)"},"answer":"x"}`, false},
		{"mảng JSON", `[1,2,3]`, false},
		{"JSON hỏng", `{"type":"multiple_choice",`, false},
		{"chuỗi rỗng", ``, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := RedactAnswerKey(c.in)
			if !c.redacted {
				if got != c.in {
					t.Fatalf("phải giữ nguyên, nhận %q", got)
				}
				return
			}
			low := strings.ToLower(got)
			if strings.Contains(low, "correctindex") || strings.Contains(low, "is_correct") || got == "" {
				t.Fatalf("chưa gỡ đáp án: %q", got)
			}
		})
	}
}
