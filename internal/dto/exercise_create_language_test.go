package dto_test

import (
	"encoding/json"
	"testing"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/utils"
)

// POST /exercises: `language` phải có mặt trong body nhưng được rỗng. Bài tự luận không có ngôn ngữ lập trình nên gửi
// `"language": []`; body thiếu hẳn trường vẫn bị từ chối (400), không lặng lẽ lưu một bài không rõ ngôn ngữ.
func TestCreateExerciseDTO_LanguageMustBePresentButMayBeEmpty(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{"có ngôn ngữ (bài code)", `{"title":"Two Sum","description":"d","language":["python"]}`, false},
		{"danh sách rỗng (bài tự luận)", `{"title":"Bài luận","description":"d","language":[]}`, false},
		{"thiếu trường language", `{"title":"Bài luận","description":"d"}`, true},
		{"language null", `{"title":"Bài luận","description":"d","language":null}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var req dto.CreateExerciseDTO
			if err := json.Unmarshal([]byte(tc.body), &req); err != nil {
				t.Fatal(err)
			}
			errs := utils.ValidateStruct(req)
			if got := len(errs) > 0; got != tc.wantErr {
				t.Fatalf("lỗi kiểm tra = %v (%v), muốn lỗi = %v", got, errs, tc.wantErr)
			}
		})
	}
}
