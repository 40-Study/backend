package service

import (
	"strings"
	"testing"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestValidLivePollInput(t *testing.T) {
	long := strings.Repeat("ă", model.LivePollMaxOptionRunes+1)
	ok := strings.Repeat("ă", model.LivePollMaxOptionRunes)
	cases := []struct {
		name string
		req  dto.CreateLivePollDTO
		code string // rỗng = hợp lệ
	}{
		{"hợp lệ", dto.CreateLivePollDTO{Question: "Q", Options: []string{"a", "b"}}, ""},
		{"lựa chọn dài đúng giới hạn (tính theo ký tự)", dto.CreateLivePollDTO{Question: "Q", Options: []string{ok, "b"}}, ""},
		{"một lựa chọn", dto.CreateLivePollDTO{Question: "Q", Options: []string{"a"}}, "POLL_INVALID"},
		{"bảy lựa chọn", dto.CreateLivePollDTO{Question: "Q", Options: []string{"1", "2", "3", "4", "5", "6", "7"}}, "POLL_INVALID"},
		{"sáu lựa chọn", dto.CreateLivePollDTO{Question: "Q", Options: []string{"1", "2", "3", "4", "5", "6"}}, ""},
		{"lựa chọn quá dài", dto.CreateLivePollDTO{Question: "Q", Options: []string{long, "b"}}, "POLL_INVALID"},
		{"lựa chọn trống", dto.CreateLivePollDTO{Question: "Q", Options: []string{" ", "b"}}, "POLL_INVALID"},
		{"lựa chọn trùng", dto.CreateLivePollDTO{Question: "Q", Options: []string{"A", "a"}}, "POLL_INVALID"},
		{"câu hỏi trống", dto.CreateLivePollDTO{Options: []string{"a", "b"}}, "POLL_INVALID"},
		{"câu hỏi quá dài", dto.CreateLivePollDTO{Question: strings.Repeat("x", 301), Options: []string{"a", "b"}}, "POLL_INVALID"},
		{"loại lạ", dto.CreateLivePollDTO{Kind: "x", Question: "Q", Options: []string{"a", "b"}}, "POLL_INVALID"},
		{"đáp án ngoài khoảng", dto.CreateLivePollDTO{Question: "Q", Options: []string{"a", "b"}, CorrectOption: ptrInt(2)}, "POLL_INVALID_OPTION"},
		{"hiểu bài không có đáp án đúng", dto.CreateLivePollDTO{Kind: "understanding", CorrectOption: ptrInt(0)}, "POLL_INVALID"},
		{"hiểu bài bỏ qua lựa chọn gửi lên", dto.CreateLivePollDTO{Kind: "understanding", Options: []string{"x"}}, ""},
	}
	for _, c := range cases {
		_, opts, kind, err := validLivePollInput(c.req)
		if c.code == "" {
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			if kind == model.LivePollKindUnderstanding && len(opts) != 3 {
				t.Fatalf("%s: options = %v", c.name, opts)
			}
			continue
		}
		wantPollError(t, err, c.code)
	}
}
