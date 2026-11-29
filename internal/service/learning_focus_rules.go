package service

import (
	"math"

	"study.com/v1/internal/model"
)

// Phần THUẦN (không DB) của điểm tập trung (contract C1, quyết định user: RULE-BASED, không AI). Mọi con số suy ra từ
// luật dưới đây; công thức được chép nguyên vào API_DOCUMENTATION.md mục Learning sessions.
//
// Dòng thời gian: đi qua sự kiện theo at_ms, giữ 4 cờ trạng thái (tab ẩn, cửa sổ mất focus, idle, đang phát). Một khoảng
// thời gian là ACTIVE khi tab hiện + cửa sổ có focus + không idle. Không đòi "đang phát": bài đọc/bài tập không có video,
// còn ngồi nhìn video đã dừng quá lâu thì client tự bắn idle_start.
//
// Ngưỡng phía web (lane A, contract C1 bổ sung 29/11): idle_start sau 60 giây không thao tác khi video chạy, interaction
// tối đa 1 lần/10 giây. Idle tính từ at_ms của idle_start (60 giây chờ trước đó vẫn là active); interaction chỉ kết thúc idle.

const (
	// focusMinSessionMs: phiên dưới 60 giây trả focus_score/label = null (contract) — quá ít dữ liệu để chấm.
	focusMinSessionMs = 60_000

	// Trọng số: tổng = 1.
	// A (0.6) tỉ lệ thời gian active là tín hiệu chính — đo trực tiếp "có nhìn bài không".
	// D (0.25) tần suất chuyển tab/cửa sổ: tách khỏi A vì 10 lần liếc sang tab khác mỗi lần 5 giây gần như không làm giảm A
	// nhưng là dấu hiệu mất tập trung rõ nhất.
	// P (0.15) nhịp xem: tua nhanh/bỏ đoạn. Trọng số nhỏ nhất vì người đã biết nội dung tua nhanh là hợp lý.
	focusWeightActive   = 0.6
	focusWeightSwitches = 0.25
	focusWeightPace     = 0.15

	// focusSwitchesPer10MinFull: 6 lần chuyển tab / 10 phút (~mỗi 100 giây một lần) coi là mất tập trung hoàn toàn, D = 0.
	focusSwitchesPer10MinFull = 6.0
	// Tốc độ phát trung bình ≤ 1.25x không bị trừ (nhiều người nghe giảng 1.25x vẫn theo kịp); ≥ 2x thì P về 0.
	focusRateNoPenalty = 1.25
	focusRateZero      = 2.0
	// focusForwardSeekPenalty: mỗi lần tua tới ≥ focusForwardSeekMinSeconds trừ 0.1 khỏi P (10 lần = P về 0).
	focusForwardSeekPenalty    = 0.1
	focusForwardSeekMinSeconds = 10.0 // tua tới dưới 10 giây là chỉnh vị trí, không phải bỏ đoạn

	// Nhãn superficial: xem nhanh > 1.5x VÀ bỏ đoạn ≥ 3 lần — từng dấu hiệu riêng lẻ chưa đủ (contract gợi ý).
	superficialRate         = 1.5
	superficialForwardSeeks = 3
	// Nhãn abandoned ("rời sớm"): rời trong 10 phút đầu VÀ mới xem < 25% video (bài không video: active < 2 phút).
	abandonedMaxSessionMs     = 10 * 60_000
	abandonedCoverageRatio    = 0.25
	abandonedNoVideoActiveSec = 120
	// distractedBelowScore: điểm < 60 (mức "trung bình" quen thuộc của thang 100) gắn nhãn distracted.
	distractedBelowScore = 60
)

// focusTimeline: số liệu dựng từ dòng sự kiện — đầu vào cho điểm, nhãn và gợi ý.
type focusTimeline struct {
	totalMs, activeMs, playMs int64
	rateWeighted              float64 // Σ(rate × thời gian phát), để lấy tốc độ trung bình theo thời gian
	switches, forwardSeeks    int
	idlePeriodsMs             []int64
	rewinds                   []rewindSpan
	maxPositionSeconds        float64
}

type rewindSpan struct{ from, to float64 } // to < from

func (t focusTimeline) avgRate() float64 {
	if t.playMs <= 0 {
		return 1
	}
	return t.rateWeighted / float64(t.playMs)
}

// buildFocusTimeline: events PHẢI đã sắp theo at_ms. totalMs là độ dài phiên phía server; sự kiện muộn hơn thì kéo dài.
func buildFocusTimeline(events []model.LearningSessionEvent, totalMs int64) focusTimeline {
	t := focusTimeline{}
	hidden, blurred, idle, playing := false, false, false, false
	rate := 1.0
	var prevAt, idleStartAt int64
	advance := func(to int64) {
		if to <= prevAt {
			return
		}
		dt := to - prevAt
		if !hidden && !blurred && !idle {
			t.activeMs += dt
		}
		if playing {
			t.playMs += dt
			t.rateWeighted += rate * float64(dt)
		}
		prevAt = to
	}
	endIdle := func(at int64) {
		if idle {
			t.idlePeriodsMs = append(t.idlePeriodsMs, at-idleStartAt)
			idle = false
		}
	}
	for _, e := range events {
		advance(e.AtMs)
		t.trackPosition(e)
		switch e.EventType {
		case model.LearningEventTabHidden:
			// Ẩn tab thường kéo theo window_blur: chỉ đếm 1 lần chuyển khi rời từ trạng thái đang nhìn bài.
			if !hidden && !blurred {
				t.switches++
			}
			hidden = true
		case model.LearningEventTabVisible:
			hidden = false
		case model.LearningEventWindowBlur:
			if !hidden && !blurred {
				t.switches++
			}
			blurred = true
		case model.LearningEventWindowFocus:
			blurred = false
		case model.LearningEventIdleStart:
			if !idle {
				idle, idleStartAt = true, e.AtMs
			}
		case model.LearningEventIdleEnd, model.LearningEventInteraction:
			endIdle(e.AtMs)
		case model.LearningEventPlay:
			playing = true
			if e.Rate != nil && *e.Rate > 0 {
				rate = *e.Rate
			}
		case model.LearningEventPause:
			playing = false
		case model.LearningEventRateChange:
			if e.Rate != nil && *e.Rate > 0 {
				rate = *e.Rate
			}
		case model.LearningEventSeek:
			t.trackSeek(e)
		}
	}
	if prevAt > totalMs {
		totalMs = prevAt
	}
	advance(totalMs)
	endIdle(totalMs)
	t.totalMs = totalMs
	return t
}

func (t *focusTimeline) trackPosition(e model.LearningSessionEvent) {
	for _, p := range []*float64{e.PositionSeconds, e.FromSeconds, e.ToSeconds} {
		if p != nil && *p > t.maxPositionSeconds {
			t.maxPositionSeconds = *p
		}
	}
}

func (t *focusTimeline) trackSeek(e model.LearningSessionEvent) {
	if e.FromSeconds == nil || e.ToSeconds == nil {
		return
	}
	from, to := *e.FromSeconds, *e.ToSeconds
	switch {
	case to < from:
		t.rewinds = append(t.rewinds, rewindSpan{from: from, to: to})
	case to-from >= focusForwardSeekMinSeconds:
		t.forwardSeeks++
	}
}

// focusScore = round(100 × (0.6·A + 0.25·D + 0.15·P)), kẹp về [0, 100]. Xem hằng số ở trên cho ý nghĩa A, D, P.
func focusScore(t focusTimeline) int {
	if t.totalMs <= 0 {
		return 0
	}
	a := float64(t.activeMs) / float64(t.totalMs)
	switchesPer10Min := float64(t.switches) / (float64(t.totalMs) / 600_000)
	d := 1 - math.Min(1, switchesPer10Min/focusSwitchesPer10MinFull)
	p := math.Max(0, paceRateFactor(t.avgRate())-focusForwardSeekPenalty*float64(t.forwardSeeks))
	score := math.Round(100 * (focusWeightActive*a + focusWeightSwitches*d + focusWeightPace*p))
	return int(math.Max(0, math.Min(100, score)))
}

// paceRateFactor: 1 khi tốc độ ≤ 1.25x, giảm tuyến tính về 0 tại 2x.
func paceRateFactor(rate float64) float64 {
	if rate <= focusRateNoPenalty {
		return 1
	}
	return math.Max(0, (focusRateZero-rate)/(focusRateZero-focusRateNoPenalty))
}

// focusLabel theo thứ tự ưu tiên: abandoned > superficial > distracted > effective.
func focusLabel(t focusTimeline, score int, videoDurationSeconds int) string {
	if t.totalMs < abandonedMaxSessionMs {
		if videoDurationSeconds > 0 && t.maxPositionSeconds < abandonedCoverageRatio*float64(videoDurationSeconds) {
			return model.LearningLabelAbandoned
		}
		if videoDurationSeconds <= 0 && t.activeMs/1000 < abandonedNoVideoActiveSec {
			return model.LearningLabelAbandoned
		}
	}
	if t.avgRate() > superficialRate && t.forwardSeeks >= superficialForwardSeeks {
		return model.LearningLabelSuperficial
	}
	if score < distractedBelowScore {
		return model.LearningLabelDistracted
	}
	return model.LearningLabelEffective
}
