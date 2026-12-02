package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

type stubSessionEvalLLM struct {
	configured bool
	modelName  string
	result     *dto.SessionAIAnalysisDTO
	err        error
	calls      int
}

func (s *stubSessionEvalLLM) Configured() bool  { return s.configured }
func (s *stubSessionEvalLLM) ModelName() string { return s.modelName }
func (s *stubSessionEvalLLM) Evaluate(_ context.Context, _ sessionEvalPromptPayload) (*dto.SessionAIAnalysisDTO, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	return s.result, nil
}

func floatPtr(v float64) *float64 { return &v }

func TestComputeVideoEvaluation_ExcellentFocusedWithQuizAndRewind(t *testing.T) {
	watched := 96.0
	comp := 90
	resp := 100
	events := []model.LearningSessionEvent{
		{EventType: model.LearningEventPlay, AtMs: 0, PositionSeconds: floatPtr(0), Rate: floatPtr(1.0)},
		{EventType: model.LearningEventSeek, AtMs: 120_000, FromSeconds: floatPtr(130), ToSeconds: floatPtr(105)},
		{EventType: model.LearningEventSeek, AtMs: 150_000, FromSeconds: floatPtr(132), ToSeconds: floatPtr(106)},
		{EventType: model.LearningEventInteraction, AtMs: 300_000, PositionSeconds: floatPtr(300)},
		{EventType: model.LearningEventPause, AtMs: 600_000, PositionSeconds: floatPtr(590)},
	}
	res := computeVideoEvaluation(videoEvalInput{
		StudentName:      "Minh Anh",
		LessonTitle:      "Vòng lặp For trong Python",
		CourseTitle:      "Python nền tảng",
		Events:           events,
		TotalMs:          600_000,
		VideoDurationSec: 600,
		LessonCompleted:  true,
		WatchedPct:       &watched,
		StudyReport: &StudyReport{
			Answered:           4,
			Correct:            4,
			ComprehensionScore: &comp,
			ResponseScore:      &resp,
		},
		RecentAvgScore: floatPtr(78.0),
	})

	if res.OverallScore < 85 || res.PerformanceBand != model.PerformanceBandExcellent {
		t.Fatalf("expected excellent >=85, got score=%d band=%s", res.OverallScore, res.PerformanceBand)
	}
	if res.RiskLevel != RiskLow {
		t.Fatalf("expected low risk, got %s", res.RiskLevel)
	}
	if res.ScoreDelta == nil || *res.ScoreDelta <= 0 {
		t.Fatalf("expected positive score delta vs 78.0, got %+v", res.ScoreDelta)
	}
	if len(res.Metrics.RewindHotspots) == 0 {
		t.Fatalf("expected rewind hotspot for 105-132s repeated rewind")
	}
	if len(res.Timeline) != 6 {
		t.Fatalf("expected 6 timeline slices, got %d", len(res.Timeline))
	}
	if len(res.FallbackAnalysis.KeyMoments) == 0 || len(res.FallbackAnalysis.ParentActionItems) == 0 {
		t.Fatalf("expected rich fallback analysis: %+v", res.FallbackAnalysis)
	}
}

func TestComputeVideoEvaluation_DistractedSuperficial(t *testing.T) {
	watched := 32.0
	events := []model.LearningSessionEvent{
		{EventType: model.LearningEventPlay, AtMs: 0, PositionSeconds: floatPtr(0), Rate: floatPtr(2.0)},
		{EventType: model.LearningEventTabHidden, AtMs: 30_000},
		{EventType: model.LearningEventTabVisible, AtMs: 120_000},
		{EventType: model.LearningEventSeek, AtMs: 130_000, FromSeconds: floatPtr(60), ToSeconds: floatPtr(120)},
		{EventType: model.LearningEventTabHidden, AtMs: 140_000},
		{EventType: model.LearningEventTabVisible, AtMs: 240_000},
		{EventType: model.LearningEventSeek, AtMs: 250_000, FromSeconds: floatPtr(130), ToSeconds: floatPtr(220)},
		{EventType: model.LearningEventSeek, AtMs: 260_000, FromSeconds: floatPtr(220), ToSeconds: floatPtr(310)},
		{EventType: model.LearningEventTabHidden, AtMs: 270_000},
		{EventType: model.LearningEventTabVisible, AtMs: 360_000},
	}
	res := computeVideoEvaluation(videoEvalInput{
		StudentName:      "Hoàng Nam",
		LessonTitle:      "Hàm đệ quy",
		CourseTitle:      "Thuật toán cơ bản",
		Events:           events,
		TotalMs:          400_000,
		VideoDurationSec: 1200,
		LessonCompleted:  false,
		WatchedPct:       &watched,
	})

	if res.OverallScore >= 55 || res.PerformanceBand != model.PerformanceBandNeedsAttention {
		t.Fatalf("expected needs_attention <55, got score=%d band=%s", res.OverallScore, res.PerformanceBand)
	}
	if res.RiskLevel != RiskHigh {
		t.Fatalf("expected high risk, got %s", res.RiskLevel)
	}
	if res.FocusLabel == nil || *res.FocusLabel != model.LearningLabelSuperficial {
		t.Fatalf("expected superficial label, got %v", res.FocusLabel)
	}
}

func TestComputeLiveEvaluation_ActiveVsLateBrief(t *testing.T) {
	onTab := 92
	comp := 85
	resp := 100
	good := computeLiveEvaluation(liveEvalInput{
		StudentName:        "Lan Chi",
		SessionTitle:       "Chữa đề thi thử Toán buổi 4",
		ClassName:          "Toán 10A",
		TeacherName:        "Thầy Hùng",
		SessionDurationSec: 3600,
		PresenceSeconds:    3540,
		JoinedLateMinutes:  1,
		LeftEarlyMinutes:   0,
		ChatMessagesCount:  5,
		AttendanceStatus:   "present",
		StudyReport: &StudyReport{
			Answered:           3,
			Correct:            3,
			OnTabPercentage:    &onTab,
			ComprehensionScore: &comp,
			ResponseScore:      &resp,
			Timeline: map[int]StudyObservationBin{
				0:   {Seconds: 30, OnTab: 30},
				30:  {Seconds: 30, OnTab: 28},
				60:  {Seconds: 30, OnTab: 29},
				90:  {Seconds: 30, OnTab: 25},
				120: {Seconds: 30, OnTab: 30},
				150: {Seconds: 30, OnTab: 27},
			},
		},
		StudySummary: []string{"Phương pháp biến đổi bất đẳng thức Cauchy"},
	})
	if good.OverallScore < 85 || good.PerformanceBand != model.PerformanceBandExcellent {
		t.Fatalf("expected live excellent, got score=%d band=%s", good.OverallScore, good.PerformanceBand)
	}
	if good.FocusLabel == nil || *good.FocusLabel != LiveLabelPresentFull {
		t.Fatalf("expected present_full, got %v", good.FocusLabel)
	}
	if len(good.Timeline) == 0 {
		t.Fatalf("expected timeline from study assist bins")
	}

	poor := computeLiveEvaluation(liveEvalInput{
		StudentName:        "Tuấn Kiệt",
		SessionTitle:       "Chữa đề thi thử Toán buổi 4",
		ClassName:          "Toán 10A",
		SessionDurationSec: 3600,
		PresenceSeconds:    900,
		JoinedLateMinutes:  20,
		LeftEarlyMinutes:   25,
		ChatMessagesCount:  0,
		AttendanceStatus:   "late",
	})
	if poor.OverallScore >= 55 || poor.RiskLevel != RiskHigh {
		t.Fatalf("expected poor live score <55 & high risk, got score=%d risk=%s", poor.OverallScore, poor.RiskLevel)
	}
	if poor.FocusLabel == nil || *poor.FocusLabel != LiveLabelBriefVisit {
		t.Fatalf("expected brief_visit, got %v", poor.FocusLabel)
	}
}

func TestParseAndRunHybridAIEvaluation(t *testing.T) {
	fenced := "```json\n{\"headline\":\"Học tập xuất sắc\",\"summary\":\"Con tập trung tốt suốt bài giảng.\",\"strengths\":[\"Tập trung 95%\"],\"areas_to_improve\":[\"Nên ghi chú thêm\"],\"parent_action_items\":[\"Khen ngợi con\"],\"student_next_steps\":[\"Làm bài tập cuối chương\"],\"topic_mastery\":\"Nắm chắc bài\",\"key_moments\":[{\"timestamp_label\":\"01:20–01:50\",\"from_seconds\":80,\"to_seconds\":110,\"kind\":\"struggle\",\"description\":\"Tua lại 2 lần\"}]}\n```"
	parsed, err := parseSessionAIAnalysis(fenced)
	if err != nil {
		t.Fatalf("parse fenced json failed: %v", err)
	}
	if parsed.Headline != "Học tập xuất sắc" || len(parsed.KeyMoments) != 1 {
		t.Fatalf("unexpected parsed result: %+v", parsed)
	}

	fallback := dto.SessionAIAnalysisDTO{
		Headline:          "Fallback headline",
		Summary:           "Fallback summary",
		Strengths:         []string{"S1"},
		ParentActionItems: []string{"P1"},
		TopicMastery:      "Fallback mastery",
	}

	// LLM succeeds -> source = ai_llm
	okLLM := &stubSessionEvalLLM{configured: true, modelName: "DeepSeek-V4-Flash", result: parsed}
	got, src, mdl := runHybridAIEvaluation(context.Background(), okLLM, sessionEvalPromptPayload{}, fallback)
	if src != model.EvaluationSourceAILLM || mdl != "DeepSeek-V4-Flash" || got.Headline != "Học tập xuất sắc" {
		t.Fatalf("expected ai_llm success, got src=%s model=%s headline=%s", src, mdl, got.Headline)
	}

	// LLM errors -> graceful fallback
	errLLM := &stubSessionEvalLLM{configured: true, modelName: "DeepSeek-V4-Flash", err: errors.New("timeout")}
	got2, src2, mdl2 := runHybridAIEvaluation(context.Background(), errLLM, sessionEvalPromptPayload{}, fallback)
	if src2 != model.EvaluationSourceRuleBased || mdl2 != "rule_based_v1" || !strings.Contains(got2.Headline, "Fallback") {
		t.Fatalf("expected rule_based_fallback, got src=%s model=%s headline=%s", src2, mdl2, got2.Headline)
	}
}
