package service

import (
	"math"

	"study.com/v1/internal/model"
)

// Phần THUẦN (không DB) của điểm tập trung (contract C1, quyết định user: RULE-BASED, không AI). Mọi con số suy ra từ
// luật dưới đây; công thức được chép nguyên vào API_DOCUMENTATION.md mục Learning sessions.
//
// Dòng thời gian: đi qua sự kiện theo at_ms, giữ 4 cờ trạng thái (tab ẩn, cửa sổ mất focus, idle, đang phát). Một khoảng
// thời gian là ACTIVE khi tab hiện + cửa sổ có focus + không idle. Không đòi "đang phát": bài đọc/bài tập không có video.
//
// Ngưỡng phía client (contract C1 bổ sung 29/11, web và mobile như nhau): idle_start sau 60 giây không thao tác khi video
// chạy, interaction tối đa 1 lần/10 giây. Idle tính từ at_ms của idle_start; interaction chỉ kết thúc idle.
//
// Tinh chỉnh chống báo nhầm (bug Discord 1578982105466273852, cảnh báo phụ huynh child_distracted gửi mỗi phiên):
//   - Ngồi xem bài giảng không chạm chuột/màn hình là BÌNH THƯỜNG: idle khi video đang phát được ân hạn thêm
//     focusIdlePlayingGraceMs (tổng 5 phút không thao tác), quá ân hạn chỉ trừ một nửa (focusIdlePlayingWeight). Không
//     chạm là tín hiệu YẾU (chăm chú xem và bỏ đi trông như nhau), nên một mình nó không kéo được phiên xuống distracted
//     (A ≥ 0.5 → điểm ≥ 70 khi không có tín hiệu khác); phải kèm tín hiệu mạnh như chuyển tab. Server ân hạn, không đổi
//     ngưỡng client, nên client cũ và mobile dùng chung một luật.
//   - Rời tab/cửa sổ dưới focusMinSwitchMs (alt-tab nhầm, liếc thông báo) không đếm là một lần chuyển.
//   - Đã dừng video RỒI MỚI rời tab/cửa sổ là nghỉ giải lao chứ không phải mất tập trung: khoảng đó bỏ khỏi cả tổng thời gian
//     lẫn active và không đếm lần chuyển (gồm cả đoạn cuối "xem xong, dừng, sang tab khác rồi mới đóng"). Chỉ áp dụng khi
//     phiên đã có play — bài không video thì rời tab vẫn tính như cũ.
//   - Ôn lại bài đã hoàn thành TRƯỚC phiên: tua nhanh để tìm đoạn là hợp lý, không gắn nhãn superficial.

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

	// focusIdlePlayingGraceMs: ân hạn thêm cho idle khi video đang phát. Client bắn idle_start sau 60 giây không thao tác,
	// cộng 4 phút ở đây = 5 phút ngồi xem không chạm gì vẫn là active (một đoạn giảng liền mạch thường 3–5 phút).
	focusIdlePlayingGraceMs = 4 * 60_000
	// focusIdlePlayingWeight: phần idle-khi-phát vượt ân hạn vẫn được tính 50% là active (xem chú thích đầu file).
	focusIdlePlayingWeight = 0.5
	// focusMinSwitchMs: rời tab/cửa sổ ngắn hơn 5 giây không đếm là chuyển tab.
	focusMinSwitchMs = 5_000
)

// focusTimeline: số liệu dựng từ dòng sự kiện — đầu vào cho điểm, nhãn và gợi ý.
type focusTimeline struct {
	// totalMs: thời gian học tính điểm = độ dài phiên trừ các khoảng nghỉ (đã dừng video rồi rời tab). breakMs: phần bị trừ.
	totalMs, activeMs, playMs int64
	breakMs                   int64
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

// buildFocusTimeline: events PHẢI đã sắp theo at_ms. sessionMs là độ dài phiên phía server; sự kiện muộn hơn thì kéo dài.
func buildFocusTimeline(events []model.LearningSessionEvent, sessionMs int64) focusTimeline {
	t := focusTimeline{}
	hidden, blurred, idle, playing, hasPlayed := false, false, false, false, false
	rate := 1.0
	var prevAt, idleStartAt, awayStartAt int64
	// awayIsBreak: lần rời hiện tại là nghỉ giải lao — chốt LÚC RỜI (đã có play và video đang dừng). Rời khi video đang
	// phát rồi player tự dừng sau đó (app mobile vào nền) vẫn là mất tập trung.
	awayIsBreak := false
	away := func() bool { return hidden || blurred }
	advance := func(to int64) {
		if to <= prevAt {
			return
		}
		dt := to - prevAt
		switch {
		case away() && awayIsBreak:
			t.breakMs += dt
		case away():
		case !idle:
			t.activeMs += dt
		case playing:
			// Idle khi video đang phát: phần trong ân hạn là active, phần sau ân hạn tính một nửa.
			graceEnd := max(prevAt, min(to, idleStartAt+focusIdlePlayingGraceMs))
			t.activeMs += graceEnd - prevAt + int64(float64(to-graceEnd)*focusIdlePlayingWeight)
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
	endAway := func(at int64) {
		if !awayIsBreak && at-awayStartAt >= focusMinSwitchMs {
			t.switches++
		}
		awayIsBreak = false
	}
	for _, e := range events {
		advance(e.AtMs)
		t.trackPosition(e)
		wasAway := away()
		switch e.EventType {
		case model.LearningEventTabHidden:
			hidden = true
		case model.LearningEventTabVisible:
			hidden = false
		case model.LearningEventWindowBlur:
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
			playing, hasPlayed = true, true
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
		// Ẩn tab thường kéo theo window_blur: chỉ một lần rời khi đi từ trạng thái đang nhìn bài, đếm lúc quay lại.
		switch nowAway := away(); {
		case !wasAway && nowAway:
			awayStartAt, awayIsBreak = e.AtMs, hasPlayed && !playing
		case wasAway && !nowAway:
			endAway(e.AtMs)
		}
	}
	if prevAt > sessionMs {
		sessionMs = prevAt
	}
	advance(sessionMs)
	endIdle(sessionMs)
	if away() {
		endAway(sessionMs)
	}
	t.totalMs = sessionMs - t.breakMs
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

// focusLabel theo thứ tự ưu tiên: abandoned > superficial > distracted > effective. reviewing: bài đã hoàn thành trước
// phiên (ôn lại) thì tua nhanh không bị coi là học qua loa.
func focusLabel(t focusTimeline, score int, videoDurationSeconds int, reviewing bool) string {
	if t.totalMs < abandonedMaxSessionMs {
		if videoDurationSeconds > 0 && t.maxPositionSeconds < abandonedCoverageRatio*float64(videoDurationSeconds) {
			return model.LearningLabelAbandoned
		}
		if videoDurationSeconds <= 0 && t.activeMs/1000 < abandonedNoVideoActiveSec {
			return model.LearningLabelAbandoned
		}
	}
	if !reviewing && t.avgRate() > superficialRate && t.forwardSeeks >= superficialForwardSeeks {
		return model.LearningLabelSuperficial
	}
	if score < distractedBelowScore {
		return model.LearningLabelDistracted
	}
	return model.LearningLabelEffective
}
