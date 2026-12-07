package service

// Lane BE-LIVE-GAME (C3): luật chuỗi ngày học + freeze, ranh giới ngày theo giờ VN (không phụ thuộc múi giờ máy/CI).

import (
	"testing"
	"time"
)

func TestVNDay_BoundaryIsVietnamMidnightNotUTC(t *testing.T) {
	cases := []struct {
		utc  string
		want string
	}{
		{"2026-11-29T16:59:59Z", "2026-11-29"}, // 23:59:59 giờ VN
		{"2026-11-29T17:00:00Z", "2026-11-30"}, // 00:00:00 giờ VN hôm sau, UTC vẫn là 29
		{"2026-11-30T00:30:00Z", "2026-11-30"},
		{"2026-12-31T17:00:00Z", "2027-01-01"}, // qua năm theo giờ VN
	}
	for _, c := range cases {
		at, _ := time.Parse(time.RFC3339, c.utc)
		if got := vnDay(at); got != c.want {
			t.Errorf("vnDay(%s) = %s, muốn %s", c.utc, got, c.want)
		}
	}
}

func TestNextStreak_Rules(t *testing.T) {
	cases := []struct {
		name             string
		current, freezes int
		last, today      string
		wantCur, wantFrz int
		wantChanged      bool
	}{
		{"lần đầu", 0, 0, "", "2026-11-29", 1, 0, true},
		{"cùng ngày", 5, 1, "2026-11-29", "2026-11-29", 5, 1, false},
		{"sự kiện đến muộn", 5, 1, "2026-11-29", "2026-11-28", 5, 1, false},
		{"ngày kế", 5, 1, "2026-11-28", "2026-11-29", 6, 1, true},
		{"lỡ 1 ngày có freeze", 5, 2, "2026-11-27", "2026-11-29", 6, 1, true},
		{"lỡ 1 ngày hết freeze", 5, 0, "2026-11-27", "2026-11-29", 1, 0, true},
		{"lỡ 2 ngày có freeze vẫn đứt", 5, 3, "2026-11-26", "2026-11-29", 1, 3, true},
		{"qua tháng", 9, 0, "2026-11-30", "2026-12-01", 10, 0, true},
	}
	for _, c := range cases {
		cur, frz, ch := nextStreak(c.current, c.freezes, c.last, c.today)
		if cur != c.wantCur || frz != c.wantFrz || ch != c.wantChanged {
			t.Errorf("%s: = (%d,%d,%v), muốn (%d,%d,%v)", c.name, cur, frz, ch, c.wantCur, c.wantFrz, c.wantChanged)
		}
	}
}
