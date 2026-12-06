package service

import (
	"fmt"
	"math"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

const (
	SuggestionTakeBreak = "take_break"
	SuggestionRewatch   = "rewatch"
	// LearningSourceRuleBased: giá trị field `source` của mọi kết quả tracking/báo cáo (quyết định user: không dùng AI).
	LearningSourceRuleBased = "rule_based"

	// takeBreakActiveSeconds: học tập trung liên tục > 45 phút thì gợi ý nghỉ (một tiết học chuẩn là 45 phút).
	takeBreakActiveSeconds = 45 * 60
	// Idle "tăng dần": ≥ 3 lần rời màn hình, 3 lần cuối dài dần và lần cuối ≥ 1 phút — dấu hiệu mệt, không phải bị gọi đi 1 lần.
	takeBreakIdlePeriods   = 3
	takeBreakIdleLastMinMs = 60_000

	// rewindMaxSpanSeconds: lần tua lùi quá 5 phút là "xem lại từ đầu/chuyển đoạn", không phải tua lại một đoạn khó —
	// bỏ khỏi cả gợi ý rewatch lẫn heatmap, nếu không một lần bấm "phát lại" sẽ phủ kín cả video.
	rewindMaxSpanSeconds = 300
	// rewatchBucketSeconds / rewatchMinRewinds: đoạn 10 giây bị tua lại phủ qua ≥ 2 lần trong CÙNG phiên thì gợi ý xem lại.
	rewatchBucketSeconds = 10
	rewatchMinRewinds    = 2
	rewatchMaxItems      = 3
)

// buildSuggestions: gợi ý nghỉ (tối đa 1) + gợi ý xem lại theo từng đoạn (tối đa rewatchMaxItems).
func buildSuggestions(t focusTimeline) []dto.LearningSuggestionDTO {
	out := []dto.LearningSuggestionDTO{}
	activeSeconds := int(t.activeMs / 1000)
	switch {
	case activeSeconds > takeBreakActiveSeconds:
		out = append(out, dto.LearningSuggestionDTO{Type: SuggestionTakeBreak,
			Text: fmt.Sprintf("Bạn đã học tập trung %d phút liên tục. Hãy nghỉ 5–10 phút rồi học tiếp để giữ hiệu quả.", activeSeconds/60)})
	case idleIncreasing(t.idlePeriodsMs):
		out = append(out, dto.LearningSuggestionDTO{Type: SuggestionTakeBreak,
			Text: "Những lần bạn rời màn hình đang dài dần, có thể bạn đã mệt. Hãy nghỉ ngắn rồi quay lại bài."})
	}
	for _, r := range rewatchRanges(t.rewinds) {
		from, to := r[0], r[1]
		out = append(out, dto.LearningSuggestionDTO{Type: SuggestionRewatch, FromSeconds: &from, ToSeconds: &to,
			Text: fmt.Sprintf("Bạn đã tua lại đoạn %s–%s nhiều lần. Nên xem lại kỹ đoạn này hoặc đặt câu hỏi cho giảng viên.",
				clockLabel(from), clockLabel(to))})
	}
	return out
}

func idleIncreasing(periods []int64) bool {
	n := len(periods)
	if n < takeBreakIdlePeriods {
		return false
	}
	last := periods[n-takeBreakIdlePeriods:]
	for i := 1; i < len(last); i++ {
		if last[i] <= last[i-1] {
			return false
		}
	}
	return last[len(last)-1] >= takeBreakIdleLastMinMs
}

// rewindCoverage đếm, với mỗi ô dài bucketSeconds, số lần tua lùi có đoạn [to, from] phủ qua ô đó. Lần tua dài hơn
// rewindMaxSpanSeconds bị bỏ (xem hằng số). Dùng chung cho gợi ý rewatch (1 phiên) và heatmap giảng viên (mọi phiên).
func rewindCoverage(spans []rewindSpan, bucketSeconds int, buckets int) []int {
	counts := make([]int, buckets)
	for _, s := range spans {
		if s.from-s.to > rewindMaxSpanSeconds || s.to < 0 {
			continue
		}
		first := int(math.Floor(s.to / float64(bucketSeconds)))
		last := int(math.Ceil(s.from/float64(bucketSeconds))) - 1
		for b := first; b <= last && b < buckets; b++ {
			if b >= 0 {
				counts[b]++
			}
		}
	}
	return counts
}

// rewatchRanges gộp các ô liền nhau có ≥ rewatchMinRewinds lần tua phủ qua thành đoạn [from, to] (giây).
func rewatchRanges(spans []rewindSpan) [][2]float64 {
	maxSec := 0.0
	for _, s := range spans {
		maxSec = math.Max(maxSec, s.from)
	}
	buckets := int(math.Ceil(maxSec / rewatchBucketSeconds))
	counts := rewindCoverage(spans, rewatchBucketSeconds, buckets)
	out := [][2]float64{}
	start := -1
	for b := 0; b <= len(counts); b++ {
		hot := b < len(counts) && counts[b] >= rewatchMinRewinds
		if hot && start < 0 {
			start = b
		}
		if !hot && start >= 0 {
			out = append(out, [2]float64{float64(start * rewatchBucketSeconds), float64(b * rewatchBucketSeconds)})
			start = -1
			if len(out) == rewatchMaxItems {
				break
			}
		}
	}
	return out
}

func clockLabel(seconds float64) string {
	s := int(seconds)
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}

// focusResult gom kết quả chốt phiên. timeline giữ số liệu thô (lần chuyển tab, thời gian rời màn hình) cho cảnh báo
// phụ huynh — không lưu DB.
type focusResult struct {
	score         *int
	label         *string
	activeSeconds int
	suggestions   []dto.LearningSuggestionDTO
	timeline      focusTimeline
}

// evaluateFocus: phiên < 60 giây trả score/label null nhưng vẫn báo active_seconds (contract).
func evaluateFocus(events []model.LearningSessionEvent, totalMs int64, videoDurationSeconds int, reviewing bool) focusResult {
	t := buildFocusTimeline(events, totalMs)
	res := focusResult{activeSeconds: int(t.activeMs / 1000), suggestions: []dto.LearningSuggestionDTO{}, timeline: t}
	if t.totalMs < focusMinSessionMs {
		return res
	}
	score := focusScore(t)
	label := focusLabel(t, score, videoDurationSeconds, reviewing)
	res.score, res.label = &score, &label
	res.suggestions = buildSuggestions(t)
	return res
}
