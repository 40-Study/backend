package service

import (
	"testing"

	"study.com/v1/internal/model"
)

// Các kịch bản CỐ ĐỊNH của công thức focus (contract C1). Số kỳ vọng tính tay theo công thức trong learning_focus_rules.go:
// score = round(100 × (0.6·A + 0.25·D + 0.15·P)).

func ev(typ string, atSec float64) model.LearningSessionEvent {
	return model.LearningSessionEvent{EventType: typ, AtMs: int64(atSec * 1000)}
}

func seekEv(atSec, from, to float64) model.LearningSessionEvent {
	e := ev(model.LearningEventSeek, atSec)
	e.FromSeconds, e.ToSeconds = &from, &to
	return e
}

func rateEv(typ string, atSec, rate float64) model.LearningSessionEvent {
	e := ev(typ, atSec)
	e.Rate = &rate
	return e
}

func TestFocus_ShortSessionIsNull(t *testing.T) {
	res := evaluateFocus([]model.LearningSessionEvent{ev(model.LearningEventPlay, 0)}, 59_000, 600, false)
	if res.score != nil || res.label != nil || res.activeSeconds != 59 {
		t.Fatalf("phiên < 60s phải null, nhận %+v", res)
	}
}

// Xem trọn 10 phút không rời tab: A=1, D=1, P=1 -> 100, effective.
func TestFocus_FullAttentionIsEffective100(t *testing.T) {
	events := []model.LearningSessionEvent{ev(model.LearningEventPlay, 0), ev(model.LearningEventPause, 600)}
	res := evaluateFocus(events, 600_000, 600, false)
	if *res.score != 100 || *res.label != model.LearningLabelEffective || res.activeSeconds != 600 {
		t.Fatalf("muốn 100 effective 600s, nhận %d %s %d", *res.score, *res.label, res.activeSeconds)
	}
}

// 20 phút đang phát, ẩn tab 3 lần (mỗi lần 2 phút, kèm window_blur không đếm trùng) + idle 4 phút khi video chạy (nằm
// trọn trong ân hạn focusIdlePlayingGraceMs nên vẫn active): active = 1200 − 360 = 840 -> A = 0.7;
// switches = 3 / 2 (đơn vị 10 phút) = 1.5 -> D = 1 − 1.5/6 = 0.75; P = 1.
// score = round(100 × (0.42 + 0.1875 + 0.15)) = round(75.75) = 76 -> effective.
func TestFocus_TabSwitchesAndIdle(t *testing.T) {
	events := []model.LearningSessionEvent{ev(model.LearningEventPlay, 0)}
	for _, at := range []float64{100, 400, 700} {
		events = append(events, ev(model.LearningEventTabHidden, at), ev(model.LearningEventWindowBlur, at),
			ev(model.LearningEventTabVisible, at+120), ev(model.LearningEventWindowFocus, at+120))
	}
	events = append(events, ev(model.LearningEventIdleStart, 900), ev(model.LearningEventIdleEnd, 1140))
	res := evaluateFocus(events, 1_200_000, 1200, false)
	tl := buildFocusTimeline(events, 1_200_000)
	if tl.switches != 3 || tl.activeMs != 840_000 {
		t.Fatalf("switches=%d active=%d, muốn 3 và 840000", tl.switches, tl.activeMs)
	}
	if *res.score != 76 || *res.label != model.LearningLabelEffective {
		t.Fatalf("muốn 76 effective, nhận %d %s", *res.score, *res.label)
	}
}

// Xem 2x và tua tới 4 lần trong 20 phút của video 30 phút: A=1, D=1, P = max(0, 0 − 0.4) = 0 -> 85; nhãn superficial.
func TestFocus_FastAndSkippingIsSuperficial(t *testing.T) {
	events := []model.LearningSessionEvent{rateEv(model.LearningEventPlay, 0, 2)}
	for i, at := range []float64{60, 120, 180, 240} {
		events = append(events, seekEv(at, float64(i*200+100), float64(i*200+300)))
	}
	res := evaluateFocus(events, 1_200_000, 1800, false)
	if *res.score != 85 || *res.label != model.LearningLabelSuperficial {
		t.Fatalf("muốn 85 superficial, nhận %d %s", *res.score, *res.label)
	}
}

// Mở 2 phút video 20 phút, chỉ tới giây 90 rồi rời: 90 < 25% × 1200 -> abandoned.
func TestFocus_LeftEarlyIsAbandoned(t *testing.T) {
	pos := 90.0
	stop := ev(model.LearningEventPause, 90)
	stop.PositionSeconds = &pos
	res := evaluateFocus([]model.LearningSessionEvent{ev(model.LearningEventPlay, 0), stop}, 120_000, 1200, false)
	if *res.label != model.LearningLabelAbandoned {
		t.Fatalf("muốn abandoned, nhận %s", *res.label)
	}
}

// Rời tab gần hết thời gian -> điểm thấp, distracted. 15 phút, tab ẩn 12 phút, chuyển tab 8 lần:
// A = 180/900 = 0.2; switches = 8 / 1.5 = 5.33 -> D = 1 − 5.33/6 = 0.111; P = 1 -> round(12 + 2.78 + 15) = 30.
func TestFocus_MostlyAwayIsDistracted(t *testing.T) {
	events := []model.LearningSessionEvent{}
	for i := 0; i < 8; i++ {
		at := float64(i) * 112.5
		events = append(events, ev(model.LearningEventTabHidden, at+22.5), ev(model.LearningEventTabVisible, at+112.5))
	}
	res := evaluateFocus(events, 900_000, 0, false)
	if *res.score != 30 || *res.label != model.LearningLabelDistracted {
		t.Fatalf("muốn 30 distracted, nhận %d %s", *res.score, *res.label)
	}
}

func TestSuggestions_TakeBreakAfter45MinActive(t *testing.T) {
	res := evaluateFocus([]model.LearningSessionEvent{ev(model.LearningEventPlay, 0)}, 46*60_000, 3600, false)
	if len(res.suggestions) != 1 || res.suggestions[0].Type != SuggestionTakeBreak {
		t.Fatalf("muốn 1 gợi ý take_break, nhận %+v", res.suggestions)
	}
}

func TestSuggestions_TakeBreakWhenIdleGrows(t *testing.T) {
	events := []model.LearningSessionEvent{
		ev(model.LearningEventIdleStart, 100), ev(model.LearningEventIdleEnd, 120), // 20s
		ev(model.LearningEventIdleStart, 300), ev(model.LearningEventIdleEnd, 340), // 40s
		ev(model.LearningEventIdleStart, 500), ev(model.LearningEventInteraction, 590), // 90s
	}
	res := evaluateFocus(events, 900_000, 0, false)
	if len(res.suggestions) != 1 || res.suggestions[0].Type != SuggestionTakeBreak {
		t.Fatalf("idle tăng dần phải gợi ý nghỉ, nhận %+v", res.suggestions)
	}
	// Idle giảm dần thì không.
	events[5] = ev(model.LearningEventIdleEnd, 510)
	if got := evaluateFocus(events, 900_000, 0, false).suggestions; len(got) != 0 {
		t.Fatalf("idle không tăng dần mà vẫn gợi ý: %+v", got)
	}
}

// Tua lại 120->60 hai lần: đoạn [60, 120) bị phủ 2 lần -> 1 gợi ý rewatch đúng đoạn; lần tua 900->0 (> 5 phút) bị bỏ.
func TestSuggestions_RewatchSegmentRewoundTwice(t *testing.T) {
	events := []model.LearningSessionEvent{ev(model.LearningEventPlay, 0),
		seekEv(130, 120, 60), seekEv(200, 120, 60), seekEv(300, 900, 0), seekEv(400, 400, 390)}
	res := evaluateFocus(events, 600_000, 1200, false)
	var rewatch []float64
	for _, s := range res.suggestions {
		if s.Type == SuggestionRewatch {
			rewatch = append(rewatch, *s.FromSeconds, *s.ToSeconds)
		}
	}
	if len(rewatch) != 2 || rewatch[0] != 60 || rewatch[1] != 120 {
		t.Fatalf("muốn rewatch [60,120], nhận %v (%+v)", rewatch, res.suggestions)
	}
}

func TestHeatmapBucketSeconds(t *testing.T) {
	for _, c := range []struct{ duration, want int }{{600, 10}, {1200, 10}, {1201, 15}, {3600, 30}} {
		if got := heatmapBucketSeconds(c.duration); got != c.want {
			t.Errorf("duration %d: ô %d giây, muốn %d", c.duration, got, c.want)
		}
	}
}
