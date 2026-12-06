package service

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// Kịch bản thật cho phần tinh chỉnh chống báo nhầm (learning_focus_rules.go, bug Discord 1578982105466273852). Mỗi test
// là một hành vi phụ huynh KHÔNG được nhận cảnh báo sai, hoặc một hành vi phải bị phát hiện.

func posEv(typ string, atSec, pos float64) model.LearningSessionEvent {
	e := ev(typ, atSec)
	e.PositionSeconds = &pos
	return e
}

// Xem chăm chú 20 phút không chạm chuột (client bắn idle_start ở giây 60, không có interaction tới hết):
// active = 60 + 240 (ân hạn) + 900 × 0.5 = 750 -> A = 0.625; D = 1; P = 1 -> round(37.5 + 25 + 15) = 78, effective.
// Trước tinh chỉnh: active = 60 -> A = 0.05 -> 43 distracted (báo nhầm).
func TestFocusTuning_PassiveWatchingIsNotDistracted(t *testing.T) {
	events := []model.LearningSessionEvent{ev(model.LearningEventPlay, 0), ev(model.LearningEventIdleStart, 60)}
	res := evaluateFocus(events, 1_200_000, 1200, false)
	if res.timeline.activeMs != 750_000 || *res.score != 78 || *res.label != model.LearningLabelEffective {
		t.Fatalf("muốn active 750000, 78 effective; nhận %d, %d %s", res.timeline.activeMs, *res.score, *res.label)
	}
}

// Idle một mình không bao giờ xuống distracted: ngồi im cả phiên dài nhất (24 giờ) vẫn A ≥ 0.5 -> điểm ≥ 70.
func TestFocusTuning_IdleAloneNeverDistracted(t *testing.T) {
	events := []model.LearningSessionEvent{ev(model.LearningEventPlay, 0), ev(model.LearningEventIdleStart, 60)}
	res := evaluateFocus(events, 3*60*60_000, 0, false)
	if *res.label == model.LearningLabelDistracted || *res.score < 70 {
		t.Fatalf("idle một mình không được distracted, nhận %d %s", *res.score, *res.label)
	}
}

// Liếc tab 10 lần, mỗi lần 2 giây (alt-tab nhầm, xem thông báo) trong 10 phút: không lần nào đếm là chuyển tab.
func TestFocusTuning_BriefGlancesAreNotSwitches(t *testing.T) {
	events := []model.LearningSessionEvent{ev(model.LearningEventPlay, 0)}
	for i := 0; i < 10; i++ {
		at := float64(30 + i*55)
		events = append(events, ev(model.LearningEventTabHidden, at), ev(model.LearningEventTabVisible, at+2))
	}
	res := evaluateFocus(events, 600_000, 600, false)
	if res.timeline.switches != 0 || *res.label != model.LearningLabelEffective || *res.score < 95 {
		t.Fatalf("liếc ngắn không phải chuyển tab: switches=%d, %d %s", res.timeline.switches, *res.score, *res.label)
	}
}

// Rời tab đúng 5 giây là một lần chuyển (cận dưới focusMinSwitchMs tính).
func TestFocusTuning_SwitchThresholdIsInclusive(t *testing.T) {
	events := []model.LearningSessionEvent{ev(model.LearningEventPlay, 0),
		ev(model.LearningEventTabHidden, 100), ev(model.LearningEventTabVisible, 105)}
	if got := buildFocusTimeline(events, 600_000).switches; got != 1 {
		t.Fatalf("rời 5 giây phải là 1 lần chuyển, nhận %d", got)
	}
}

// Chuyển tab liên tục khi video đang phát: 10 phút, 8 lần, mỗi lần 40 giây.
// A = (600 − 320)/600 = 0.4667; switches/10 phút = 8 -> D = 0; P = 1 -> round(28 + 0 + 15) = 43, distracted.
func TestFocusTuning_FrequentSwitchingWhilePlayingIsDistracted(t *testing.T) {
	events := []model.LearningSessionEvent{ev(model.LearningEventPlay, 0)}
	for i := 0; i < 8; i++ {
		at := float64(20 + i*70)
		events = append(events, ev(model.LearningEventTabHidden, at), ev(model.LearningEventTabVisible, at+40))
	}
	res := evaluateFocus(events, 600_000, 600, false)
	if res.timeline.switches != 8 || *res.score != 43 || *res.label != model.LearningLabelDistracted {
		t.Fatalf("muốn 8 lần, 43 distracted; nhận %d, %d %s", res.timeline.switches, *res.score, *res.label)
	}
}

// Dừng video RỒI MỚI sang tab khác 20 phút (nghỉ giải lao) rồi quay lại học tiếp: khoảng nghỉ bỏ khỏi tổng thời gian,
// không đếm lần chuyển -> 100 effective.
func TestFocusTuning_PauseThenLeaveIsBreak(t *testing.T) {
	events := []model.LearningSessionEvent{
		ev(model.LearningEventPlay, 0), posEv(model.LearningEventPause, 300, 300),
		ev(model.LearningEventTabHidden, 305), ev(model.LearningEventTabVisible, 1505),
		ev(model.LearningEventPlay, 1510), posEv(model.LearningEventPause, 1810, 600),
	}
	res := evaluateFocus(events, 1_810_000, 600, false)
	tl := res.timeline
	if tl.breakMs != 1_200_000 || tl.totalMs != 610_000 || tl.switches != 0 {
		t.Fatalf("muốn nghỉ 1200000, tổng 610000, 0 lần chuyển; nhận %d %d %d", tl.breakMs, tl.totalMs, tl.switches)
	}
	if *res.score != 100 || *res.label != model.LearningLabelEffective {
		t.Fatalf("muốn 100 effective, nhận %d %s", *res.score, *res.label)
	}
}

// Xem xong, dừng, sang tab khác 30 phút rồi mới đóng: đoạn cuối là nghỉ, không phải mất tập trung.
func TestFocusTuning_FinishedThenLeftTabIsNotDistracted(t *testing.T) {
	events := []model.LearningSessionEvent{
		ev(model.LearningEventPlay, 0), posEv(model.LearningEventPause, 600, 600), ev(model.LearningEventTabHidden, 605),
	}
	res := evaluateFocus(events, 2_405_000, 600, false)
	if res.timeline.totalMs != 605_000 || *res.score != 100 || *res.label != model.LearningLabelEffective {
		t.Fatalf("muốn tổng 605000, 100 effective; nhận %d, %d %s", res.timeline.totalMs, *res.score, *res.label)
	}
}

// Rời khi video ĐANG PHÁT rồi player tự dừng sau đó (app mobile vào nền): vẫn là mất tập trung, không phải nghỉ.
func TestFocusTuning_LeaveWhilePlayingThenAutoPauseIsNotBreak(t *testing.T) {
	events := []model.LearningSessionEvent{
		ev(model.LearningEventPlay, 0), ev(model.LearningEventTabHidden, 300), ev(model.LearningEventPause, 301),
		ev(model.LearningEventTabVisible, 900), ev(model.LearningEventPlay, 901),
	}
	tl := buildFocusTimeline(events, 1_200_000)
	if tl.breakMs != 0 || tl.switches != 1 || tl.activeMs != 600_000 || tl.totalMs != 1_200_000 {
		t.Fatalf("muốn nghỉ 0, 1 lần chuyển, active 600000, tổng 1200000; nhận %+v", tl)
	}
}

// Bài không video (không có play): rời tab vẫn là mất tập trung như trước, không bị coi là nghỉ.
func TestFocusTuning_NoVideoLeavingStillCounts(t *testing.T) {
	events := []model.LearningSessionEvent{ev(model.LearningEventTabHidden, 60), ev(model.LearningEventTabVisible, 500)}
	tl := buildFocusTimeline(events, 600_000)
	if tl.breakMs != 0 || tl.switches != 1 || tl.activeMs != 160_000 {
		t.Fatalf("muốn nghỉ 0, 1 lần chuyển, active 160000; nhận %+v", tl)
	}
}

// Ôn lại bài đã hoàn thành: xem 2x và tua 4 lần không bị gắn superficial (cùng dữ liệu với
// TestFocus_FastAndSkippingIsSuperficial).
func TestFocusTuning_ReviewingIsNotSuperficial(t *testing.T) {
	events := []model.LearningSessionEvent{rateEv(model.LearningEventPlay, 0, 2)}
	for i, at := range []float64{60, 120, 180, 240} {
		events = append(events, seekEv(at, float64(i*200+100), float64(i*200+300)))
	}
	res := evaluateFocus(events, 1_200_000, 1800, true)
	if *res.score != 85 || *res.label != model.LearningLabelEffective {
		t.Fatalf("ôn bài muốn 85 effective, nhận %d %s", *res.score, *res.label)
	}
}

// ===== Luật gửi cảnh báo phụ huynh =====

func endedSession(endedAgo time.Duration, now time.Time) *model.LearningSession {
	ended := now.Add(-endedAgo)
	return &model.LearningSession{ID: uuid.New(), LessonID: uuid.New(), UserID: uuid.New(), EndedAt: &ended}
}

func distractedResult() focusResult {
	events := []model.LearningSessionEvent{ev(model.LearningEventPlay, 0)}
	for i := 0; i < 8; i++ {
		at := float64(20 + i*70)
		events = append(events, ev(model.LearningEventTabHidden, at), ev(model.LearningEventTabVisible, at+40))
	}
	return evaluateFocus(events, 600_000, 600, false)
}

func TestFocusAlert_DistractedRecentSessionAlerts(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	alert, ok := decideFocusAlert(endedSession(time.Minute, now), distractedResult(), now)
	if !ok || alert.Score != 43 || alert.TabSwitches != 8 || alert.AwayMinutes != 5 || alert.Label != model.LearningLabelDistracted {
		t.Fatalf("phải báo 43 điểm, 8 lần, ~5 phút; nhận ok=%v %+v", ok, alert)
	}
}

func TestFocusAlert_SkipsWithoutEnoughEvidenceOrTooLate(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	if _, ok := decideFocusAlert(endedSession(7*time.Hour, now), distractedResult(), now); ok {
		t.Fatal("phiên chốt muộn quá 6 giờ không được báo")
	}
	// 2 phút 40 giây học, rời tab nhiều: dưới 3 phút thời gian học -> không đủ bằng chứng.
	short := []model.LearningSessionEvent{ev(model.LearningEventPlay, 0),
		ev(model.LearningEventTabHidden, 20), ev(model.LearningEventTabVisible, 120)}
	res := evaluateFocus(short, 160_000, 600, false)
	if _, ok := decideFocusAlert(endedSession(time.Minute, now), res, now); ok {
		t.Fatalf("phiên dưới 3 phút không được báo (%d %s)", *res.score, *res.label)
	}
	effective := evaluateFocus([]model.LearningSessionEvent{ev(model.LearningEventPlay, 0)}, 600_000, 600, false)
	if _, ok := decideFocusAlert(endedSession(time.Minute, now), effective, now); ok {
		t.Fatal("phiên effective không được báo")
	}
	abandoned := evaluateFocus([]model.LearningSessionEvent{ev(model.LearningEventPlay, 0), posEv(model.LearningEventPause, 200, 200),
		ev(model.LearningEventPlay, 201), ev(model.LearningEventTabHidden, 202)}, 300_000, 3600, false)
	if *abandoned.label != model.LearningLabelAbandoned {
		t.Fatalf("dữ liệu test phải là abandoned, nhận %s", *abandoned.label)
	}
	if _, ok := decideFocusAlert(endedSession(time.Minute, now), abandoned, now); ok {
		t.Fatal("abandoned không được báo")
	}
}

func TestFocusAlert_TextExplainsReasons(t *testing.T) {
	title, content := focusAlertText("An", focusAlert{LessonTitle: "Đệ quy", Score: 43, Label: model.LearningLabelDistracted,
		TabSwitches: 8, AwayMinutes: 5})
	if title != "An mất tập trung khi học" ||
		content != "An mất tập trung khi học \"Đệ quy\" (43/100 điểm tập trung): chuyển tab/ứng dụng 8 lần, rời màn hình khoảng 5 phút." {
		t.Fatalf("nội dung sai: %q / %q", title, content)
	}
	_, content = focusAlertText("An", focusAlert{Score: 50, Label: model.LearningLabelSuperficial, AvgRate: 2, ForwardSeeks: 4})
	if !strings.Contains(content, "học lướt bài học video") || !strings.Contains(content, "2.0x") || !strings.Contains(content, "4 đoạn") {
		t.Fatalf("nội dung superficial sai: %q", content)
	}
}
