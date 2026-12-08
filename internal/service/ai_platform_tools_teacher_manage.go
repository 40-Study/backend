package service

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

// Công cụ quản lý lớp của giảng viên cho AI: học sinh trong lớp, bài tập, buổi học, đơn xin nghỉ. Mọi lời gọi đều qua
// service đang phục vụ web (service tự kiểm quyền theo actor); riêng lớp còn được đối chiếu với danh sách lớp mà
// giảng viên ĐƯỢC PHÂN CÔNG (teacherClasses). Tên học sinh có trong kết quả (giảng viên vốn thấy ở web), email/SĐT/địa chỉ thì không.

const (
	aiManageMaxStudents    = 100
	aiManageMaxClasses     = 10
	aiManageAssignPerClass = 20
	aiManagePastSessions   = 5
	aiManageNextSessions   = 10
	aiManageListLimit      = 20
)

// AITeacherManageDeps: các service chỉ-đọc mà nhóm công cụ quản lý dùng thêm. Trường nil = công cụ tương ứng trả "unavailable".
type AITeacherManageDeps struct {
	Absences  aiManageAbsences
	Wallet    aiManageWallet
	Fees      aiManageFees
	Contests  aiManageContests
	Analytics aiManageAnalytics
	Contacts  aiManageContacts
	// LiveRoom: chat, người trong phòng, câu hỏi nhanh và mức tập trung của buổi live (ai_platform_tools_live_chat.go).
	LiveRoom aiManageLiveRoom
}

type aiManageAbsences interface {
	ListForTeacher(ctx context.Context, actorID uuid.UUID, isAdmin bool, classID *uuid.UUID, status string, page, pageSize int) (*dto.AbsenceRequestListDTO, error)
	GetForTeacher(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, forReview bool) (*dto.AbsenceRequestDTO, error)
}

// SetTeacherManage nối các service của nhóm công cụ quản lý (gọi một lần lúc khởi tạo app).
func (s *AIPlatformToolService) SetTeacherManage(d AITeacherManageDeps) { s.manage = d }

func init() {
	teacher := []string{"TEACHER"}
	for name, run := range map[string]aiToolFunc{
		"get_class_students":      (*AIPlatformToolService).toolClassStudents,
		"get_teacher_assignments": (*AIPlatformToolService).toolTeacherAssignments,
		"get_class_sessions":      (*AIPlatformToolService).toolClassSessions,
		"get_absence_requests":    (*AIPlatformToolService).toolAbsenceRequests,
		"get_my_wallet":           (*AIPlatformToolService).toolMyWallet,
		"get_my_contests":         (*AIPlatformToolService).toolMyContests,
		"get_teacher_analytics":   (*AIPlatformToolService).toolTeacherAnalytics,
	} {
		aiPlatformTools[name] = aiToolSpec{roles: teacher, run: run}
	}
}

// assignedClass: lớp `class_id` của model chỉ được dùng khi nằm trong các lớp giảng viên được phân công.
func (s *AIPlatformToolService) assignedClass(ctx context.Context, actor AIActor, args aiToolArgs) (*dto.ClassResponseDTO, error) {
	classID, err := args.id("class_id", "lớp học")
	if err != nil {
		return nil, err
	}
	classes, err := s.teacherClasses(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	for i := range classes {
		if classes[i].ID == classID {
			return &classes[i], nil
		}
	}
	return nil, aiToolErr(AIToolPermissionDenied, "Bạn không phụ trách lớp này nên không xem được thông tin lớp.")
}

// classesInScope: một lớp (khi có class_id) hoặc tối đa aiManageMaxClasses lớp đang phụ trách.
func (s *AIPlatformToolService) classesInScope(ctx context.Context, actor AIActor, args aiToolArgs) ([]dto.ClassResponseDTO, error) {
	if args.str("class_id") != "" {
		class, err := s.assignedClass(ctx, actor, args)
		if err != nil {
			return nil, err
		}
		return []dto.ClassResponseDTO{*class}, nil
	}
	classes, err := s.teacherClasses(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	if len(classes) > aiManageMaxClasses {
		classes = classes[:aiManageMaxClasses]
	}
	return classes, nil
}

// toolClassStudents: danh sách học sinh của MỘT lớp kèm tiến độ (điểm trung bình, chuyên cần trên các buổi gần nhất).
func (s *AIPlatformToolService) toolClassStudents(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	class, err := s.assignedClass(ctx, actor, args)
	if err != nil {
		return nil, err
	}
	students, status := map[uuid.UUID]*aiStudentInsight{}, map[uuid.UUID]string{}
	student := func(id uuid.UUID, name string) *aiStudentInsight {
		if students[id] == nil {
			students[id] = &aiStudentInsight{name: name}
		}
		return students[id]
	}
	if s.d.Grade != nil {
		book, err := s.d.Grade.GetGradesByClass(ctx, class.ID, actor.UserID)
		if err != nil {
			return nil, err
		}
		for _, row := range book.Students {
			status[row.StudentID] = row.MembershipStatus
		}
		aiGradebookInsight(book, student) // điền điểm từng học sinh vào `students`
		for _, row := range book.Students {
			student(row.StudentID, row.StudentName)
		}
	}
	out := aiClassRow(class)
	if s.d.Schedule != nil {
		attendance, err := s.classAttendance(ctx, actor, class.ID, student)
		if err != nil {
			return nil, err
		}
		out["attendance_summary"] = attendance
	}
	rows := make([]map[string]interface{}, 0, len(students))
	for id, st := range students {
		row := map[string]interface{}{"student_id": id, "name": st.name, "status": status[id], "graded_items": st.gradeN,
			"present": st.present, "late": st.late, "absent": st.absent, "excused": st.ex}
		if st.gradeN > 0 {
			row["average_percentage"] = aiRound1(st.gradeSum / float64(st.gradeN))
		}
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i]["name"].(string) < rows[j]["name"].(string) })
	out["students"] = aiCapRows(rows, aiManageMaxStudents)
	return out, nil
}

// toolTeacherAssignments: bài tập của lớp (hoặc các lớp đang phụ trách): hạn nộp, đã nộp, cần chấm.
func (s *AIPlatformToolService) toolTeacherAssignments(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.d.Assignment == nil {
		return nil, errAIToolDependency
	}
	classes, err := s.classesInScope(ctx, actor, args)
	if err != nil {
		return nil, err
	}
	onlyUngraded := args.boolean("only_needs_grading") != nil && *args.boolean("only_needs_grading")
	now := s.now()
	rows := []map[string]interface{}{}
	for i := range classes {
		list, err := s.d.Assignment.GetByClass(ctx, actor.UserID, false, classes[i].ID, 1, aiManageAssignPerClass)
		if err != nil {
			return nil, err
		}
		for _, a := range list.Data {
			if onlyUngraded && (a.NeedsGradingCount == nil || *a.NeedsGradingCount == 0) {
				continue
			}
			row := map[string]interface{}{"assignment_id": a.ID, "title": a.Title, "class_id": classes[i].ID, "class_name": classes[i].Name,
				"type": a.Type, "difficulty": a.Difficulty, "is_published": a.IsPublished}
			if a.EndTime != nil {
				row["deadline"] = *a.EndTime
				if t, err := time.Parse(time.RFC3339, *a.EndTime); err == nil && t.Before(now) {
					row["deadline_passed"] = true
				}
			}
			if a.StudentCount != nil {
				row["student_count"], row["submitted_count"], row["needs_grading_count"] = *a.StudentCount, *a.SubmittedCount, *a.NeedsGradingCount
			}
			rows = append(rows, row)
		}
	}
	return map[string]interface{}{"assignments": aiCapRows(rows, 60)}, nil
}

// toolClassSessions: các buổi đã dạy gần nhất và các buổi sắp tới của một lớp.
func (s *AIPlatformToolService) toolClassSessions(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.d.Schedule == nil {
		return nil, errAIToolDependency
	}
	class, err := s.assignedClass(ctx, actor, args)
	if err != nil {
		return nil, err
	}
	list, err := s.d.Schedule.GetSessionsByClass(ctx, class.ID, actor.UserID, false, 1, 50, repository.SessionListOptions{})
	if err != nil {
		return nil, err
	}
	today := s.today().Format(aiToolDateLayout)
	var past, upcoming []map[string]interface{}
	for _, sess := range list.Data {
		row := map[string]interface{}{"session_id": sess.ID, "number": sess.SessionNumber, "date": sess.Date, "start_time": sess.StartTime,
			"end_time": sess.EndTime, "status": sess.Status, "student_count": sess.StudentCount, "attendance_complete": sess.AttendanceComplete}
		if sess.Topic != nil {
			row["topic"] = aiClip(*sess.Topic, 200)
		}
		if sess.LessonTitle != nil {
			row["lesson_title"] = *sess.LessonTitle
		}
		if sess.LivestreamSessionID != nil {
			row["livestream_session_id"] = *sess.LivestreamSessionID
		}
		if sess.CancelReason != nil {
			row["cancel_reason"] = aiClip(*sess.CancelReason, 200)
		}
		if sess.Date < today {
			past = append(past, row)
		} else {
			upcoming = append(upcoming, row)
		}
	}
	if len(past) > aiManagePastSessions {
		past = past[len(past)-aiManagePastSessions:]
	}
	if len(upcoming) > aiManageNextSessions {
		upcoming = upcoming[:aiManageNextSessions]
	}
	out := aiClassRow(class)
	out["total_sessions"], out["recent_past_sessions"], out["upcoming_sessions"] = list.Total, past, upcoming
	return out, nil
}

// toolAbsenceRequests: đơn xin nghỉ của học sinh thuộc các lớp giảng viên phụ trách (mặc định đơn đang chờ).
func (s *AIPlatformToolService) toolAbsenceRequests(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.manage.Absences == nil {
		return nil, errAIToolDependency
	}
	status := args.str("status")
	if status == "" {
		status = "pending"
	} else if status == "all" {
		status = ""
	}
	var classID *uuid.UUID
	if args.str("class_id") != "" {
		class, err := s.assignedClass(ctx, actor, args)
		if err != nil {
			return nil, err
		}
		classID = &class.ID
	}
	list, err := s.manage.Absences.ListForTeacher(ctx, actor.UserID, false, classID, status, 1, aiManageListLimit)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]interface{}, 0, len(list.Items))
	for _, r := range list.Items {
		row := map[string]interface{}{"request_id": r.ID, "student_id": r.StudentID, "student_name": r.StudentName, "class_id": r.ClassID,
			"class_name": r.ClassName, "session_number": r.SessionNumber, "session_date": r.SessionDate, "start_time": r.StartTime,
			"end_time": r.EndTime, "status": r.Status, "reason": aiClip(r.Reason, 300), "created_at": r.CreatedAt.Format(time.RFC3339)}
		if r.ReviewNote != nil {
			row["review_note"] = aiClip(*r.ReviewNote, 200)
		}
		rows = append(rows, row)
	}
	return map[string]interface{}{"requests": rows, "total": list.Total}, nil
}
