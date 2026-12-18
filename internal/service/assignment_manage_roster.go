package service

// assignment_manage_roster.go: danh sách học viên của một bài (tab Bài nộp / Chưa nộp) và thống kê một bài. Cả hai dựng từ
// MỘT truy vấn roster (mỗi học viên đang học một dòng, bài nộp mới nhất) nên số liệu hai tab và thống kê luôn khớp nhau.

import (
	"context"
	"math"
	"regexp"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Trạng thái của một học viên với bài (trường state của roster). Thứ tự ưu tiên: chưa nộp > đã chốt > cần chấm tay > máy
// chấm lỗi > đang chấm / kẹt > chờ chốt. Bài không chấm máy (tự luận...) mà giảng viên đã nhập điểm (chưa chốt) là chờ chốt.
const (
	RosterNotSubmitted       = "not_submitted"
	RosterFinalized          = "finalized"
	RosterNeedsManualGrading = "needs_manual_grading"
	RosterJudgeError         = "judge_error"
	RosterStuckPending       = "stuck_pending"
	RosterJudging            = "judging"
	RosterAwaiting           = "awaiting_finalization"
)

var rosterFilters = map[string]func(string) bool{
	"":                       func(string) bool { return true },
	"all":                    func(string) bool { return true },
	"submitted":              func(s string) bool { return s != RosterNotSubmitted },
	RosterNotSubmitted:       func(s string) bool { return s == RosterNotSubmitted },
	RosterAwaiting:           func(s string) bool { return s == RosterAwaiting },
	RosterNeedsManualGrading: func(s string) bool { return s == RosterNeedsManualGrading },
	RosterFinalized:          func(s string) bool { return s == RosterFinalized },
	RosterJudging:            func(s string) bool { return s == RosterJudging },
	"stuck":                  func(s string) bool { return s == RosterStuckPending || s == RosterJudgeError },
}

// rosterState: trạng thái của một dòng roster (cùng định nghĩa với bảng gộp ở AssignmentManageRepository).
func rosterState(r repository.RosterRow, stuckBefore time.Time) string {
	if r.SubmissionID == nil || r.Language == nil || r.Verdict == nil {
		return RosterNotSubmitted
	}
	if r.GradeIsFinal != nil && *r.GradeIsFinal {
		return RosterFinalized
	}
	lang := normalizeSubmissionLanguage(*r.Language)
	code := codeLanguageJudgeable(lang)
	if !code && lang != "json" {
		if hasManualGrade(r) {
			return RosterAwaiting
		}
		return RosterNeedsManualGrading
	}
	switch model.SubmissionVerdict(*r.Verdict) {
	case VerdictJudgeUnavailable:
		return RosterJudgeError
	case model.VerdictPending:
		if code && r.SubmittedAt != nil && r.SubmittedAt.Before(stuckBefore) {
			return RosterStuckPending
		}
		return RosterJudging
	}
	return RosterAwaiting
}

// hasManualGrade: học viên đã có điểm của bài do giảng viên nhập (chưa chốt); điểm 0 tự động của "Cho 0 điểm" không tính.
func hasManualGrade(r repository.RosterRow) bool {
	return r.GradeID != nil && (r.GradeAutoZero == nil || !*r.GradeAutoZero)
}

func canRemindAt(last *time.Time, now time.Time) *time.Time {
	if last == nil {
		return nil
	}
	next := last.Add(model.AssignmentReminderCooldown)
	if !next.After(now) {
		return nil
	}
	u := next.UTC()
	return &u
}

func toRosterRowDTO(r repository.RosterRow, state string, now time.Time) dto.RosterRowDTO {
	row := dto.RosterRowDTO{
		StudentID: r.StudentID, StudentName: personName(r.FullName, r.UserName), UserName: r.UserName, AvatarURL: r.AvatarURL,
		State: state, Attempts: r.Attempts, LastRemindedAt: utcPtr(r.LastRemindedAt), CanRemindAt: canRemindAt(r.LastRemindedAt, now),
	}
	if r.SubmissionID != nil {
		sub := &dto.RosterSubmissionDTO{ID: *r.SubmissionID, Regrading: r.RegradeRequestedAt != nil}
		if r.Language != nil {
			sub.Language = *r.Language
		}
		if r.Verdict != nil {
			sub.Verdict = *r.Verdict
		}
		if r.Score != nil {
			sub.Score = *r.Score
		}
		if r.TestCasesPassed != nil {
			sub.TestCasesPassed = *r.TestCasesPassed
		}
		if r.TotalTestCases != nil {
			sub.TotalTestCases = *r.TotalTestCases
		}
		if r.IsLate != nil {
			sub.IsLate = *r.IsLate
		}
		if r.SubmittedAt != nil {
			sub.SubmittedAt = r.SubmittedAt.UTC()
		}
		row.Submission = sub
	}
	if r.GradeID != nil {
		g := &dto.RosterGradeDTO{ID: *r.GradeID}
		if r.GradeScore != nil {
			g.Score = *r.GradeScore
		}
		if r.GradeMaxScore != nil {
			g.MaxScore = *r.GradeMaxScore
		}
		if r.GradeIsFinal != nil {
			g.IsFinal = *r.GradeIsFinal
		}
		g.AutoZero = r.GradeAutoZero != nil && *r.GradeAutoZero
		row.Grade = g
	}
	if r.ExtensionID != nil && r.ExtensionStatus != nil {
		row.Extension = &dto.RosterExtensionDTO{ID: *r.ExtensionID, Status: *r.ExtensionStatus,
			RequestedUntil: utcPtr(r.RequestedUntil), ApprovedUntil: utcPtr(r.ApprovedUntil), ActiveUntil: utcPtr(r.ActiveUntil)}
	}
	return row
}

// assignmentRef: thông tin bài cho phần đầu của roster/thống kê.
func (s *AssignmentManageService) assignmentRef(ctx context.Context, a *model.Assignment, classID uuid.UUID, now time.Time) dto.TeacherAssignmentRef {
	ref := dto.TeacherAssignmentRef{ID: a.ID, Title: a.Title, Type: a.Type, Kind: assignmentKind(a.Language, a.StarterCode), ClassID: &classID,
		SessionID: a.SessionID, StartTime: utcPtr(a.StartTime), EndTime: utcPtr(a.EndTime), ClosedAt: utcPtr(a.ClosedAt),
		Status: assignmentStatus(a, now)}
	if name, err := s.repo.ClassName(ctx, classID); err == nil && name != "" {
		ref.ClassName = &name
	}
	return ref
}

// assignmentKind: code | multiple_choice | essay (cùng luật với cột kind của bảng gộp): `language` "json" / "text" của bài
// cũ, hoặc loại bài khai trong starter_code JSON (bài tạo ở phòng live / trang Bài tập có `language` rỗng).
func assignmentKind(languages []string, starterCode string) string {
	for _, l := range languages {
		if normalizeSubmissionLanguage(l) == "json" {
			return "multiple_choice"
		}
	}
	if starterTypeMultipleChoiceRE.MatchString(starterCode) {
		return "multiple_choice"
	}
	for _, l := range languages {
		if normalizeSubmissionLanguage(l) == "text" {
			return "essay"
		}
	}
	if starterTypeEssayRE.MatchString(starterCode) {
		return "essay"
	}
	return "code"
}

var (
	starterTypeMultipleChoiceRE = regexp.MustCompile("(?i)" + repository.StarterTypeMultipleChoicePattern)
	starterTypeEssayRE          = regexp.MustCompile("(?i)" + repository.StarterTypeEssayPattern)
)

// assignmentStatus: draft | scheduled | closed | past_due | open (cùng luật với cột status của bảng gộp).
func assignmentStatus(a *model.Assignment, now time.Time) string {
	switch {
	case !a.IsPublished:
		return "draft"
	case a.StartTime != nil && a.StartTime.After(now):
		return "scheduled"
	case a.ClosedAt != nil && !a.ClosedAt.After(now):
		return "closed"
	case a.EndTime != nil && a.EndTime.Before(now):
		return "past_due"
	}
	return "open"
}

// rosterData: roster của bài cùng trạng thái từng dòng.
func (s *AssignmentManageService) rosterData(ctx context.Context, assignmentID, classID uuid.UUID, now time.Time) ([]repository.RosterRow, []string, error) {
	rows, err := s.repo.Roster(ctx, assignmentID, classID)
	if err != nil {
		return nil, nil, err
	}
	stuckBefore := now.Add(-todoStuckPendingAfter)
	states := make([]string, len(rows))
	for i, r := range rows {
		states[i] = rosterState(r, stuckBefore)
	}
	return rows, states, nil
}

// Roster: học viên đang học lớp của bài, lọc theo state (all|submitted|not_submitted|awaiting_finalization|
// needs_manual_grading|finalized|judging|stuck), phân trang.
func (s *AssignmentManageService) Roster(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool, state string, page, pageSize int) (*dto.AssignmentRosterDTO, error) {
	match, ok := rosterFilters[state]
	if !ok {
		return nil, errManageInvalidFilter.WithFields(map[string]any{"value": state})
	}
	a, err := s.authorizeRead(ctx, assignmentID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	classID, err := s.classOf(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	rows, states, err := s.rosterData(ctx, assignmentID, classID, now)
	if err != nil {
		return nil, err
	}
	page, pageSize = normalizeManagePage(page, pageSize)
	counts := map[string]int{"all": len(rows), "submitted": 0, RosterNotSubmitted: 0, RosterAwaiting: 0, RosterNeedsManualGrading: 0,
		RosterFinalized: 0, RosterJudging: 0, "stuck": 0}
	var filtered []dto.RosterRowDTO
	for i, r := range rows {
		st := states[i]
		counts[st]++
		if st != RosterNotSubmitted {
			counts["submitted"]++
		}
		if st == RosterStuckPending || st == RosterJudgeError {
			counts["stuck"]++
		}
		if match(st) {
			filtered = append(filtered, toRosterRowDTO(r, st, now))
		}
	}
	delete(counts, RosterStuckPending)
	delete(counts, RosterJudgeError)
	out := &dto.AssignmentRosterDTO{Assignment: s.assignmentRef(ctx, a, classID, now), Counts: counts, Items: []dto.RosterRowDTO{},
		Total: len(filtered), Page: page, PageSize: pageSize}
	start := (page - 1) * pageSize
	if start < len(filtered) {
		end := min(start+pageSize, len(filtered))
		out.Items = filtered[start:end]
	}
	return out, nil
}

// Ngưỡng cảnh báo chất lượng đề (chỉ khi có đủ mẫu: ít nhất qualityMinSample bài đã chấm).
const (
	qualityMinSample        = 5
	qualityLowAcceptedRate  = 30.0
	qualityTestHotspotRate  = 60.0
	qualityCompileErrorRate = 30.0
)

func pct(n, d int) float64 {
	if d <= 0 {
		return 0
	}
	return math.Round(float64(n)*1000/float64(d)) / 10
}

// Stats: thống kê một bài trên bài nộp mới nhất của học viên đang học: tỉ lệ nộp, tỉ lệ Accepted, phân bố điểm (10
// khoảng), test bị trượt nhiều nhất, danh sách chưa nộp, cảnh báo chất lượng đề.
func (s *AssignmentManageService) Stats(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool) (*dto.AssignmentStatsDTO, error) {
	a, err := s.authorizeRead(ctx, assignmentID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	classID, err := s.classOf(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	rows, states, err := s.rosterData(ctx, assignmentID, classID, now)
	if err != nil {
		return nil, err
	}
	canWrite := s.canWrite(ctx, assignmentID, actorID, isAdmin)
	out := &dto.AssignmentStatsDTO{Assignment: dto.AssignmentStatsRef{TeacherAssignmentRef: s.assignmentRef(ctx, a, classID, now), CanWrite: canWrite},
		StudentCount:     len(rows),
		VerdictBreakdown: map[string]int{}, NotSubmitted: []dto.NotSubmittedStudentDTO{}, MostFailedTests: []dto.FailedTestDTO{},
		QualityWarnings: []dto.QualityWarningDTO{}}
	for i := 0; i < 10; i++ {
		to := i*10 + 9
		if i == 9 {
			to = 100
		}
		out.ScoreDistribution = append(out.ScoreDistribution, dto.ScoreBucketDTO{From: i * 10, To: to})
	}
	scoreSum := 0
	for i, r := range rows {
		st := states[i]
		switch st {
		case RosterNotSubmitted:
			out.NotSubmitted = append(out.NotSubmitted, dto.NotSubmittedStudentDTO{StudentID: r.StudentID, StudentName: personName(r.FullName, r.UserName),
				UserName: r.UserName, AvatarURL: r.AvatarURL, LastRemindedAt: utcPtr(r.LastRemindedAt), CanRemindAt: canRemindAt(r.LastRemindedAt, now)})
			continue
		case RosterAwaiting:
			out.AwaitingFinalization++
		case RosterFinalized:
			out.FinalizedCount++
		}
		out.SubmittedCount++
		verdict := *r.Verdict
		out.VerdictBreakdown[verdict]++
		if r.IsLate != nil && *r.IsLate {
			out.LateCount++
		}
		lang := normalizeSubmissionLanguage(*r.Language)
		auto := codeLanguageJudgeable(lang) || lang == "json"
		if !auto || verdict == string(model.VerdictPending) || verdict == string(VerdictJudgeUnavailable) {
			continue
		}
		out.GradedCount++
		score := 0
		if r.Score != nil {
			score = min(max(*r.Score, 0), 100)
		}
		scoreSum += score
		out.ScoreDistribution[min(score/10, 9)].Count++
		if verdict == string(model.VerdictAccepted) && r.TotalTestCases != nil && *r.TotalTestCases > 0 {
			out.AcceptedCount++
		}
		if verdict == string(model.VerdictCompilationError) {
			out.CompileErrorCount++
		}
	}
	out.SubmitRate = pct(out.SubmittedCount, out.StudentCount)
	out.AcceptedRate = pct(out.AcceptedCount, out.GradedCount)
	if out.GradedCount > 0 {
		avg := math.Round(float64(scoreSum)*10/float64(out.GradedCount)) / 10
		out.AverageScore = &avg
	}
	failed, err := s.repo.FailedTests(ctx, assignmentID, classID, judgeableLanguageNames(), 10)
	if err != nil {
		return nil, err
	}
	for _, f := range failed {
		out.MostFailedTests = append(out.MostFailedTests, dto.FailedTestDTO{Number: f.Number, Hidden: f.Hidden, FailedCount: f.FailedCount,
			RunCount: f.RunCount, FailRate: pct(int(f.FailedCount), int(f.RunCount))})
	}
	out.QualityWarnings = qualityWarnings(out)
	return out, nil
}

// qualityWarnings (ưu tiên 3): tỉ lệ Accepted thấp, một test làm trượt phần lớn học viên, nhiều lỗi biên dịch.
func qualityWarnings(st *dto.AssignmentStatsDTO) []dto.QualityWarningDTO {
	out := []dto.QualityWarningDTO{}
	if st.GradedCount < qualityMinSample || st.Assignment.Kind == "essay" {
		return out
	}
	if st.AcceptedRate < qualityLowAcceptedRate {
		out = append(out, dto.QualityWarningDTO{Code: "LOW_ACCEPTED_RATE", Value: st.AcceptedRate,
			Message: "Tỉ lệ bài đạt toàn bộ test thấp. Hãy kiểm tra lại đề hoặc test."})
	}
	if len(st.MostFailedTests) > 0 {
		top := st.MostFailedTests[0]
		if top.RunCount >= qualityMinSample && top.FailRate >= qualityTestHotspotRate {
			n := top.Number
			out = append(out, dto.QualityWarningDTO{Code: "TEST_HOTSPOT", Value: top.FailRate, Test: &n,
				Message: "Phần lớn học viên trượt cùng một test. Hãy kiểm tra input/expected output của test này."})
		}
	}
	if rate := pct(st.CompileErrorCount, st.GradedCount); st.Assignment.Kind == "code" && rate >= qualityCompileErrorRate {
		out = append(out, dto.QualityWarningDTO{Code: "MANY_COMPILE_ERRORS", Value: rate,
			Message: "Nhiều bài lỗi biên dịch. Có thể starter code hoặc ngôn ngữ cho phép chưa phù hợp."})
	}
	return out
}
