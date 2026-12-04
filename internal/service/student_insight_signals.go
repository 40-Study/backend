package service

import (
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Luật của từng tín hiệu cảnh báo (hàm thuần, test không cần DB). Mỗi tín hiệu cho ra:
//   - active: điều kiện cảnh báo đang đúng;
//   - recovered: điều kiện TỰ ĐÓNG đang đúng ("đạt lại cùng tín hiệu");
//   - key: occurrence_key — định danh lần xuất hiện, để cảnh báo đã bỏ qua không bị tạo lại cho cùng lần đó.
//
// | tín hiệu            | cảnh báo khi                                   | tự đóng khi                                  | occurrence_key                         |
// |---------------------|------------------------------------------------|----------------------------------------------|----------------------------------------|
// | absent_streak       | N buổi điểm danh gần nhất liên tiếp là vắng    | N buổi gần nhất đều có mặt/đi muộn           | ngày buổi vắng ĐẦU của chuỗi vắng hiện tại |
// | missed_assignments  | N bài hết hạn gần nhất liên tiếp không nộp     | N bài hết hạn gần nhất đều đã nộp            | id bài bỏ lỡ ĐẦU của chuỗi hiện tại     |
// | score_drop          | TB W bài chấm gần nhất giảm >= P% so với W bài trước | TB W bài gần nhất >= TB "trước" lúc phát hiện | id bài mới nhất trong W bài lúc phát hiện (theo đợt) |
// | inactive            | nghỉ học >= D ngày                              | học lại 2 ngày liên tiếp (chuỗi >= 2)         | ngày học gần nhất trước đợt nghỉ        |
// | ai_needs_attention  | đánh giá AI gần nhất có band needs_attention    | đánh giá AI gần nhất không còn needs_attention | id bản đánh giá                        |
// | no_parent           | không có liên kết phụ huynh active              | có liên kết phụ huynh active                  | ngày phát hiện (theo đợt)              |
//
// Buổi "có phép" (excused) bỏ qua: không tính là vắng, cũng không phá chuỗi vắng. Tín hiệu "theo đợt" (score_drop,
// no_parent) không có mốc tự nhiên trong dữ liệu, nên cảnh báo đã bị bỏ qua còn chặn tới khi điều kiện tự đóng được đáp
// ứng một lần (cleared_at), sau đó lần xuất hiện mới được tạo cảnh báo mới.

const (
	// inactiveRecoverStreak: học lại bao nhiêu ngày liên tiếp thì cảnh báo không học tự đóng (đã chốt: 2 ngày).
	inactiveRecoverStreak = 2
	// signalHistoryLimit: số dòng gần nhất mỗi học viên đọc cho absent/missed (ngưỡng tối đa 20, đủ để tìm đầu chuỗi).
	signalHistoryLimit = 60
)

// episodeSignals: tín hiệu theo đợt (xem chú thích đầu file).
var episodeSignals = map[string]bool{model.StudentAlertSignalScoreDrop: true, model.StudentAlertSignalNoParent: true}

// signalEval: kết quả một tín hiệu cho một học viên trong một lớp.
type signalEval struct {
	signal    string
	enabled   bool
	active    bool
	recovered bool
	// recoveredFor (tuỳ chọn): điều kiện tự đóng phụ thuộc metadata của chính dòng cảnh báo (score_drop so với mốc lúc
	// phát hiện). Khác nil thì dùng thay cho recovered.
	recoveredFor func(meta json.RawMessage) bool
	key          string
	reason       string
	meta         map[string]any
}

func (e signalEval) isRecovered(meta json.RawMessage) bool {
	if e.recoveredFor != nil {
		return e.recoveredFor(meta)
	}
	return e.recovered
}

func viDate(day string) string {
	t, err := time.Parse(streakDateLayout, day)
	if err != nil {
		return day
	}
	return t.Format("02/01/2006")
}

// ----- absent_streak -----

type attendanceSignalRow struct {
	SessionID uuid.UUID
	Date      string // YYYY-MM-DD
	Status    string
}

// evalAbsentStreak: rows giảm dần theo ngày/giờ buổi (chỉ buổi đã điểm danh, chưa huỷ).
func evalAbsentStreak(rows []attendanceSignalRow, n int, enabled bool) signalEval {
	e := signalEval{signal: model.StudentAlertSignalAbsentStreak, enabled: enabled}
	counted := make([]attendanceSignalRow, 0, len(rows))
	for _, r := range rows {
		if r.Status != string(model.AttendanceExcused) {
			counted = append(counted, r)
		}
	}
	run := 0
	for run < len(counted) && counted[run].Status == string(model.AttendanceAbsent) {
		run++
	}
	if run >= n && n > 0 {
		first, last := counted[run-1], counted[0]
		e.active = true
		e.key = "absent:" + first.Date + ":" + first.SessionID.String()
		e.reason = fmt.Sprintf("Vắng %d buổi liên tiếp (gần nhất ngày %s).", run, viDate(last.Date))
		e.meta = map[string]any{"consecutive_absences": run, "threshold": n, "first_absent_date": first.Date,
			"last_absent_date": last.Date, "last_session_id": last.SessionID}
	}
	if n > 0 && len(counted) >= n {
		ok := true
		for _, r := range counted[:n] {
			if r.Status != string(model.AttendancePresent) && r.Status != string(model.AttendanceLate) {
				ok = false
				break
			}
		}
		e.recovered = ok
	}
	return e
}

// ----- missed_assignments -----

type assignmentSignalRow struct {
	AssignmentID uuid.UUID
	Title        string
	Deadline     time.Time
	Submitted    bool
}

// evalMissedAssignments: rows = bài đã hết hạn (hạn sau ngày vào lớp), giảm dần theo hạn nộp.
func evalMissedAssignments(rows []assignmentSignalRow, n int, enabled bool) signalEval {
	e := signalEval{signal: model.StudentAlertSignalMissedAssignments, enabled: enabled}
	run := 0
	for run < len(rows) && !rows[run].Submitted {
		run++
	}
	if run >= n && n > 0 {
		first, last := rows[run-1], rows[0]
		e.active = true
		e.key = "missed:" + first.AssignmentID.String()
		e.reason = fmt.Sprintf("Không nộp %d bài tập liên tiếp (gần nhất: \"%s\").", run, last.Title)
		e.meta = map[string]any{"consecutive_missed": run, "threshold": n, "first_missed_assignment_id": first.AssignmentID,
			"last_missed_assignment_id": last.AssignmentID, "last_missed_title": last.Title, "last_deadline": last.Deadline}
	}
	if n > 0 && len(rows) >= n {
		ok := true
		for _, r := range rows[:n] {
			if !r.Submitted {
				ok = false
				break
			}
		}
		e.recovered = ok
	}
	return e
}

// ----- score_drop -----

// Nguồn điểm: điểm BÀI TẬP (submissions.score) — đặc tả của chủ sản phẩm nói về "bài". Mọi loại bài (live_coding,
// homework, project; code chấm test hoặc trắc nghiệm) đều lưu score cùng thang 0-100 (passed*100/total hoặc
// correct*100/total, trừ phạt nộp muộn), nên không cần quy đổi. Cột điểm nhập tay của sổ điểm (grades) KHÔNG dùng.
type scoreSignalRow struct {
	AssignmentID uuid.UUID
	Title        string
	Score        float64 // 0-100: điểm cao nhất của học viên ở bài đó
}

func avgScores(rows []scoreSignalRow) float64 {
	sum := 0.0
	for _, r := range rows {
		sum += r.Score
	}
	return sum / float64(len(rows))
}

// evalScoreDrop: rows = bài đã chấm, giảm dần theo hạn nộp. "W bài gần nhất" = rows[0:W], "W bài trước đó" = rows[W:2W].
// Mức giảm tính TƯƠNG ĐỐI: (TB trước − TB gần nhất) / TB trước × 100 >= P. Cần đủ 2W bài đã chấm và TB trước > 0.
func evalScoreDrop(rows []scoreSignalRow, w, p int, enabled bool) signalEval {
	e := signalEval{signal: model.StudentAlertSignalScoreDrop, enabled: enabled}
	if w <= 0 || len(rows) < w {
		e.recoveredFor = func(json.RawMessage) bool { return false }
		return e
	}
	recent := avgScores(rows[:w])
	e.recoveredFor = func(meta json.RawMessage) bool {
		var m struct {
			PreviousAvg *float64 `json:"previous_avg"`
		}
		if json.Unmarshal(meta, &m) != nil || m.PreviousAvg == nil {
			return false
		}
		return recent >= *m.PreviousAvg
	}
	if len(rows) < 2*w {
		return e
	}
	prev := avgScores(rows[w : 2*w])
	if prev <= 0 {
		return e
	}
	drop := (prev - recent) / prev * 100
	if drop+1e-9 >= float64(p) {
		e.active = true
		e.key = "drop:" + rows[0].AssignmentID.String()
		e.reason = fmt.Sprintf("Điểm trung bình %d bài gần nhất (%.1f) giảm %.0f%% so với %d bài trước đó (%.1f).",
			w, round1(recent), math.Round(drop), w, round1(prev))
		e.meta = map[string]any{"window": w, "threshold_percent": p, "recent_avg": round1(recent), "previous_avg": round1(prev),
			"drop_percent": round1(drop), "latest_assignment_id": rows[0].AssignmentID, "latest_title": rows[0].Title}
	}
	return e
}

// ----- inactive -----

// evalInactive: lastActive = ngày học hiệu lực (ngày học gần nhất, không sớm hơn ngày vào lớp); streak = chuỗi hiện tại.
func evalInactive(lastActive string, today string, streak int, d int, enabled bool) signalEval {
	e := signalEval{signal: model.StudentAlertSignalInactive, enabled: enabled, recovered: streak >= inactiveRecoverStreak}
	if lastActive == "" || d <= 0 {
		return e
	}
	days := inactiveDaysSince(lastActive, today)
	if days >= d {
		e.active = true
		e.key = "inactive:" + lastActive
		e.reason = fmt.Sprintf("Không học %d ngày (lần học gần nhất ngày %s).", days, viDate(lastActive))
		e.meta = map[string]any{"inactive_days": days, "threshold_days": d, "last_active_date": lastActive}
	}
	return e
}

// ----- ai_needs_attention -----

type evaluationSignalRow struct {
	ID              uuid.UUID
	SessionTitle    string
	OverallScore    int
	PerformanceBand string
	CreatedAt       time.Time
}

func evalAINeedsAttention(latest *evaluationSignalRow, enabled bool) signalEval {
	e := signalEval{signal: model.StudentAlertSignalAINeedsAttention, enabled: enabled}
	if latest == nil {
		e.recovered = true
		return e
	}
	if latest.PerformanceBand == model.PerformanceBandNeedsAttention {
		e.active = true
		e.key = "ai:" + latest.ID.String()
		e.reason = fmt.Sprintf("AI đánh giá \"%s\" ở mức cần chú ý (%d/100).", latest.SessionTitle, latest.OverallScore)
		e.meta = map[string]any{"evaluation_id": latest.ID, "session_title": latest.SessionTitle,
			"overall_score": latest.OverallScore, "evaluated_at": latest.CreatedAt}
		return e
	}
	e.recovered = true
	return e
}

// ----- no_parent -----

func evalNoParent(hasParent bool, today string, enabled bool) signalEval {
	e := signalEval{signal: model.StudentAlertSignalNoParent, enabled: enabled, recovered: hasParent}
	if !hasParent {
		e.active = true
		e.key = "no_parent:" + today
		e.reason = "Chưa liên kết tài khoản phụ huynh."
		e.meta = map[string]any{}
	}
	return e
}

// studentSignalInput: dữ liệu một học viên trong một lớp để tính mọi tín hiệu.
type studentSignalInput struct {
	attendance  []attendanceSignalRow
	assignments []assignmentSignalRow
	scores      []scoreSignalRow
	latestEval  *evaluationSignalRow
	hasParent   bool
	lastActive  string // ngày học hiệu lực
	streak      int
}

// evaluateStudentSignals: mọi tín hiệu của một học viên theo ngưỡng hiệu lực th.
func evaluateStudentSignals(in studentSignalInput, th dto.EffectiveAlertThresholdsDTO, today string) []signalEval {
	return []signalEval{
		evalAbsentStreak(in.attendance, th.AbsentConsecutive, th.AbsentEnabled),
		evalMissedAssignments(in.assignments, th.MissedConsecutive, th.MissedEnabled),
		evalScoreDrop(in.scores, th.ScoreWindow, th.ScoreDropPercent, th.ScoreDropEnabled),
		evalInactive(in.lastActive, today, in.streak, th.InactiveDays, th.InactiveEnabled),
		evalAINeedsAttention(in.latestEval, th.AINeedsAttentionEnabled),
		evalNoParent(in.hasParent, today, th.NoParentEnabled),
	}
}

// alertLevelForCount: mức cảnh báo theo số tín hiệu đang mở (>= 2 high, 1 medium, 0 none).
func alertLevelForCount(open int) string {
	switch {
	case open >= 2:
		return model.StudentAlertLevelHigh
	case open == 1:
		return model.StudentAlertLevelMedium
	default:
		return model.StudentAlertLevelNone
	}
}

// activeUnderStoredThreshold: tín hiệu có còn đúng không nếu dùng ngưỡng lưu trong metadata của cảnh báo (ngưỡng lúc mở /
// lần cập nhật gần nhất). Dùng để phân biệt "ngưỡng đã đổi" với trạng thái lưng chừng tự nhiên (vd vắng 2 buổi rồi có mặt
// 1 buổi: không còn đúng nhưng chưa đạt lại — vẫn giữ mở). Tín hiệu không có ngưỡng số (AI, phụ huynh) luôn false.
func activeUnderStoredThreshold(signal string, in studentSignalInput, th dto.EffectiveAlertThresholdsDTO, today string, meta json.RawMessage) bool {
	var m struct {
		Threshold        *int `json:"threshold"`
		Window           *int `json:"window"`
		ThresholdPercent *int `json:"threshold_percent"`
		ThresholdDays    *int `json:"threshold_days"`
	}
	if json.Unmarshal(meta, &m) != nil {
		return false
	}
	switch signal {
	case model.StudentAlertSignalAbsentStreak:
		return m.Threshold != nil && *m.Threshold != th.AbsentConsecutive && evalAbsentStreak(in.attendance, *m.Threshold, true).active
	case model.StudentAlertSignalMissedAssignments:
		return m.Threshold != nil && *m.Threshold != th.MissedConsecutive && evalMissedAssignments(in.assignments, *m.Threshold, true).active
	case model.StudentAlertSignalScoreDrop:
		if m.Window == nil || m.ThresholdPercent == nil || (*m.Window == th.ScoreWindow && *m.ThresholdPercent == th.ScoreDropPercent) {
			return false
		}
		return evalScoreDrop(in.scores, *m.Window, *m.ThresholdPercent, true).active
	case model.StudentAlertSignalInactive:
		return m.ThresholdDays != nil && *m.ThresholdDays != th.InactiveDays && evalInactive(in.lastActive, today, in.streak, *m.ThresholdDays, true).active
	}
	return false
}
