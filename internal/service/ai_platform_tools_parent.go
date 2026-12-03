package service

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// Tool của phụ huynh. child_id do model gửi chỉ là đầu vào: liên kết active và các quyền can_view_* luôn do
// ParentDashboardService / SessionEvaluationService kiểm theo parent = actor.

func aiChildName(u *model.User) string {
	if u == nil {
		return ""
	}
	if name := aiStrPtr(u.FullName); name != "" {
		return name
	}
	return u.UserName
}

func aiChildPermissions(rel *model.ParentStudentRelation) map[string]bool {
	return map[string]bool{"progress": rel.CanViewProgress, "grades": rel.CanViewGrades, "attendance": rel.CanViewAttendance,
		"payments": rel.CanMakePayments}
}

// toolListChildren: các con đang liên kết (active) của phụ huynh, kèm quyền xem từng mục.
func (s *AIPlatformToolService) toolListChildren(ctx context.Context, actor AIActor, _ aiToolArgs) (interface{}, error) {
	if s.d.ParentStudents == nil {
		return nil, errAIToolDependency
	}
	relations, _, err := s.d.ParentStudents.GetChildrenByParentID(ctx, actor.UserID, 1, 50)
	if err != nil {
		return nil, err
	}
	children := make([]map[string]interface{}, 0, len(relations))
	for i := range relations {
		rel := &relations[i]
		children = append(children, map[string]interface{}{
			"child_id": rel.StudentUserID, "name": aiChildName(rel.Student), "relationship": rel.Relationship,
			"permissions": aiChildPermissions(rel),
		})
	}
	return map[string]interface{}{"children": children}, nil
}

func (s *AIPlatformToolService) childArg(args aiToolArgs) (uuid.UUID, error) {
	if s.d.ParentDashboard == nil {
		return uuid.Nil, errAIToolDependency
	}
	return args.id("child_id", "học sinh")
}

func (s *AIPlatformToolService) toolChildOverview(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	childID, err := s.childArg(args)
	if err != nil {
		return nil, err
	}
	o, err := s.d.ParentDashboard.GetChildOverview(ctx, actor.UserID, childID)
	if err != nil {
		return nil, err
	}
	name := aiStrPtr(o.FullName)
	if name == "" {
		name = o.Username
	}
	return map[string]interface{}{
		"child_id": childID, "name": name, "relationship": o.Relationship,
		"total_xp": o.TotalXP, "current_streak_days": o.CurrentStreak, "enrolled_courses": o.EnrolledCourses,
		"completed_courses": o.CompletedCourses, "total_study_minutes": o.TotalStudyMinutes,
		"permissions": map[string]bool{"progress": o.CanViewProgress, "grades": o.CanViewGrades, "attendance": o.CanViewAttendance},
		// Lớp con đang học kèm khoá và giảng viên, để trả lời "giáo viên lớp X của con là ai" đúng người.
		"classes": s.childClasses(ctx, childID),
	}, nil
}

// toolChildSchedule: lịch lặp hằng tuần và các buổi sắp tới của con trong `days_ahead` ngày.
func (s *AIPlatformToolService) toolChildSchedule(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	childID, err := s.childArg(args)
	if err != nil {
		return nil, err
	}
	ahead := args.intIn("days_ahead", 7, 1, 31)
	sched, err := s.d.ParentDashboard.GetChildSchedule(ctx, actor.UserID, childID)
	if err != nil {
		return nil, err
	}
	classIDs := make([]string, 0, len(sched.UpcomingSessions)+len(sched.WeeklySchedule))
	for _, u := range sched.UpcomingSessions {
		classIDs = append(classIDs, u.ClassID)
	}
	for _, w := range sched.WeeklySchedule {
		classIDs = append(classIDs, w.ClassID)
	}
	classes := s.classInfo(ctx, classIDs)
	today := s.today()
	until := today.AddDate(0, 0, ahead+1)
	upcoming := []map[string]interface{}{}
	for _, u := range sched.UpcomingSessions {
		if !u.Date.Before(until) {
			continue
		}
		row := map[string]interface{}{"session_id": u.ID, "class_id": u.ClassID, "class_name": u.ClassName, "session_number": u.SessionNumber,
			"date": u.Date.Format(aiToolDateLayout), "start_time": u.StartTime, "end_time": u.EndTime}
		if u.Topic != "" {
			row["topic"] = aiClip(u.Topic, 200)
		}
		row["weekday"] = aiWeekdayVN(int(u.Date.Weekday()))
		classes[u.ClassID].addTo(row)
		upcoming = append(upcoming, row)
	}
	weekly := make([]map[string]interface{}, 0, len(sched.WeeklySchedule))
	for _, w := range sched.WeeklySchedule {
		row := map[string]interface{}{"class_id": w.ClassID, "class_name": w.ClassName, "day_of_week": w.DayOfWeek,
			"weekday": aiWeekdayVN(w.DayOfWeek), "start_time": w.StartTime, "end_time": w.EndTime}
		classes[w.ClassID].addTo(row)
		weekly = append(weekly, row)
	}
	return map[string]interface{}{"child_id": childID, "today": today.Format(aiToolDateLayout),
		"today_weekday": aiWeekdayVN(int(today.Weekday())), "days_ahead": ahead,
		"upcoming_sessions": upcoming, "weekly_schedule": weekly}, nil
}

// toolChildRecentLearning: các buổi con vừa học kèm đánh giá, và các buổi lớp đã diễn ra (như tool của học viên). Cần
// can_view_progress (service kiểm). Thiếu can_view_grades thì không có con số chấm điểm nào; thiếu can_view_attendance
// thì không có buổi học trực tuyến và buổi lớp không kèm trạng thái có mặt/vắng của con.
func (s *AIPlatformToolService) toolChildRecentLearning(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	childID, err := s.childArg(args)
	if err != nil {
		return nil, err
	}
	if s.d.Evaluations == nil {
		return nil, errAIToolDependency
	}
	days := args.intIn("days", 7, 1, 30)
	list, err := s.d.Evaluations.ListForParent(ctx, actor.UserID, childID, aiEvaluationFilter)
	if err != nil {
		return nil, err
	}
	if s.d.ParentStudents == nil {
		return nil, errAIToolDependency
	}
	// Đọc cờ quyền của liên kết đang hoạt động (ListForParent ở trên đã từ chối khi thiếu can_view_progress).
	link, err := verifyParentChildRelation(ctx, s.d.ParentStudents, actor.UserID, childID)
	if err != nil {
		return nil, err
	}
	since := s.today().AddDate(0, 0, -days)
	out := map[string]interface{}{"child_id": childID, "days": days, "since": since.Format(aiToolDateLayout),
		"study_sessions": aiEvaluationRows(list, since, !link.CanViewGrades, !link.CanViewAttendance)}
	grantHint := false
	// Cờ cho máy đọc; câu tiếng Việt trong "ghi_chu" là lời để AI dùng khi giải thích với phụ huynh.
	if !link.CanViewGrades {
		out["scores_hidden"] = true
		aiAddNote(out, aiNoteNoGrades+" nên không có điểm và xếp loại của các buổi học.")
		grantHint = true
	}
	if !link.CanViewAttendance {
		out["live_sessions_hidden"] = true
		aiAddNote(out, aiNoteNoAttendance+" nên không có buổi học trực tuyến và không biết con có mặt hay vắng ở từng buổi lớp.")
		grantHint = true
	}
	if grantHint {
		aiAddNote(out, aiNoteHowToGrant)
	}
	if sessions, ok := s.childClassSessions(ctx, childID, since, link.CanViewAttendance); ok {
		out["class_sessions"] = sessions
		if !link.CanViewAttendance {
			out["attendance_hidden"] = true
		}
	}
	return out, nil
}

// toolChildGrades: điểm của con; ParentDashboardService từ chối khi thiếu can_view_grades.
func (s *AIPlatformToolService) toolChildGrades(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	childID, err := s.childArg(args)
	if err != nil {
		return nil, err
	}
	out, err := s.d.ParentDashboard.GetChildGrades(ctx, actor.UserID, childID)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]interface{}, 0, len(out.Grades))
	for _, g := range out.Grades {
		row := aiGradeRow(g.ClassName, g.Title, g.GradeType, g.Score, g.MaxScore, g.Weight, g.GradedByName, g.GradedAt)
		row["class_id"] = g.ClassID
		rows = append(rows, row)
	}
	return map[string]interface{}{"child_id": childID, "grades": aiCapRows(rows, 60), "class_averages": aiClassAverages(rows), "total": len(rows)}, nil
}

// toolChildAttendance: thống kê chuyên cần và các buổi gần nhất; service từ chối khi thiếu can_view_attendance.
func (s *AIPlatformToolService) toolChildAttendance(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	childID, err := s.childArg(args)
	if err != nil {
		return nil, err
	}
	out, err := s.d.ParentDashboard.GetChildAttendance(ctx, actor.UserID, childID, 1, 30)
	if err != nil {
		return nil, err
	}
	records := make([]map[string]interface{}, 0, len(out.Records))
	for _, r := range out.Records {
		row := map[string]interface{}{"class_id": r.ClassID, "class_name": r.ClassName, "session_number": r.SessionNum,
			"date": r.Date.Format(aiToolDateLayout), "weekday": aiWeekdayVN(int(r.Date.Weekday())), "status": r.Status}
		if r.LateMinutes > 0 {
			row["late_minutes"] = r.LateMinutes
		}
		records = append(records, row)
	}
	return map[string]interface{}{"child_id": childID, "stats": aiCompact(out.Stats), "recent_records": records, "total_records": out.Total}, nil
}

// aiChildAssignmentStatus: trạng thái phía phụ huynh (not_started/overdue/in_progress/completed) -> nhóm của hợp đồng tool.
func aiChildAssignmentStatus(status string) string {
	switch status {
	case "in_progress":
		return "submitted"
	case "completed":
		return "graded"
	}
	return "pending"
}

// toolChildAssignments: bài tập của con. Thiếu can_view_grades thì giữ tiến độ (đã nộp hay chưa, hạn nộp) nhưng bỏ mọi
// điểm số / kết quả chấm.
func (s *AIPlatformToolService) toolChildAssignments(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	childID, err := s.childArg(args)
	if err != nil {
		return nil, err
	}
	want := args.str("status")
	switch want {
	case "":
		want = "pending"
	case "pending", "submitted", "graded", "all":
	default:
		return nil, aiToolErr(AIToolInvalidArgs, "Trạng thái phải là pending, submitted, graded hoặc all.")
	}
	out, err := s.d.ParentDashboard.GetChildAssignments(ctx, actor.UserID, childID, "", 1, 50)
	if err != nil {
		return nil, err
	}
	// Service vừa xác nhận liên kết active; đọc lại dòng liên kết chỉ để biết quyền xem điểm. Không đọc được -> coi như ẩn.
	showScores := false
	if s.d.ParentStudents != nil {
		if rel, relErr := s.d.ParentStudents.FindByParentAndStudent(ctx, actor.UserID, childID); relErr == nil && rel != nil &&
			rel.Status == model.ParentStudentStatusActive {
			showScores = rel.CanViewGrades
		}
	}
	items := []map[string]interface{}{}
	for _, a := range out.Assignments {
		status := aiChildAssignmentStatus(a.Status)
		if !showScores && status == "graded" {
			status = "submitted" // "đã đạt" là kết quả chấm: ẩn cùng điểm
		}
		row := map[string]interface{}{"assignment_id": a.ID, "title": a.Title, "type": a.Type, "difficulty": a.Difficulty,
			"status": status, "submission_count": a.SubmissionCount}
		if a.ClassName != "" {
			row["class_name"] = a.ClassName
		}
		if a.Status == "overdue" {
			row["overdue"] = true
		}
		if a.DueDate != nil {
			row["due"] = a.DueDate.In(vnZone).Format("2006-01-02 15:04")
		}
		if a.LastSubmittedAt != nil {
			row["last_submitted_at"] = a.LastSubmittedAt.In(vnZone).Format("2006-01-02 15:04")
		}
		if showScores && a.SubmissionCount > 0 {
			row["best_score"], row["test_cases_passed"], row["total_test_cases"] = a.BestScore, a.TestCasesPassed, a.TotalTestCases
			if a.BestVerdict != nil {
				row["best_verdict"] = *a.BestVerdict
			}
		}
		items = append(items, row)
	}
	counts := map[string]int{"total": out.Stats.TotalAssignments, "not_started": out.Stats.NotStarted, "overdue": out.Stats.Overdue,
		"submitted": out.Stats.InProgress, "completed": out.Stats.Completed}
	result := map[string]interface{}{"child_id": childID, "status": want, "counts": counts}
	labels := aiAssignmentStatusLabels
	if !showScores {
		labels = aiAssignmentStatusLabelsScoresHidden
	}
	aiAssignmentsByStatus(result, items, want, labels)
	if !showScores {
		counts["submitted"] += counts["completed"]
		delete(counts, "completed")
		result["scores_hidden"] = true
		aiAddNote(result, aiNoteNoGrades+" nên không có điểm số hay kết quả chấm của các bài tập; bài đã nộp có thể đã được chấm nhưng điểm đang được ẩn. "+aiNoteHowToGrant)
	}
	return result, nil
}
