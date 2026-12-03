package service

import (
	"context"
	"sort"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

// Tool của giảng viên: lớp đang phụ trách và tình hình một lớp. class_id do model gửi luôn được đối chiếu với danh
// sách lớp mà ClassService trả cho chính giảng viên đó.

// teacherClasses: lớp giảng viên được PHÂN CÔNG (chính hoặc trợ giảng). Lớp chỉ dạy thay một buổi không tính: người
// dạy thay không có quyền xem sổ điểm hay tình hình cả lớp.
func (s *AIPlatformToolService) teacherClasses(ctx context.Context, teacherID uuid.UUID) ([]dto.ClassResponseDTO, error) {
	if s.d.Class == nil {
		return nil, errAIToolDependency
	}
	all, err := s.d.Class.GetMyClasses(ctx, teacherID, false)
	if err != nil {
		return nil, err
	}
	assigned := make([]dto.ClassResponseDTO, 0, len(all))
	for _, c := range all {
		if c.TeacherRole != sessionRoleSubstitute {
			assigned = append(assigned, c)
		}
	}
	return assigned, nil
}

func aiClassRow(c *dto.ClassResponseDTO) map[string]interface{} {
	row := map[string]interface{}{"class_id": c.ID, "name": c.Name, "status": c.Status, "student_count": c.StudentCount, "is_ended": c.IsEnded}
	if c.CourseID != nil {
		row["course_id"] = *c.CourseID
	}
	if c.StartDate != nil {
		row["start_date"] = c.StartDate.Format(aiToolDateLayout)
	}
	if c.EndDate != nil {
		row["end_date"] = c.EndDate.Format(aiToolDateLayout)
	}
	if c.MaxStudents != nil {
		row["max_students"] = *c.MaxStudents
	}
	return row
}

func (s *AIPlatformToolService) toolMyClasses(ctx context.Context, actor AIActor, _ aiToolArgs) (interface{}, error) {
	classes, err := s.teacherClasses(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]interface{}, 0, len(classes))
	for i := range classes {
		rows = append(rows, aiClassRow(&classes[i]))
	}
	return map[string]interface{}{"classes": rows}, nil
}

const (
	aiInsightSessions    = 10 // số buổi gần nhất dùng để tính chuyên cần
	aiInsightLowPercent  = 50.0
	aiInsightWeakPercent = 65.0
)

type aiStudentInsight struct {
	name                      string
	gradeSum                  float64
	gradeN                    int
	present, absent, late, ex int
}

// toolClassInsights: sĩ số, chuyên cần, điểm trung bình, mục điểm thấp và học viên cần chú ý của MỘT lớp giảng viên phụ trách.
func (s *AIPlatformToolService) toolClassInsights(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	classID, err := args.id("class_id", "lớp học")
	if err != nil {
		return nil, err
	}
	classes, err := s.teacherClasses(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	var class *dto.ClassResponseDTO
	for i := range classes {
		if classes[i].ID == classID {
			class = &classes[i]
		}
	}
	if class == nil {
		return nil, aiToolErr(AIToolPermissionDenied, "Bạn không phụ trách lớp này nên không xem được tình hình lớp.")
	}
	out := aiClassRow(class)
	students := map[uuid.UUID]*aiStudentInsight{}
	student := func(id uuid.UUID, name string) *aiStudentInsight {
		if students[id] == nil {
			students[id] = &aiStudentInsight{name: name}
		}
		return students[id]
	}

	if s.d.Grade != nil {
		book, err := s.d.Grade.GetGradesByClass(ctx, classID, actor.UserID)
		if err != nil {
			return nil, err
		}
		out["grades"] = aiGradebookInsight(book, student)
	}
	if s.d.Schedule != nil {
		attendance, err := s.classAttendance(ctx, actor, classID, student)
		if err != nil {
			return nil, err
		}
		out["attendance"] = attendance
	}
	out["students_needing_attention"] = aiStudentsNeedingAttention(students)
	return out, nil
}

// aiGradebookInsight: điểm trung bình lớp (phần trăm) và các mục điểm có trung bình thấp (gợi ý phần kiến thức yếu).
func aiGradebookInsight(book *dto.GradeBookDTO, student func(uuid.UUID, string) *aiStudentInsight) map[string]interface{} {
	type agg struct {
		sum float64
		n   int
	}
	byTitle, order := map[string]*agg{}, []string{}
	total := agg{}
	for _, row := range book.Students {
		st := student(row.StudentID, row.StudentName)
		for _, g := range row.Grades {
			score, _ := g.Score.Float64()
			max, _ := g.MaxScore.Float64()
			if max <= 0 {
				continue
			}
			pct := score / max * 100
			st.gradeSum, st.gradeN = st.gradeSum+pct, st.gradeN+1
			total.sum, total.n = total.sum+pct, total.n+1
			if byTitle[g.Title] == nil {
				byTitle[g.Title] = &agg{}
				order = append(order, g.Title)
			}
			byTitle[g.Title].sum += pct
			byTitle[g.Title].n++
		}
	}
	out := map[string]interface{}{"graded_items": total.n}
	if total.n == 0 {
		return out
	}
	out["class_average_percentage"] = aiRound1(total.sum / float64(total.n))
	weak := []map[string]interface{}{}
	for _, title := range order {
		a := byTitle[title]
		if avg := a.sum / float64(a.n); avg < aiInsightWeakPercent {
			weak = append(weak, map[string]interface{}{"title": title, "average_percentage": aiRound1(avg), "students_graded": a.n})
		}
	}
	sort.SliceStable(weak, func(i, j int) bool {
		return weak[i]["average_percentage"].(float64) < weak[j]["average_percentage"].(float64)
	})
	// weak_topics suy từ các mục điểm có trung bình thấp, không phải phân tích nội dung bài làm.
	out["weak_topics"] = aiCapRows(weak, 5)
	return out
}

// classAttendance: tỉ lệ chuyên cần trên các buổi đã diễn ra gần nhất, đọc qua ScheduleService theo quyền của giảng viên.
func (s *AIPlatformToolService) classAttendance(ctx context.Context, actor AIActor, classID uuid.UUID, student func(uuid.UUID, string) *aiStudentInsight) (map[string]interface{}, error) {
	list, err := s.d.Schedule.GetSessionsByClass(ctx, classID, actor.UserID, false, 1, 50, repository.SessionListOptions{Desc: true})
	if err != nil {
		return nil, err
	}
	today := s.today().Format(aiToolDateLayout)
	counted, present, absent, late, excused := 0, 0, 0, 0, 0
	for _, sess := range list.Data {
		if counted == aiInsightSessions {
			break
		}
		if sess.Date > today || sess.Status == "cancelled" || sess.AttendanceCount == 0 {
			continue
		}
		rows, err := s.d.Schedule.GetSessionAttendances(ctx, sess.ID, actor.UserID, false)
		if err != nil {
			return nil, err
		}
		counted++
		for _, r := range rows {
			st := student(r.StudentID, r.StudentName)
			switch r.Status {
			case "present":
				st.present, present = st.present+1, present+1
			case "late":
				st.late, late = st.late+1, late+1
			case "absent":
				st.absent, absent = st.absent+1, absent+1
			case "excused":
				st.ex, excused = st.ex+1, excused+1
			}
		}
	}
	out := map[string]interface{}{"sessions_counted": counted, "total_sessions": list.Total, "present": present, "late": late,
		"absent": absent, "excused": excused}
	if marked := present + late + absent + excused; marked > 0 {
		out["attendance_rate_percentage"] = aiRound1(float64(present+late) / float64(marked) * 100)
	}
	return out, nil
}

// aiStudentsNeedingAttention: học viên có điểm trung bình thấp hoặc vắng không phép từ 2 buổi trong các buổi đã tính.
func aiStudentsNeedingAttention(students map[uuid.UUID]*aiStudentInsight) []map[string]interface{} {
	rows := []map[string]interface{}{}
	for id, st := range students {
		reasons := []string{}
		row := map[string]interface{}{"student_id": id, "name": st.name}
		if st.gradeN > 0 {
			avg := aiRound1(st.gradeSum / float64(st.gradeN))
			row["average_percentage"] = avg
			if avg < aiInsightLowPercent {
				reasons = append(reasons, "điểm trung bình thấp")
			}
		}
		if st.absent > 0 {
			row["absent_sessions"] = st.absent
		}
		if st.absent >= 2 {
			reasons = append(reasons, "vắng nhiều buổi")
		}
		if len(reasons) == 0 {
			continue
		}
		row["reasons"] = reasons
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i]["name"].(string) < rows[j]["name"].(string) })
	return aiCapRows(rows, 15)
}

func aiRound1(v float64) float64 { return float64(int(v*10+0.5)) / 10 }
