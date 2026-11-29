package service

import (
	"fmt"
	"math"
	"time"

	"study.com/v1/internal/repository"
)

// Phần THUẦN (không DB) của insight phụ huynh (#10): khung thời gian, trung bình điểm, xu hướng và luật sinh ghi chú.
// Tách riêng để test được bằng số liệu cố định. Không dùng AI: mọi con số và câu chữ đều suy ra từ luật dưới đây.

const (
	InsightPeriodWeek  = "week"
	InsightPeriodMonth = "month"

	// insightTrendFlatPoints: chênh lệch dưới 1 điểm phần trăm coi là "flat" — một bài chấm lệch vài phần trăm không
	// nên làm mũi tên xu hướng nhảy lên xuống.
	insightTrendFlatPoints = 1.0
	// insightScoreDropRatio: điểm trung bình giảm hơn 10% (tương đối) so với kỳ trước thì cảnh báo phụ huynh.
	insightScoreDropRatio = 0.10
	// insightLowAttendancePct: chuyên cần dưới 80% thì cảnh báo (mức hay dùng để xét đủ điều kiện dự thi).
	insightLowAttendancePct = 80.0
)

// insightWindow: kỳ hiện tại [from, to) chia thành `buckets` mốc dài `step`, cùng kỳ liền trước có cùng độ dài.
type insightWindow struct {
	from, to, prevFrom time.Time
	step               time.Duration
	buckets            int
	label              string // mô tả kỳ trong câu công thức
}

// newInsightWindow: kỳ kết thúc ở cuối HÔM NAY (giờ Việt Nam) để số liệu hôm nay luôn được tính.
// week = 7 ngày gần nhất, mốc theo ngày. month = 4 tuần gần nhất (28 ngày), mốc theo tuần — dùng 28 ngày thay vì tháng
// lịch để mọi mốc dài đúng 7 ngày và kỳ trước so sánh được với kỳ này.
func newInsightWindow(period string, now time.Time) (insightWindow, bool) {
	local := now.In(sessionDayZone)
	to := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, sessionDayZone).AddDate(0, 0, 1)
	w := insightWindow{to: to}
	switch period {
	case InsightPeriodWeek:
		w.step, w.buckets, w.label = 24*time.Hour, 7, "7 ngày gần nhất"
	case InsightPeriodMonth:
		w.step, w.buckets, w.label = 7*24*time.Hour, 4, "4 tuần gần nhất (28 ngày)"
	default:
		return insightWindow{}, false
	}
	length := w.step * time.Duration(w.buckets)
	w.from = to.Add(-length)
	w.prevFrom = w.from.Add(-length)
	return w, true
}

// averageGradePercent: trung bình của (điểm / điểm tối đa × 100), làm tròn 1 chữ số; nil nếu không có đầu điểm hợp lệ.
// Quy về phần trăm trước khi trung bình vì các bài có thang điểm khác nhau (10, 100, ...).
func averageGradePercent(points []repository.ChildGradePoint) *float64 {
	sum, n := 0.0, 0
	for _, p := range points {
		score, _ := p.Score.Float64()
		maxScore, _ := p.MaxScore.Float64()
		if maxScore <= 0 {
			continue
		}
		sum += score / maxScore * 100
		n++
	}
	if n == 0 {
		return nil
	}
	v := round1(sum / float64(n))
	return &v
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

// insightTrend so sánh kỳ này với kỳ trước; thiếu một trong hai thì "flat" (không đủ dữ liệu để nói tăng hay giảm).
func insightTrend(current, previous *float64) string {
	if current == nil || previous == nil {
		return "flat"
	}
	switch diff := *current - *previous; {
	case diff >= insightTrendFlatPoints:
		return "up"
	case diff <= -insightTrendFlatPoints:
		return "down"
	default:
		return "flat"
	}
}

// insightNoteInput: số liệu mà luật ghi chú cần.
type insightNoteInput struct {
	avg, prevAvg   *float64
	submitted      int
	overdue        int
	attendanceRate *float64
}

// buildInsightNotes sinh ghi chú theo luật cố định, thứ tự từ cảnh báo quan trọng nhất. Luật:
//  1. Điểm TB giảm > 10% tương đối so với kỳ trước -> cảnh báo; tăng > 10% -> ghi nhận tiến bộ.
//  2. Có bài quá hạn chưa nộp -> nhắc số bài.
//  3. Chuyên cần < 80% -> cảnh báo.
//  4. Không nộp bài nào trong kỳ -> nhắc.
func buildInsightNotes(in insightNoteInput) []string {
	notes := []string{}
	if in.avg != nil && in.prevAvg != nil && *in.prevAvg > 0 {
		change := (*in.avg - *in.prevAvg) / *in.prevAvg
		if change < -insightScoreDropRatio {
			notes = append(notes, fmt.Sprintf("Điểm trung bình giảm %.0f%% so với kỳ trước (từ %.1f xuống %.1f).", -change*100, *in.prevAvg, *in.avg))
		} else if change > insightScoreDropRatio {
			notes = append(notes, fmt.Sprintf("Điểm trung bình tăng %.0f%% so với kỳ trước (từ %.1f lên %.1f).", change*100, *in.prevAvg, *in.avg))
		}
	}
	if in.overdue > 0 {
		notes = append(notes, fmt.Sprintf("Có %d bài tập đã quá hạn mà con chưa nộp.", in.overdue))
	}
	if in.attendanceRate != nil && *in.attendanceRate < insightLowAttendancePct {
		notes = append(notes, fmt.Sprintf("Tỷ lệ chuyên cần %.1f%%, dưới mức %.0f%%.", *in.attendanceRate, insightLowAttendancePct))
	}
	if in.submitted == 0 {
		notes = append(notes, "Con chưa nộp bài tập nào trong kỳ này.")
	}
	return notes
}
