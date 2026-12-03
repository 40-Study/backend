package utils

import (
	"strings"
	"testing"
)

// Lỗi validate phải nêu tên trường theo JSON client gửi và câu tiếng Việt theo từng tag; không bao giờ lộ tên struct Go hay
// câu gốc của validator ("Key: 'CreateExerciseDTO.MemoryLimit' Error:Field validation ...").
type translationProbe struct {
	MemoryLimit int      `json:"memory_limit,omitempty" validate:"omitempty,min=64,max=1500"`
	Title       string   `json:"title" validate:"required,min=3"`
	Email       string   `json:"email" validate:"omitempty,email"`
	Difficulty  string   `json:"difficulty" validate:"omitempty,oneof=easy medium hard"`
	StudentID   string   `json:"studentId" validate:"omitempty,uuid"`
	Tags        []string `json:"tags" validate:"omitempty,max=2"`
	NoTag       string   `validate:"omitempty,len=4"`
	Website     string   `json:"website" validate:"omitempty,safe_url"`
}

func TestValidateStruct_TranslatesTagsWithJSONFieldNames(t *testing.T) {
	errs := ValidateStruct(translationProbe{
		MemoryLimit: 4096, Title: "", Email: "not-an-email", Difficulty: "insane",
		StudentID: "x", Tags: []string{"a", "b", "c"}, NoTag: "abc", Website: "javascript:alert(1)",
	})
	want := map[string]string{
		"memory_limit": "Giới hạn bộ nhớ phải nhỏ hơn hoặc bằng 1500.",
		"title":        "Tiêu đề không được để trống.",
		"email":        "Email không đúng định dạng email.",
		"difficulty":   "Độ khó chỉ nhận một trong các giá trị: easy, medium, hard.",
		"studentId":    "Trường \"studentId\" không phải mã định danh hợp lệ.",
		"tags":         "Trường \"tags\" tối đa 2 mục.",
		"no_tag":       "Trường \"no_tag\" phải đúng 4 ký tự.",
		"website":      "Trường \"website\" phải là đường dẫn http hoặc https hợp lệ.",
	}
	got := map[string]string{}
	for _, e := range errs {
		got[e.Field] = e.Message
		for _, leak := range []string{"Key:", "Error:Field", "MemoryLimit", "translationProbe", "must be"} {
			if strings.Contains(e.Message, leak) {
				t.Errorf("%s: message lộ %q: %q", e.Field, leak, e.Message)
			}
		}
	}
	for field, msg := range want {
		if got[field] != msg {
			t.Errorf("%s: %q, muốn %q", field, got[field], msg)
		}
	}
	if len(errs) != len(want) {
		t.Errorf("số lỗi = %d, muốn %d: %+v", len(errs), len(want), errs)
	}
}

func TestValidateStruct_MinBoundOnNumber(t *testing.T) {
	errs := ValidateStruct(translationProbe{MemoryLimit: 1, Title: "abc"})
	if len(errs) != 1 || errs[0].Field != "memory_limit" || errs[0].Message != "Giới hạn bộ nhớ phải lớn hơn hoặc bằng 64." {
		t.Fatalf("errs=%+v", errs)
	}
}
