package service

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDecideLiveFocusAlert(t *testing.T) {
	base := liveFocusBlockStat{StudentID: uuid.New(), Bins: 30, AvgFocus: 80, OnTabSeconds: 900, AllShared: true}
	cases := []struct {
		name  string
		edit  func(*liveFocusBlockStat)
		want  bool
		score int
		away  int
	}{
		{"tập trung tốt", func(s *liveFocusBlockStat) {}, false, 0, 0},
		{"điểm trung bình dưới 50", func(s *liveFocusBlockStat) { s.AvgFocus, s.OnTabSeconds = 38.4, 540 }, true, 38, 6},
		{"đúng 50 chưa tính thấp", func(s *liveFocusBlockStat) { s.AvgFocus = 50 }, false, 0, 0},
		{"40% bin mất tập trung dù điểm khá", func(s *liveFocusBlockStat) { s.AvgFocus, s.DistractedBins = 62, 12 }, true, 62, 0},
		{"39% bin mất tập trung", func(s *liveFocusBlockStat) { s.AvgFocus, s.DistractedBins = 62, 11 }, false, 0, 0},
		{"thiếu dữ liệu (dưới 10 phút)", func(s *liveFocusBlockStat) { s.AvgFocus, s.Bins = 10, 19 }, false, 0, 0},
		{"đã tắt chia sẻ", func(s *liveFocusBlockStat) { s.AvgFocus, s.AllShared = 10, false }, false, 0, 0},
	}
	for _, c := range cases {
		st := base
		c.edit(&st)
		score, away, ok := decideLiveFocusAlert(st)
		if ok != c.want || score != c.score || away != c.away {
			t.Errorf("%s: ok=%v score=%d away=%d, muốn ok=%v score=%d away=%d", c.name, ok, score, away, c.want, c.score, c.away)
		}
	}
}

func TestLiveFocusDueBlock(t *testing.T) {
	start := time.Date(2026, 12, 22, 19, 0, 0, 0, time.UTC)
	cases := []struct {
		after time.Duration
		want  int
	}{
		{14 * time.Minute, 0},
		{15*time.Minute + 30*time.Second, 0}, // chờ bin cuối của khối tới
		{16 * time.Minute, 1},
		{19*time.Minute + 59*time.Second, 1},
		{20 * time.Minute, 0}, // quá cửa sổ chấm: không báo muộn
		{31 * time.Minute, 2},
		{46 * time.Minute, 3},
	}
	for _, c := range cases {
		if got := liveFocusDueBlock(start, start.Add(c.after)); got != c.want {
			t.Errorf("sau %v: khối %d, muốn %d", c.after, got, c.want)
		}
	}
}

func TestLiveFocusAlertText(t *testing.T) {
	title, content := liveFocusAlertText("Minh An", liveFocusAlert{SessionTitle: "Toán 7", Score: 38, AwayMinutes: 6})
	if title != "Minh An đang kém tập trung trong buổi học trực tuyến" {
		t.Errorf("title = %q", title)
	}
	if content != `Buổi "Toán 7". 15 phút gần nhất: điểm tập trung 38/100, rời màn hình lớp khoảng 6 phút.` {
		t.Errorf("content = %q", content)
	}
	_, short := liveFocusAlertText("An", liveFocusAlert{Score: 45})
	if strings.Contains(short, "rời màn hình") || strings.Contains(short, "Buổi") {
		t.Errorf("không rời tab/không có tên buổi thì không nhắc: %q", short)
	}
}
