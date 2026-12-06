package service

import (
	"fmt"
	"math"
	"sort"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Phần thuần (không DB, không gọi mạng) tính điểm đa chiều, timeline, mốc chú ý và fallback phân tích sư phạm
// cho từng phiên học Video hoặc Buổi học trực tuyến (UC-G8).

const (
	LiveLabelPresentFull = "present_full"
	LiveLabelJoinedLate  = "joined_late"
	LiveLabelLeftEarly   = "left_early"
	LiveLabelBriefVisit  = "brief_visit"
)

type videoEvalInput struct {
	StudentName      string
	LessonTitle      string
	CourseTitle      string
	Events           []model.LearningSessionEvent
	TotalMs          int64
	VideoDurationSec int
	LessonCompleted  bool
	WatchedPct       *float64
	StudyReport      *StudyReport
	StudySummary     []string
	RecentAvgScore   *float64
	// SessionLabel: nhãn đã chốt của phiên (learning_sessions.label) — dùng lại để phiếu và cảnh báo phụ huynh cùng một
	// nhãn (luật ôn bài cũ cần biết bài hoàn thành TRƯỚC phiên, chỉ LearningSessionService biết). nil thì tính lại.
	SessionLabel *string
}

type liveEvalInput struct {
	StudentName        string
	SessionTitle       string
	ClassName          string
	CourseTitle        string
	TeacherName        string
	SessionDurationSec int
	PresenceSeconds    int
	JoinedLateMinutes  int
	LeftEarlyMinutes   int
	ChatMessagesCount  int
	AttendanceStatus   string
	StudyReport        *StudyReport
	StudySummary       []string
	RecentAvgScore     *float64
}

type computedSessionEvaluation struct {
	DurationSeconds    int
	ActiveSeconds      int
	OverallScore       int
	FocusScore         *int
	EngagementScore    *int
	ComprehensionScore *int
	DisciplineScore    *int
	PerformanceBand    string
	RiskLevel          string
	FocusLabel         *string
	ScoreDelta         *float64
	Metrics            dto.SessionEvaluationMetricsDTO
	Timeline           []dto.SessionTimelineSegmentDTO
	FallbackAnalysis   dto.SessionAIAnalysisDTO
}

func clampScore(v float64) int {
	r := int(math.Round(v))
	if r < 0 {
		return 0
	}
	if r > 100 {
		return 100
	}
	return r
}

func intPtr(v int) *int { return &v }

// Bằng chứng cho điểm hiểu bài (UC-G8): "quiz" khi có câu hỏi kiểm tra đã trả lời, "none" khi không có.
const (
	ComprehensionEvidenceQuiz = "quiz"
	ComprehensionEvidenceNone = "none"
)

// noComprehensionEvidenceText: câu cố định khi không có câu hỏi kiểm tra — không được khẳng định con đã hiểu hay chưa.
const noComprehensionEvidenceText = "Buổi này chưa có câu hỏi kiểm tra nên chưa đánh giá được mức hiểu bài; con nên làm phần \"Tổng kết & luyện tập\" để kiểm tra lại."

func comprehensionEvidence(comp *int) string {
	if comp == nil {
		return ComprehensionEvidenceNone
	}
	return ComprehensionEvidenceQuiz
}

func classifyPerformanceBand(score int) string {
	switch {
	case score >= 85:
		return model.PerformanceBandExcellent
	case score >= 70:
		return model.PerformanceBandGood
	case score >= 55:
		return model.PerformanceBandAverage
	default:
		return model.PerformanceBandNeedsAttention
	}
}

func classifySessionRisk(score int, label *string, missedImportant bool) string {
	if score < 55 || missedImportant {
		return RiskHigh
	}
	if label != nil && (*label == model.LearningLabelAbandoned || *label == LiveLabelBriefVisit) {
		return RiskHigh
	}
	if score < 72 {
		return RiskMedium
	}
	if label != nil && (*label == model.LearningLabelDistracted || *label == model.LearningLabelSuperficial || *label == LiveLabelJoinedLate || *label == LiveLabelLeftEarly) {
		return RiskMedium
	}
	return RiskLow
}

func weightedOverallScore(parts []struct {
	score  *int
	weight float64
}) int {
	sumW := 0.0
	acc := 0.0
	for _, p := range parts {
		if p.score != nil && p.weight > 0 {
			acc += float64(*p.score) * p.weight
			sumW += p.weight
		}
	}
	if sumW == 0 {
		return 50
	}
	return clampScore(acc / sumW)
}

func computeScoreDelta(overall int, recentAvg *float64) *float64 {
	if recentAvg == nil {
		return nil
	}
	d := round1(float64(overall) - *recentAvg)
	return &d
}

// buildVideoTimelineSlices chia phiên học video thành 6 đoạn đều theo thời gian thực để vẽ biểu đồ nhịp tập trung.
func buildVideoTimelineSlices(events []model.LearningSessionEvent, totalMs int64) []dto.SessionTimelineSegmentDTO {
	if totalMs <= 0 {
		return []dto.SessionTimelineSegmentDTO{}
	}
	const sliceCount = 6
	sliceMs := totalMs / sliceCount
	if sliceMs < 5_000 {
		// Phiên ngắn (< 30s): gom tối thiểu 3 lát hoặc 1 lát.
		n := int(math.Max(1, math.Min(3, math.Ceil(float64(totalMs)/10_000))))
		sliceMs = totalMs / int64(n)
		if sliceMs <= 0 {
			sliceMs = totalMs
		}
	}
	actualSlices := int(math.Ceil(float64(totalMs) / float64(sliceMs)))
	if actualSlices > sliceCount {
		actualSlices = sliceCount
		sliceMs = int64(math.Ceil(float64(totalMs) / float64(actualSlices)))
	}

	activePerSlice := make([]int64, actualSlices)
	eventsPerSlice := make([]int, actualSlices)
	distractPerSlice := make([]int, actualSlices)
	rewindsPerSlice := make([]int, actualSlices)

	hidden, blurred, idle := false, false, false
	var prevAt int64
	addActive := func(from, to int64) {
		if to <= from || hidden || blurred || idle {
			return
		}
		for i := 0; i < actualSlices; i++ {
			sStart := int64(i) * sliceMs
			sEnd := sStart + sliceMs
			if i == actualSlices-1 || sEnd > totalMs {
				sEnd = totalMs
			}
			ovStart := from
			if sStart > ovStart {
				ovStart = sStart
			}
			ovEnd := to
			if sEnd < ovEnd {
				ovEnd = sEnd
			}
			if ovEnd > ovStart {
				activePerSlice[i] += ovEnd - ovStart
			}
		}
	}

	for _, e := range events {
		at := e.AtMs
		if at < prevAt {
			at = prevAt
		}
		if at > totalMs {
			at = totalMs
		}
		addActive(prevAt, at)
		prevAt = at

		idx := int(at / sliceMs)
		if idx >= actualSlices {
			idx = actualSlices - 1
		}
		if idx < 0 {
			idx = 0
		}
		eventsPerSlice[idx]++
		switch e.EventType {
		case model.LearningEventTabHidden:
			if !hidden && !blurred {
				distractPerSlice[idx]++
			}
			hidden = true
		case model.LearningEventTabVisible:
			hidden = false
		case model.LearningEventWindowBlur:
			if !hidden && !blurred {
				distractPerSlice[idx]++
			}
			blurred = true
		case model.LearningEventWindowFocus:
			blurred = false
		case model.LearningEventIdleStart:
			idle = true
		case model.LearningEventIdleEnd, model.LearningEventInteraction:
			idle = false
		case model.LearningEventSeek:
			if e.FromSeconds != nil && e.ToSeconds != nil && *e.ToSeconds < *e.FromSeconds {
				rewindsPerSlice[idx]++
			}
		}
	}
	addActive(prevAt, totalMs)

	out := make([]dto.SessionTimelineSegmentDTO, 0, actualSlices)
	for i := 0; i < actualSlices; i++ {
		sStart := int64(i) * sliceMs
		sEnd := sStart + sliceMs
		if i == actualSlices-1 || sEnd > totalMs {
			sEnd = totalMs
		}
		dur := sEnd - sStart
		pct := 0.0
		if dur > 0 {
			pct = round1(float64(activePerSlice[i]) / float64(dur) * 100)
		}
		note := ""
		switch {
		case distractPerSlice[i] >= 2:
			note = fmt.Sprintf("Chuyển tab/rời cửa sổ %d lần", distractPerSlice[i])
		case rewindsPerSlice[i] >= 2:
			note = fmt.Sprintf("Tua lại %d lần để nghe kỹ", rewindsPerSlice[i])
		case pct >= 85:
			note = "Tập trung ổn định"
		case pct < 50:
			note = "Giảm tập trung / rời màn hình"
		}
		out = append(out, dto.SessionTimelineSegmentDTO{
			Label:         fmt.Sprintf("%s–%s", clockLabel(float64(sStart)/1000), clockLabel(float64(sEnd)/1000)),
			OffsetSeconds: int(sStart / 1000),
			EngagementPct: pct,
			EventsCount:   eventsPerSlice[i],
			Note:          note,
		})
	}
	return out
}

func computeVideoEvaluation(in videoEvalInput) computedSessionEvaluation {
	tl := buildFocusTimeline(in.Events, in.TotalMs)
	durationSec := int(math.Max(1, math.Round(float64(tl.totalMs)/1000)))
	activeSec := int(tl.activeMs / 1000)
	if activeSec > durationSec {
		activeSec = durationSec
	}
	activeRatio := 0.0
	if tl.totalMs > 0 {
		activeRatio = round1(float64(tl.activeMs) / float64(tl.totalMs) * 100)
	}

	pauseCount := 0
	for _, e := range in.Events {
		if e.EventType == model.LearningEventPause {
			pauseCount++
		}
	}
	idleTotalMs := int64(0)
	for _, d := range tl.idlePeriodsMs {
		idleTotalMs += d
	}

	// 1. Focus score (dùng công thức chuẩn learning_focus_rules.go; với phiên < 60s vẫn chấm điểm định lượng mềm từ activeRatio & switches).
	fScoreVal := focusScore(tl)
	labelStr := focusLabel(tl, fScoreVal, in.VideoDurationSec, false)
	if in.SessionLabel != nil && *in.SessionLabel != "" {
		labelStr = *in.SessionLabel
	}
	focusLabelCopy := labelStr

	// Video coverage %
	var coveragePct *float64
	if in.WatchedPct != nil && *in.WatchedPct > 0 {
		v := math.Min(100, round1(*in.WatchedPct))
		coveragePct = &v
	} else if in.VideoDurationSec > 0 && tl.maxPositionSeconds > 0 {
		v := math.Min(100, round1(tl.maxPositionSeconds/float64(in.VideoDurationSec)*100))
		coveragePct = &v
	}

	// Rewind hotspots
	hotspots := []dto.SessionRewindHotspotDTO{}
	if len(tl.rewinds) > 0 {
		ranges := rewatchRanges(tl.rewinds)
		for _, r := range ranges {
			cnt := 0
			for _, sp := range tl.rewinds {
				if sp.to < r[1] && sp.from > r[0] {
					cnt++
				}
			}
			if cnt < 2 {
				cnt = 2
			}
			hotspots = append(hotspots, dto.SessionRewindHotspotDTO{
				FromSeconds: r[0],
				ToSeconds:   r[1],
				Label:       fmt.Sprintf("%s–%s", clockLabel(r[0]), clockLabel(r[1])),
				RewindCount: cnt,
			})
		}
	}

	// 2. Engagement score (chủ động: active ratio + độ phủ video/hoàn thành + tương tác Study Assist nếu có)
	engBase := activeRatio * 0.65
	if in.LessonCompleted {
		engBase += 35
	} else if coveragePct != nil {
		engBase += (*coveragePct) * 0.35
	} else {
		// Không rõ độ dài video: dựa vào thời lượng học tích cực (chuẩn 10 phút = 100%)
		engBase += math.Min(35, (float64(activeSec)/600.0)*35.0)
	}
	if in.StudyReport != nil && in.StudyReport.ResponseScore != nil {
		engBase = engBase*0.7 + float64(*in.StudyReport.ResponseScore)*0.3
	}
	engScore := clampScore(engBase)

	// 3. Comprehension score: CHỈ lấy từ câu hỏi Study Assist mà học sinh đã trả lời. Không có quiz thì nil — KHÔNG ước lượng
	// từ hành vi xem (xem hết video không chứng minh đã hiểu). Đây là câu "con hiểu bài chưa" mà phụ huynh đọc, nên thiếu
	// bằng chứng thì phải nói thiếu; weightedOverallScore tự chia lại trọng số khi một phần là nil.
	var compScore *int
	if in.StudyReport != nil && in.StudyReport.ComprehensionScore != nil && in.StudyReport.Answered > 0 {
		c := *in.StudyReport.ComprehensionScore
		compScore = &c
	}

	// 4. Discipline score (kỷ luật & nhịp học: tốc độ xem hợp lý, không bỏ đoạn, ít chuyển tab)
	paceVal := math.Max(0, paceRateFactor(tl.avgRate())-focusForwardSeekPenalty*float64(tl.forwardSeeks)) * 100
	switchesPer10Min := 0.0
	if tl.totalMs > 0 {
		switchesPer10Min = float64(tl.switches) / (float64(tl.totalMs) / 600_000)
	}
	switchDiscipline := (1 - math.Min(1, switchesPer10Min/focusSwitchesPer10MinFull)) * 100
	discScore := clampScore(0.55*paceVal + 0.45*switchDiscipline)

	overall := weightedOverallScore([]struct {
		score  *int
		weight float64
	}{
		{intPtr(fScoreVal), 0.35},
		{intPtr(engScore), 0.25},
		{compScore, 0.20},
		{intPtr(discScore), 0.20},
	})

	band := classifyPerformanceBand(overall)
	risk := classifySessionRisk(overall, &focusLabelCopy, labelStr == model.LearningLabelAbandoned && !in.LessonCompleted)
	delta := computeScoreDelta(overall, in.RecentAvgScore)

	metrics := dto.SessionEvaluationMetricsDTO{
		ActiveRatioPct:       activeRatio,
		TabSwitches:          tl.switches,
		AvgPlaybackRate:      round1(tl.avgRate()),
		ForwardSeeks:         tl.forwardSeeks,
		RewindCount:          len(tl.rewinds),
		PauseCount:           pauseCount,
		IdleSeconds:          int(idleTotalMs / 1000),
		VideoDurationSeconds: in.VideoDurationSec,
		VideoCoveragePct:     coveragePct,
		LessonCompleted:      in.LessonCompleted,
		RewindHotspots:       hotspots,
		StudyAssistSummary:   in.StudySummary,
	}
	if in.StudyReport != nil {
		metrics.StudyAssistAnswered = in.StudyReport.Answered
		metrics.StudyAssistCorrect = in.StudyReport.Correct
		metrics.StudyAssistTimedOut = in.StudyReport.TimedOut
		metrics.StudyAssistComprehension = in.StudyReport.ComprehensionScore
		metrics.StudyAssistResponse = in.StudyReport.ResponseScore
		metrics.StudyAssistOnTabPct = in.StudyReport.OnTabPercentage
	}

	metrics.ComprehensionEvidence = comprehensionEvidence(compScore)
	timeline := buildVideoTimelineSlices(in.Events, tl.totalMs)
	fallback := buildVideoFallbackAnalysis(in, metrics, overall, fScoreVal, engScore, compScore, discScore, band, labelStr, delta, activeSec)

	return computedSessionEvaluation{
		DurationSeconds:    durationSec,
		ActiveSeconds:      activeSec,
		OverallScore:       overall,
		FocusScore:         intPtr(fScoreVal),
		EngagementScore:    intPtr(engScore),
		ComprehensionScore: compScore,
		DisciplineScore:    intPtr(discScore),
		PerformanceBand:    band,
		RiskLevel:          risk,
		FocusLabel:         &focusLabelCopy,
		ScoreDelta:         delta,
		Metrics:            metrics,
		Timeline:           timeline,
		FallbackAnalysis:   fallback,
	}
}

func buildVideoFallbackAnalysis(
	in videoEvalInput,
	m dto.SessionEvaluationMetricsDTO,
	overall, focus, eng int,
	comp *int,
	disc int,
	band, focusLabel string,
	delta *float64,
	activeSec int,
) dto.SessionAIAnalysisDTO {
	name := in.StudentName
	if name == "" {
		name = "Học sinh"
	}
	activeMin := int(math.Max(1, math.Round(float64(activeSec)/60.0)))
	if activeSec < 60 {
		activeMin = 0
	}
	timeText := fmt.Sprintf("%d phút", activeMin)
	if activeMin == 0 {
		timeText = fmt.Sprintf("%d giây", activeSec)
	}

	var headline string
	switch band {
	case model.PerformanceBandExcellent:
		headline = fmt.Sprintf("%s học bài \"%s\" rất tập trung và đạt hiệu suất xuất sắc (%d/100).", name, in.LessonTitle, overall)
	case model.PerformanceBandGood:
		headline = fmt.Sprintf("%s hoàn thành phiên học \"%s\" tốt (%d/100) với nhịp học ổn định.", name, in.LessonTitle, overall)
	case model.PerformanceBandAverage:
		headline = fmt.Sprintf("%s học bài \"%s\" ở mức trung bình (%d/100), cần cải thiện độ tập trung.", name, in.LessonTitle, overall)
	default:
		headline = fmt.Sprintf("%s cần được nhắc nhở khi học bài \"%s\" (hiệu suất %d/100).", name, in.LessonTitle, overall)
	}

	summary := fmt.Sprintf("Trong phiên học video \"%s\", %s đã học tích cực %s (tỷ lệ tập trung %.0f%%), đạt %d/100 điểm hiệu suất tổng thể.",
		in.LessonTitle, name, timeText, m.ActiveRatioPct, overall)
	if m.VideoCoveragePct != nil {
		summary += fmt.Sprintf(" Độ phủ nội dung video đạt %.0f%%.", *m.VideoCoveragePct)
	}
	if m.StudyAssistAnswered > 0 && comp != nil {
		summary += fmt.Sprintf(" Ở phần câu hỏi ôn tập nhanh AI, con trả lời đúng %d/%d câu (nắm bài %d%%).", m.StudyAssistCorrect, m.StudyAssistAnswered, *comp)
	}
	if delta != nil {
		if *delta >= 3 {
			summary += fmt.Sprintf(" Hiệu suất tăng +%.1f điểm so với trung bình các buổi gần đây.", *delta)
		} else if *delta <= -3 {
			summary += fmt.Sprintf(" Hiệu suất giảm %.1f điểm so với trung bình các buổi gần đây.", math.Abs(*delta))
		}
	}

	strengths := []string{}
	if focus >= 75 {
		strengths = append(strengths, fmt.Sprintf("Duy trì mức độ tập trung cao (%d/100) với tỷ lệ ở màn hình bài học đạt %.0f%%.", focus, m.ActiveRatioPct))
	}
	if m.LessonCompleted {
		strengths = append(strengths, "Đã hoàn thành trọn vẹn bài giảng video theo yêu cầu của khoá học.")
	} else if m.VideoCoveragePct != nil && *m.VideoCoveragePct >= 70 {
		strengths = append(strengths, fmt.Sprintf("Theo dõi được %.0f%% thời lượng nội dung bài giảng.", *m.VideoCoveragePct))
	}
	if m.AvgPlaybackRate <= 1.25 && m.ForwardSeeks <= 1 {
		strengths = append(strengths, fmt.Sprintf("Giữ nhịp xem bài khoa học (tốc độ trung bình %.1fx), không tua bỏ nội dung.", m.AvgPlaybackRate))
	}
	if m.StudyAssistAnswered > 0 && comp != nil && *comp >= 70 {
		strengths = append(strengths, fmt.Sprintf("Nắm vững kiến thức vừa học qua quiz nhanh AI (%d/%d câu đúng).", m.StudyAssistCorrect, m.StudyAssistAnswered))
	}
	if len(strengths) == 0 {
		strengths = append(strengths, fmt.Sprintf("Con đã chủ động mở bài học \"%s\" và dành %s tương tác với nội dung.", in.LessonTitle, timeText))
	}

	areas := []string{}
	if m.TabSwitches >= 3 {
		areas = append(areas, fmt.Sprintf("Chuyển tab hoặc rời cửa sổ bài học %d lần trong phiên, dễ làm gián đoạn mạch hiểu bài.", m.TabSwitches))
	}
	if m.ForwardSeeks >= 3 || m.AvgPlaybackRate > 1.5 {
		areas = append(areas, fmt.Sprintf("Có dấu hiệu xem lướt (tốc độ %.1fx, tua tới bỏ đoạn %d lần).", m.AvgPlaybackRate, m.ForwardSeeks))
	}
	if len(m.RewindHotspots) > 0 {
		areas = append(areas, fmt.Sprintf("Tua lại nhiều lần ở đoạn %s — có thể kiến thức tại mốc này còn khó hiểu.", m.RewindHotspots[0].Label))
	}
	if m.IdleSeconds >= 90 {
		areas = append(areas, fmt.Sprintf("Có tổng cộng %d giây ngừng tương tác khi video vẫn chạy.", m.IdleSeconds))
	}
	if m.StudyAssistAnswered > 0 && comp != nil && *comp < 70 {
		areas = append(areas, fmt.Sprintf("Tỷ lệ trả lời đúng câu hỏi kiểm tra nhanh mới đạt %d%%, cần ôn lại các ý chính.", *comp))
	}
	if focusLabel == model.LearningLabelAbandoned {
		areas = append(areas, "Phiên học kết thúc khá sớm trước khi xem đủ phần trọng tâm của video.")
	}
	if len(areas) == 0 {
		areas = append(areas, "Tiếp tục duy trì thói quen ghi chú nhanh ý chính và làm thêm bài tập thực hành cuối bài.")
	}

	parentActions := []string{}
	switch band {
	case model.PerformanceBandExcellent, model.PerformanceBandGood:
		parentActions = append(parentActions, fmt.Sprintf("Khen ngợi sự tập trung của %s sau bài \"%s\" để duy trì động lực học tập tích cực.", name, in.LessonTitle))
		if len(m.RewindHotspots) > 0 {
			parentActions = append(parentActions, fmt.Sprintf("Hỏi han nhẹ nhàng xem con đã hiểu rõ phần kiến thức ở mốc %s chưa, khuyến khích con nhắn hỏi giảng viên nếu còn vướng.", m.RewindHotspots[0].Label))
		} else {
			parentActions = append(parentActions, "Khuyến khích con tóm tắt lại 2–3 ý chính vừa học bằng lời của mình trong bữa tối.")
		}
	default:
		parentActions = append(parentActions, "Trao đổi nhẹ nhàng cùng con để tạo không gian học yên tĩnh, tắt bớt các thẻ trình duyệt/thông báo gây xao nhãng.")
		parentActions = append(parentActions, fmt.Sprintf("Cùng con lên lịch xem lại bài \"%s\" vào khung giờ tỉnh táo (chia thành các đoạn 15–20 phút).", in.LessonTitle))
	}

	studentSteps := []string{}
	for _, h := range m.RewindHotspots {
		studentSteps = append(studentSteps, fmt.Sprintf("Xem kỹ lại đoạn video %s và ghi chú lại khái niệm chính.", h.Label))
	}
	if m.TabSwitches >= 3 {
		studentSteps = append(studentSteps, "Bật chế độ toàn màn hình hoặc đóng các tab không liên quan trước khi bấm phát bài giảng.")
	}
	if !m.LessonCompleted {
		studentSteps = append(studentSteps, "Hoàn thành nốt phần còn lại của video và làm bài tập củng cố.")
	}
	if len(studentSteps) == 0 {
		studentSteps = append(studentSteps, "Chuyển sang bài học tiếp theo hoặc làm bộ câu hỏi luyện tập AI để ghi nhớ lâu hơn.")
	}

	keyMoments := []dto.SessionKeyMomentDTO{}
	for _, h := range m.RewindHotspots {
		from, to := h.FromSeconds, h.ToSeconds
		keyMoments = append(keyMoments, dto.SessionKeyMomentDTO{
			TimestampLabel: h.Label,
			FromSeconds:    &from,
			ToSeconds:      &to,
			Kind:           "struggle",
			Description:    fmt.Sprintf("Tua lại %d lần ở đoạn này — cần ôn kỹ lại kiến thức trọng tâm.", h.RewindCount),
		})
	}
	if m.TabSwitches >= 3 {
		keyMoments = append(keyMoments, dto.SessionKeyMomentDTO{
			TimestampLabel: "Trong phiên",
			Kind:           "distraction",
			Description:    fmt.Sprintf("Rời khỏi tab/cửa sổ bài học %d lần.", m.TabSwitches),
		})
	}
	if eng >= 80 && focus >= 80 {
		keyMoments = append(keyMoments, dto.SessionKeyMomentDTO{
			TimestampLabel: "Toàn phiên",
			Kind:           "strength",
			Description:    fmt.Sprintf("Giữ nhịp tập trung tốt (%d/100) suốt %s học tích cực.", focus, timeText),
		})
	}

	topicMastery := noComprehensionEvidenceText
	if m.StudyAssistAnswered > 0 && comp != nil {
		topicMastery = fmt.Sprintf("Đạt %d%% điểm nắm bài qua %d câu hỏi ôn tập AI (%d câu đúng, %d câu quá giờ).", *comp, m.StudyAssistAnswered, m.StudyAssistCorrect, m.StudyAssistTimedOut)
	} else if len(m.RewindHotspots) > 0 {
		topicMastery = fmt.Sprintf("%s Con dừng/tua lại nhiều ở đoạn %s — nên ôn lại phần này.", noComprehensionEvidenceText, m.RewindHotspots[0].Label)
	}

	return dto.SessionAIAnalysisDTO{
		Headline:          headline,
		Summary:           summary,
		Strengths:         strengths,
		AreasToImprove:    areas,
		ParentActionItems: parentActions,
		StudentNextSteps:  studentSteps,
		TopicMastery:      topicMastery,
		KeyMoments:        keyMoments,
	}
}

func computeLiveEvaluation(in liveEvalInput) computedSessionEvaluation {
	sessionDur := in.SessionDurationSec
	if sessionDur <= 0 {
		sessionDur = in.PresenceSeconds
	}
	if sessionDur <= 0 {
		sessionDur = 60
	}
	presenceSec := in.PresenceSeconds
	if presenceSec < 0 {
		presenceSec = 0
	}
	if presenceSec > sessionDur {
		presenceSec = sessionDur
	}

	presenceRatio := round1(math.Min(100, float64(presenceSec)/float64(sessionDur)*100))

	// Focus label cho buổi học trực tuyến
	liveLabel := LiveLabelPresentFull
	switch {
	case presenceRatio < 35:
		liveLabel = LiveLabelBriefVisit
	case in.JoinedLateMinutes >= 10:
		liveLabel = LiveLabelJoinedLate
	case in.LeftEarlyMinutes >= 10:
		liveLabel = LiveLabelLeftEarly
	}

	// 1. Focus score (tập trung trong phòng live: ưu tiên study-assist on_tab_percentage kết hợp tỷ lệ hiện diện)
	var focusVal int
	if in.StudyReport != nil && in.StudyReport.OnTabPercentage != nil {
		focusVal = clampScore(float64(*in.StudyReport.OnTabPercentage)*0.65 + presenceRatio*0.35)
	} else {
		focusVal = clampScore(presenceRatio*0.85 + math.Min(15, float64(in.ChatMessagesCount)*5))
	}

	// 2. Engagement score (chủ động tương tác: chat thảo luận + trả lời pop-quiz + hiện diện)
	chatBonus := math.Min(30, float64(in.ChatMessagesCount)*8) // >= 4 tin nhắn chất lượng đạt trần
	engBase := presenceRatio*0.55 + chatBonus + 15
	if in.StudyReport != nil && in.StudyReport.ResponseScore != nil {
		engBase = presenceRatio*0.35 + float64(*in.StudyReport.ResponseScore)*0.40 + chatBonus*0.85
	}
	engVal := clampScore(engBase)

	// 3. Comprehension score (nếu có live AI quiz thì lấy trực tiếp; không thì nil để trọng số chia lại công bằng)
	var compScore *int
	if in.StudyReport != nil && in.StudyReport.ComprehensionScore != nil {
		c := *in.StudyReport.ComprehensionScore
		compScore = &c
	}

	// 4. Discipline score (đúng giờ + tham dự trọn vẹn buổi học)
	latePenalty := math.Min(40, float64(in.JoinedLateMinutes)*2.5)
	earlyPenalty := math.Min(40, float64(in.LeftEarlyMinutes)*2.5)
	discVal := clampScore(math.Max(0, 100-latePenalty-earlyPenalty)*0.6 + presenceRatio*0.4)

	overall := weightedOverallScore([]struct {
		score  *int
		weight float64
	}{
		{intPtr(focusVal), 0.30},
		{intPtr(engVal), 0.25},
		{compScore, 0.25},
		{intPtr(discVal), 0.20},
	})

	band := classifyPerformanceBand(overall)
	risk := classifySessionRisk(overall, &liveLabel, presenceRatio < 40)
	delta := computeScoreDelta(overall, in.RecentAvgScore)

	activeRatio := presenceRatio
	if in.StudyReport != nil && in.StudyReport.OnTabPercentage != nil {
		activeRatio = float64(*in.StudyReport.OnTabPercentage)
	}

	metrics := dto.SessionEvaluationMetricsDTO{
		ActiveRatioPct:     activeRatio,
		JoinedLateMinutes:  in.JoinedLateMinutes,
		LeftEarlyMinutes:   in.LeftEarlyMinutes,
		PresenceRatioPct:   &presenceRatio,
		ChatMessagesCount:  in.ChatMessagesCount,
		AttendanceStatus:   in.AttendanceStatus,
		TeacherName:        in.TeacherName,
		StudyAssistSummary: in.StudySummary,
	}
	if in.StudyReport != nil {
		metrics.StudyAssistAnswered = in.StudyReport.Answered
		metrics.StudyAssistCorrect = in.StudyReport.Correct
		metrics.StudyAssistTimedOut = in.StudyReport.TimedOut
		metrics.StudyAssistComprehension = in.StudyReport.ComprehensionScore
		metrics.StudyAssistResponse = in.StudyReport.ResponseScore
		metrics.StudyAssistOnTabPct = in.StudyReport.OnTabPercentage
	}

	metrics.ComprehensionEvidence = comprehensionEvidence(compScore)
	timeline := buildLiveTimelineSlices(in, presenceRatio)
	fallback := buildLiveFallbackAnalysis(in, metrics, overall, focusVal, engVal, compScore, discVal, band, liveLabel, delta, presenceSec)

	return computedSessionEvaluation{
		DurationSeconds:    sessionDur,
		ActiveSeconds:      presenceSec,
		OverallScore:       overall,
		FocusScore:         intPtr(focusVal),
		EngagementScore:    intPtr(engVal),
		ComprehensionScore: compScore,
		DisciplineScore:    intPtr(discVal),
		PerformanceBand:    band,
		RiskLevel:          risk,
		FocusLabel:         &liveLabel,
		ScoreDelta:         delta,
		Metrics:            metrics,
		Timeline:           timeline,
		FallbackAnalysis:   fallback,
	}
}

func buildLiveTimelineSlices(in liveEvalInput, presenceRatio float64) []dto.SessionTimelineSegmentDTO {
	if in.StudyReport != nil && len(in.StudyReport.Timeline) > 0 {
		keys := make([]int, 0, len(in.StudyReport.Timeline))
		for k := range in.StudyReport.Timeline {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		// Gộp về tối đa 6 đoạn để biểu đồ gọn đẹp
		groupSize := int(math.Max(1, math.Ceil(float64(len(keys))/6.0)))
		out := []dto.SessionTimelineSegmentDTO{}
		for i := 0; i < len(keys); i += groupSize {
			endIdx := i + groupSize
			if endIdx > len(keys) {
				endIdx = len(keys)
			}
			var sec, onTab float64
			var pauses int
			for _, k := range keys[i:endIdx] {
				b := in.StudyReport.Timeline[k]
				sec += b.Seconds
				onTab += b.OnTab
				pauses += b.Pauses
			}
			pct := 0.0
			if sec > 0 {
				pct = round1(math.Min(100, onTab/sec*100))
			}
			startSec := keys[i]
			endSec := keys[endIdx-1] + 30
			note := "Theo dõi lớp ổn định"
			if pct < 55 {
				note = "Thường rời màn hình lớp học"
			}
			out = append(out, dto.SessionTimelineSegmentDTO{
				Label:         fmt.Sprintf("%s–%s", clockLabel(float64(startSec)), clockLabel(float64(endSec))),
				OffsetSeconds: startSec,
				EngagementPct: pct,
				EventsCount:   pauses,
				Note:          note,
			})
		}
		return out
	}

	// Không có study-assist timeline -> dựng 4 chặng theo mốc vào/ra của buổi học
	dur := in.SessionDurationSec
	if dur <= 0 {
		dur = 60
	}
	step := dur / 4
	if step <= 0 {
		step = dur
	}
	out := make([]dto.SessionTimelineSegmentDTO, 0, 4)
	lateSec := in.JoinedLateMinutes * 60
	earlyCutoff := dur - in.LeftEarlyMinutes*60
	for i := 0; i < 4; i++ {
		s := i * step
		e := s + step
		if i == 3 || e > dur {
			e = dur
		}
		ovStart := s
		if lateSec > ovStart {
			ovStart = lateSec
		}
		ovEnd := e
		if earlyCutoff < ovEnd {
			ovEnd = earlyCutoff
		}
		pct := 0.0
		if e > s && ovEnd > ovStart {
			pct = round1(float64(ovEnd-ovStart) / float64(e-s) * 100)
		}
		note := "Có mặt trong lớp"
		if pct == 0 && i == 0 && in.JoinedLateMinutes > 0 {
			note = fmt.Sprintf("Vào lớp muộn %d phút", in.JoinedLateMinutes)
		} else if pct == 0 && in.LeftEarlyMinutes > 0 {
			note = fmt.Sprintf("Rời lớp sớm %d phút", in.LeftEarlyMinutes)
		} else if pct < 50 {
			note = "Tham gia gián đoạn"
		}
		out = append(out, dto.SessionTimelineSegmentDTO{
			Label:         fmt.Sprintf("%s–%s", clockLabel(float64(s)), clockLabel(float64(e))),
			OffsetSeconds: s,
			EngagementPct: pct,
			EventsCount:   0,
			Note:          note,
		})
	}
	_ = presenceRatio
	return out
}

func buildLiveFallbackAnalysis(
	in liveEvalInput,
	m dto.SessionEvaluationMetricsDTO,
	overall, focus, eng int,
	comp *int,
	disc int,
	band, liveLabel string,
	delta *float64,
	presenceSec int,
) dto.SessionAIAnalysisDTO {
	name := in.StudentName
	if name == "" {
		name = "Học sinh"
	}
	presMin := int(math.Max(1, math.Round(float64(presenceSec)/60.0)))
	if presenceSec < 60 {
		presMin = 0
	}
	presText := fmt.Sprintf("%d phút", presMin)
	if presMin == 0 {
		presText = fmt.Sprintf("%d giây", presenceSec)
	}
	presPct := 0.0
	if m.PresenceRatioPct != nil {
		presPct = *m.PresenceRatioPct
	}

	var headline string
	switch band {
	case model.PerformanceBandExcellent:
		headline = fmt.Sprintf("%s tham gia buổi học trực tuyến \"%s\" rất tích cực (%d/100).", name, in.SessionTitle, overall)
	case model.PerformanceBandGood:
		headline = fmt.Sprintf("%s theo dõi tốt buổi học trực tuyến \"%s\" (%d/100).", name, in.SessionTitle, overall)
	case model.PerformanceBandAverage:
		headline = fmt.Sprintf("%s tham gia buổi học \"%s\" ở mức khá ổn (%d/100), cần tương tác thêm.", name, in.SessionTitle, overall)
	default:
		headline = fmt.Sprintf("%s cần chú ý hơn trong buổi học trực tuyến \"%s\" (%d/100).", name, in.SessionTitle, overall)
	}

	summary := fmt.Sprintf("Trong buổi học trực tuyến \"%s\" (lớp %s), %s có mặt %s (%.0f%% thời lượng buổi học) và đạt %d/100 điểm hiệu suất.",
		in.SessionTitle, in.ClassName, name, presText, presPct, overall)
	if m.ChatMessagesCount > 0 {
		summary += fmt.Sprintf(" Con đã đóng góp %d tin nhắn trao đổi trong phòng học.", m.ChatMessagesCount)
	}
	if m.StudyAssistAnswered > 0 && comp != nil {
		summary += fmt.Sprintf(" Qua các câu hỏi kiểm tra nhanh trên lớp, con trả lời đúng %d/%d câu (%d%%).", m.StudyAssistCorrect, m.StudyAssistAnswered, *comp)
	}
	if delta != nil {
		if *delta >= 3 {
			summary += fmt.Sprintf(" Hiệu suất tăng +%.1f điểm so với trung bình gần đây.", *delta)
		} else if *delta <= -3 {
			summary += fmt.Sprintf(" Hiệu suất giảm %.1f điểm so với trung bình gần đây.", math.Abs(*delta))
		}
	}

	strengths := []string{}
	if m.JoinedLateMinutes <= 5 && presPct >= 80 {
		strengths = append(strengths, fmt.Sprintf("Vào lớp đúng giờ và tham dự đầy đủ %.0f%% thời lượng buổi học.", presPct))
	}
	if m.ChatMessagesCount >= 2 {
		strengths = append(strengths, fmt.Sprintf("Chủ động tương tác, đặt câu hỏi hoặc phản hồi trong khung chat (%d lượt).", m.ChatMessagesCount))
	}
	if m.StudyAssistOnTabPct != nil && *m.StudyAssistOnTabPct >= 80 {
		strengths = append(strengths, fmt.Sprintf("Giữ màn hình lớp học ổn định suốt %d%% thời gian quan sát.", *m.StudyAssistOnTabPct))
	}
	if comp != nil && *comp >= 75 {
		strengths = append(strengths, fmt.Sprintf("Nắm bắt bài giảng trực tiếp tốt (%d%% điểm kiểm tra nhanh).", *comp))
	}
	if len(strengths) == 0 {
		strengths = append(strengths, fmt.Sprintf("Đã tham gia buổi học trực tuyến \"%s\" cùng giáo viên và lớp.", in.SessionTitle))
	}

	areas := []string{}
	if m.JoinedLateMinutes >= 5 {
		areas = append(areas, fmt.Sprintf("Vào lớp muộn %d phút so với thời điểm bắt đầu buổi học.", m.JoinedLateMinutes))
	}
	if m.LeftEarlyMinutes >= 5 {
		areas = append(areas, fmt.Sprintf("Rời phòng học sớm %d phút trước khi giáo viên kết thúc buổi.", m.LeftEarlyMinutes))
	}
	if m.ChatMessagesCount == 0 {
		areas = append(areas, "Chưa có tương tác trong khung chat của lớp — nên mạnh dạn đặt câu hỏi hoặc trả lời khi giáo viên gọi.")
	}
	if m.StudyAssistOnTabPct != nil && *m.StudyAssistOnTabPct < 70 {
		areas = append(areas, fmt.Sprintf("Tỷ lệ ở lại màn hình lớp học mới đạt %d%%, có dấu hiệu chuyển sang ứng dụng/thẻ khác.", *m.StudyAssistOnTabPct))
	}
	if comp != nil && *comp < 70 {
		areas = append(areas, fmt.Sprintf("Kết quả câu hỏi nhanh trong lớp đạt %d%%, cần xem lại bản ghi buổi học.", *comp))
	}
	if len(areas) == 0 {
		areas = append(areas, "Tiếp tục giữ nhịp tương tác tốt và hoàn thành sớm bài tập về nhà sau buổi học.")
	}

	parentActions := []string{}
	if liveLabel == LiveLabelJoinedLate || liveLabel == LiveLabelBriefVisit {
		parentActions = append(parentActions, "Nhắc con chuẩn bị thiết bị và vào phòng trước giờ học 5–10 phút để không bỏ lỡ phần mở đầu.")
	} else {
		parentActions = append(parentActions, fmt.Sprintf("Ghi nhận và động viên %s vì tinh thần tham gia buổi học trực tuyến \"%s\".", name, in.SessionTitle))
	}
	parentActions = append(parentActions, "Hỏi thăm con về phần nội dung tâm đắc nhất trong buổi học hôm nay và nhắc con kiểm tra bài tập lớp giao.")

	studentSteps := []string{}
	if m.LeftEarlyMinutes >= 5 || presPct < 80 {
		studentSteps = append(studentSteps, "Xem lại bản ghi buổi học để bổ sung phần kiến thức bị lỡ.")
	}
	if m.ChatMessagesCount == 0 {
		studentSteps = append(studentSteps, "Thử đặt ít nhất 1 câu hỏi hoặc trả lời tương tác trong buổi học trực tuyến tới.")
	}
	studentSteps = append(studentSteps, "Ôn lại ghi chú buổi học và hoàn thành bài tập gắn với lớp học đúng hạn.")

	keyMoments := []dto.SessionKeyMomentDTO{}
	if m.JoinedLateMinutes >= 5 {
		keyMoments = append(keyMoments, dto.SessionKeyMomentDTO{
			TimestampLabel: fmt.Sprintf("Phút +%d", m.JoinedLateMinutes),
			Kind:           "distraction",
			Description:    fmt.Sprintf("Vào lớp muộn %d phút sau khi buổi học bắt đầu.", m.JoinedLateMinutes),
		})
	}
	if m.ChatMessagesCount >= 2 {
		keyMoments = append(keyMoments, dto.SessionKeyMomentDTO{
			TimestampLabel: "Trong buổi học",
			Kind:           "strength",
			Description:    fmt.Sprintf("Tích cực trao đổi %d lượt trong khung chat lớp học.", m.ChatMessagesCount),
		})
	}
	if m.LeftEarlyMinutes >= 5 {
		keyMoments = append(keyMoments, dto.SessionKeyMomentDTO{
			TimestampLabel: "Cuối buổi",
			Kind:           "struggle",
			Description:    fmt.Sprintf("Rời phòng sớm %d phút trước khi kết thúc.", m.LeftEarlyMinutes),
		})
	}

	topicMastery := fmt.Sprintf("Tham dự %.0f%% buổi học trực tuyến.", presPct)
	if len(in.StudySummary) > 0 {
		topicMastery = fmt.Sprintf("Nội dung chính buổi học: %s.", in.StudySummary[0])
	}
	if m.StudyAssistAnswered > 0 && comp != nil {
		topicMastery += fmt.Sprintf(" Đạt %d%% điểm câu hỏi kiểm tra nhanh (%d/%d câu đúng).", *comp, m.StudyAssistCorrect, m.StudyAssistAnswered)
	} else {
		topicMastery += " " + noComprehensionEvidenceText
	}

	_ = focus
	_ = eng
	_ = disc

	return dto.SessionAIAnalysisDTO{
		Headline:          headline,
		Summary:           summary,
		Strengths:         strengths,
		AreasToImprove:    areas,
		ParentActionItems: parentActions,
		StudentNextSteps:  studentSteps,
		TopicMastery:      topicMastery,
		KeyMoments:        keyMoments,
	}
}
