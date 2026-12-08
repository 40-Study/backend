package service

// Làm sạch văn bản chat buổi live: chat học sinh là dữ liệu không tin cậy nên chuẩn hoá và cắt độ dài trước khi đưa ra tool.

import (
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// liveChatSanitizeText chuẩn hoá NFC, bỏ ký tự định dạng Unicode (Cf: đảo chiều văn bản, độ rộng bằng 0), ký tự điều khiển
// thành khoảng trắng rồi gộp khoảng trắng.
func liveChatSanitizeText(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Cf, r):
			return -1
		case unicode.IsControl(r):
			return ' '
		}
		return r
	}, norm.NFC.String(s))
	return strings.Join(strings.Fields(s), " ")
}

func liveChatClip(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return strings.TrimSpace(string(r[:max-1])) + "…"
}

// ParseLiveSince đọc mốc since dạng RFC3339. Client nên gửi giờ UTC có hậu tố "Z"; riêng độ lệch "+07:00" gửi không
// mã hoá trong query bị giải mã thành khoảng trắng nên được sửa lại thành '+'.
func ParseLiveSince(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil && strings.Contains(raw, " ") {
		if repaired, err2 := time.Parse(time.RFC3339, strings.ReplaceAll(raw, " ", "+")); err2 == nil {
			return repaired, nil
		}
	}
	return t, err
}
