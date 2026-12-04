package service

import (
	"testing"
	"time"
)

func TestIsMinor(t *testing.T) {
	vn := time.FixedZone("ICT", 7*3600)
	d := func(y int, m time.Month, day int) *time.Time { v := time.Date(y, m, day, 0, 0, 0, 0, time.UTC); return &v }
	now := time.Date(2026, 12, 4, 0, 30, 0, 0, vn) // 00:30 giờ VN = vẫn 03/12 theo UTC
	cases := []struct {
		name string
		dob  *time.Time
		want bool
	}{
		{"chưa có ngày sinh", nil, true},
		{"đúng sinh nhật 18 hôm nay", d(2008, 12, 4), false},
		{"còn 1 ngày nữa mới 18", d(2008, 12, 5), true},
		{"17 tuổi", d(2009, 1, 1), true},
		{"30 tuổi", d(1996, 6, 1), false},
	}
	for _, c := range cases {
		if got := isMinor(c.dob, now); got != c.want {
			t.Errorf("%s: isMinor = %v, muốn %v", c.name, got, c.want)
		}
	}
	// Sinh 29/02: năm không nhuận đủ tuổi từ 01/03, chưa đủ ngày 28/02.
	leap := d(2008, 2, 29)
	if !isMinor(leap, time.Date(2026, 2, 28, 12, 0, 0, 0, vn)) {
		t.Error("sinh 29/02/2008: ngày 28/02/2026 chưa đủ 18")
	}
	if isMinor(leap, time.Date(2026, 3, 1, 12, 0, 0, 0, vn)) {
		t.Error("sinh 29/02/2008: ngày 01/03/2026 đã đủ 18")
	}
}
