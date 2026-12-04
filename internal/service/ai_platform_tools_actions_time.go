package service

import (
	"strings"
	"time"
)

// Giờ do AI đề xuất là ISO-8601; thiếu múi giờ thì hiểu là giờ Việt Nam. Mọi thẻ có giờ đều qua đây rồi mới được tạo.

const aiActionMaxSessionSpan = 12 * time.Hour

func aiParseActionTime(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.In(vnZone), true
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, raw, vnZone); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// aiSessionWindow: cặp start_at/end_at của một buổi học. Phải ở tương lai, trong cùng một ngày (buổi chỉ có một ngày), end sau
// start và không dài quá 12 giờ.
func (s *AIPlatformToolService) aiSessionWindow(args aiToolArgs) (start, end time.Time, ok bool) {
	start, okStart := aiParseActionTime(args.str("start_at"))
	end, okEnd := aiParseActionTime(args.str("end_at"))
	if !okStart || !okEnd || !start.After(s.now()) || !end.After(start) || end.Sub(start) > aiActionMaxSessionSpan {
		return time.Time{}, time.Time{}, false
	}
	if start.Format("2006-01-02") != end.Format("2006-01-02") {
		return time.Time{}, time.Time{}, false
	}
	return start, end, true
}

func aiClockLabel(start, end time.Time) string {
	return start.Format("02/01/2006 15:04") + "–" + end.Format("15:04")
}
