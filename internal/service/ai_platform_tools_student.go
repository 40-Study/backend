package service

import (
	"context"
	"sort"
	"time"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

const aiToolDateLayout = "2006-01-02"

// aiTimetableView tách thời khoá biểu thành buổi cụ thể (có ngày) và lịch lặp hằng tuần, chỉ giữ trường cần cho hội thoại.
func aiTimetableView(tt *dto.TimetableResponseDTO) (sessions, weekly []map[string]interface{}) {
	sessions, weekly = []map[string]interface{}{}, []map[string]interface{}{}
	if tt == nil {
		return
	}
	entries := append([]dto.TimetableEntryDTO(nil), tt.Entries...)
	sort.SliceStable(entries, func(i, j int) bool {
		di, dj := aiStrPtr(entries[i].Date), aiStrPtr(entries[j].Date)
		if di != dj {
			return di < dj
		}
		return entries[i].StartTime < entries[j].StartTime
	})
	for _, e := range entries {
		row := map[string]interface{}{"class_id": e.ClassID, "class_name": e.ClassName, "start_time": e.StartTime, "end_time": e.EndTime}
		if name := aiStrPtr(e.CourseName); name != "" {
			row["course_name"] = name
		}
		if e.TeacherName != "" {
			row["teacher_name"] = e.TeacherName
		}
		if e.Date == nil {
			row["day_of_week"], row["weekday"] = e.DayOfWeek, aiWeekdayVN(e.DayOfWeek) // 0 = Chủ nhật
			weekly = append(weekly, row)
			continue
		}
		row["date"], row["status"] = *e.Date, e.Status
		aiAddWeekday(row, *e.Date)
		if e.SubstituteTeacherID != nil {
			row["substitute_teacher_id"] = *e.SubstituteTeacherID
		}
		if e.SessionID != nil {
			row["session_id"] = *e.SessionID
		}
		if topic := aiStrPtr(e.Topic); topic != "" {
			row["topic"] = aiClip(topic, 200)
		}
		if e.TeacherRole != "" {
			row["teacher_role"] = e.TeacherRole
		}
		if e.StudentCount != nil {
			row["student_count"] = *e.StudentCount
		}
		sessions = append(sessions, row)
	}
	return
}

func (s *AIPlatformToolService) timetable(ctx context.Context, actor AIActor, from, to time.Time) (*dto.TimetableResponseDTO, error) {
	if s.d.Schedule == nil {
		return nil, errAIToolDependency
	}
	role := "STUDENT"
	if actor.Role == "TEACHER" {
		role = "TEACHER"
	}
	return s.d.Schedule.GetMyTimetableWithSessions(ctx, actor.UserID, role, from, to, dto.TimetableOrgFilter{})
}

// toolMySchedule: lịch của CHÍNH người gọi (học viên: lớp đang học; giảng viên: lớp đang dạy + buổi dạy thay).
func (s *AIPlatformToolService) toolMySchedule(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	ahead, back := args.intIn("days_ahead", 7, 1, 31), args.intIn("days_back", 0, 0, 14)
	today := s.today()
	from, to := today.AddDate(0, 0, -back), today.AddDate(0, 0, ahead)
	tt, err := s.timetable(ctx, actor, from, to)
	if err != nil {
		return nil, err
	}
	sessions, weekly := aiTimetableView(tt)
	s.nameSubstituteTeachers(ctx, sessions)
	return map[string]interface{}{
		"today": today.Format(aiToolDateLayout), "today_weekday": aiWeekdayVN(int(today.Weekday())), "from": from.Format(aiToolDateLayout), "to": to.Format(aiToolDateLayout),
		"sessions": sessions, "weekly_schedule": weekly, "live_sessions": s.myLiveSessions(ctx, actor, tt, from, to.AddDate(0, 0, 1)),
	}, nil
}

// aiEvaluationRows rút gọn phiếu đánh giá buổi học trong `days` ngày gần nhất (mới nhất trước).
// hideScores (phụ huynh thiếu can_view_grades): bỏ MỌI con số chấm điểm và xếp loại, không chỉ điểm hiểu bài.
// hideLive (phụ huynh thiếu can_view_attendance): bỏ hẳn các buổi học trực tuyến, vì một dòng buổi trực tuyến kèm
// thời lượng chính là thông tin con có mặt ở buổi đó.
func aiEvaluationRows(list *dto.SessionEvaluationListResponseDTO, since time.Time, hideScores, hideLive bool) []map[string]interface{} {
	rows := []map[string]interface{}{}
	if list == nil {
		return rows
	}
	for _, it := range list.Items {
		if it.SessionEndedAt.Before(since) || (hideLive && it.SourceType == "live") {
			continue
		}
		hidden := hideScores || it.GradesHidden
		row := map[string]interface{}{
			"title": it.SessionTitle, "context": it.ContextTitle, "kind": it.SourceType,
			"ended_at":         it.SessionEndedAt.In(vnZone).Format("2006-01-02 15:04"),
			"weekday":          aiWeekdayVN(int(it.SessionEndedAt.In(vnZone).Weekday())),
			"duration_minutes": it.DurationSeconds / 60, "active_minutes": it.ActiveSeconds / 60,
			"headline": aiClip(it.Headline, 200), "summary": aiClip(it.Summary, 500),
		}
		row["evaluation_id"] = it.ID // id phiếu: thẻ add_evaluation_note của phụ huynh nhận đúng id này
		if !hidden {
			row["overall_score"], row["performance_band"], row["risk_level"] = it.OverallScore, it.PerformanceBand, it.RiskLevel
			for key, score := range map[string]*int{"focus_score": it.FocusScore, "engagement_score": it.EngagementScore, "comprehension_score": it.ComprehensionScore} {
				if score != nil {
					row[key] = *score
				}
			}
		}
		if it.LessonID != nil {
			row["lesson_id"] = *it.LessonID
		}
		if it.CourseID != nil {
			row["course_id"] = *it.CourseID
		}
		if it.ClassID != nil {
			row["class_id"] = *it.ClassID
		}
		rows = append(rows, row)
	}
	return rows
}

var aiEvaluationFilter = repository.SessionEvaluationFilter{Page: 1, PageSize: 30}

// toolMyRecentLearning: các buổi học viên vừa học (video, buổi trực tuyến) kèm đánh giá, và buổi lớp đã diễn ra.
func (s *AIPlatformToolService) toolMyRecentLearning(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.d.Evaluations == nil {
		return nil, errAIToolDependency
	}
	days := args.intIn("days", 7, 1, 30)
	today := s.today()
	since := today.AddDate(0, 0, -days)
	list, err := s.d.Evaluations.ListForStudent(ctx, actor.UserID, aiEvaluationFilter)
	if err != nil {
		return nil, err
	}
	out := map[string]interface{}{"days": days, "since": since.Format(aiToolDateLayout), "study_sessions": aiEvaluationRows(list, since, false, false)}
	if s.d.Schedule != nil {
		if tt, err := s.timetable(ctx, actor, since, today); err == nil {
			sessions, _ := aiTimetableView(tt)
			s.nameSubstituteTeachers(ctx, sessions)
			s.markClassSessions(ctx, actor.UserID, sessions, actor.Role != "TEACHER")
			out["class_sessions"] = sessions
		}
	}
	return out, nil
}

// toolMyAssignments: bài tập của học viên theo trạng thái nộp. Không có đề chi tiết, mã mẫu hay test.
func (s *AIPlatformToolService) toolMyAssignments(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.d.Assignment == nil {
		return nil, errAIToolDependency
	}
	want := args.str("status")
	switch want {
	case "":
		want = "pending"
	case "pending", "submitted", "graded", "all":
	default:
		return nil, aiToolErr(AIToolInvalidArgs, "Trạng thái phải là pending, submitted, graded hoặc all.")
	}
	list, err := s.d.Assignment.GetMine(ctx, actor.UserID, 1, 100)
	if err != nil {
		return nil, err
	}
	now := s.now()
	items := []map[string]interface{}{}
	counts := map[string]int{"pending": 0, "submitted": 0, "graded": 0}
	for _, a := range list.Data {
		status := "pending"
		if a.MySubmission != nil {
			status = "submitted"
			if a.MySubmission.Status == "graded" {
				status = "graded"
			}
		}
		counts[status]++
		row := map[string]interface{}{"assignment_id": a.ID, "title": a.Title, "type": a.Type, "difficulty": a.Difficulty, "status": status}
		if name := aiStrPtr(a.ClassName); name != "" {
			row["class_name"] = name
		}
		if name := aiStrPtr(a.CourseName); name != "" {
			row["course_name"] = name
		}
		if due := aiStrPtr(a.EndTime); due != "" {
			row["due"] = due
			if t, err := time.Parse(time.RFC3339, due); err == nil && status == "pending" && t.Before(now) {
				row["overdue"] = true
			}
		}
		if sub := a.MySubmission; sub != nil {
			row["submitted_at"] = sub.SubmittedAt
			if sub.Score != nil && sub.MaxScore != nil {
				row["score"], row["max_score"] = *sub.Score, *sub.MaxScore
			}
		}
		items = append(items, row)
	}
	out := map[string]interface{}{"status": want, "counts": counts, "total": list.Total}
	aiAssignmentsByStatus(out, items, want, aiAssignmentStatusLabels)
	return out, nil
}

var aiAssignmentStatusLabels = map[string]string{"pending": "chưa nộp", "submitted": "đã nộp, chưa có điểm", "graded": "đã có điểm"}

// aiAssignmentStatusLabelsScoresHidden: nhãn cho phụ huynh không có quyền xem điểm. Bài đã nộp có thể đã được chấm,
// nên không được nói "chưa có điểm" / "đang chờ chấm": chỉ nói điểm đang được ẩn.
var aiAssignmentStatusLabelsScoresHidden = map[string]string{
	"pending": "chưa nộp", "submitted": "đã nộp (điểm số và kết quả chấm đang được ẩn với phụ huynh)",
}

// aiAssignmentsByStatus đặt các bài đúng trạng thái đang lọc vào "assignments" (đủ chi tiết) và các bài CÒN LẠI vào
// "other_assignments" (rút gọn), để một bài đã nộp thử mà chưa xong không biến mất khỏi câu trả lời khi lọc "pending".
func aiAssignmentsByStatus(out map[string]interface{}, rows []map[string]interface{}, want string, labels map[string]string) {
	matching, others := []map[string]interface{}{}, []map[string]interface{}{}
	for _, row := range rows {
		status, _ := row["status"].(string)
		row["status_label"] = labels[status]
		if want == "all" || want == status {
			matching = append(matching, row)
			continue
		}
		brief := map[string]interface{}{}
		for _, key := range []string{"assignment_id", "title", "status", "status_label", "class_name", "due", "overdue"} {
			if v, ok := row[key]; ok {
				brief[key] = v
			}
		}
		others = append(others, brief)
	}
	out["assignments"] = aiCapRows(matching, 30)
	if len(others) > 0 {
		out["other_assignments"] = aiCapRows(others, 20)
		out["ghi_chu"] = "Danh sách chính chỉ gồm bài " + labels[want] + "; các bài ở trạng thái khác được liệt kê riêng."
	}
}

// aiGradeRow: một dòng điểm gọn; phần trăm tính sẵn để model không tự chia.
func aiGradeRow(className, title, gradeType string, score, max, weight float64, gradedBy string, at time.Time) map[string]interface{} {
	row := map[string]interface{}{"class_name": className, "title": title, "grade_type": gradeType, "score": score, "max_score": max,
		"weight": weight, "graded_at": at.In(vnZone).Format(aiToolDateLayout)}
	if max > 0 {
		row["percentage"] = float64(int(score/max*1000+0.5)) / 10
	}
	if gradedBy != "" {
		row["graded_by_name"] = gradedBy
	}
	return row
}

// toolMyGrades: điểm của chính học viên, kèm trung bình phần trăm theo lớp.
func (s *AIPlatformToolService) toolMyGrades(ctx context.Context, actor AIActor, _ aiToolArgs) (interface{}, error) {
	if s.d.Grade == nil {
		return nil, errAIToolDependency
	}
	grades, err := s.d.Grade.GetMyGrades(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]interface{}, 0, len(grades))
	for _, g := range grades {
		score, _ := g.Score.Float64()
		max, _ := g.MaxScore.Float64()
		weight, _ := g.Weight.Float64()
		row := aiGradeRow(g.ClassName, g.Title, g.GradeType, score, max, weight, g.GradedByName, g.GradedAt)
		row["class_id"] = g.ClassID
		if fb := aiStrPtr(g.Feedback); fb != "" {
			row["feedback"] = aiClip(fb, 300)
		}
		rows = append(rows, row)
	}
	return map[string]interface{}{"grades": aiCapRows(rows, 60), "class_averages": aiClassAverages(rows), "total": len(rows)}, nil
}

func aiCapRows(rows []map[string]interface{}, max int) []map[string]interface{} {
	if len(rows) > max {
		return rows[:max]
	}
	return rows
}

// aiClassAverages: trung bình phần trăm (không trọng số) của các dòng điểm theo từng lớp.
func aiClassAverages(rows []map[string]interface{}) []map[string]interface{} {
	type agg struct {
		sum float64
		n   int
	}
	byClass, order := map[string]*agg{}, []string{}
	for _, r := range rows {
		pct, ok := r["percentage"].(float64)
		if !ok {
			continue
		}
		name, _ := r["class_name"].(string)
		if byClass[name] == nil {
			byClass[name] = &agg{}
			order = append(order, name)
		}
		byClass[name].sum += pct
		byClass[name].n++
	}
	out := make([]map[string]interface{}, 0, len(order))
	for _, name := range order {
		a := byClass[name]
		out = append(out, map[string]interface{}{"class_name": name, "average_percentage": float64(int(a.sum/float64(a.n)*10+0.5)) / 10, "graded_items": a.n})
	}
	return out
}
