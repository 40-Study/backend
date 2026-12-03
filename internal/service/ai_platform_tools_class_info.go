package service

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

// Thông tin công khai của lớp cho hội thoại: tên lớp, khoá của lớp, giảng viên chính (tên + id người dùng, là id mà
// get_teacher_profile và thẻ nhắn giảng viên nhận). Chỉ dùng cho lớp mà lời gọi đã được phép thấy (lịch của chính
// mình, lịch của con đang liên kết).

type aiClassInfo struct {
	ClassID     uuid.UUID
	ClassName   string
	CourseID    *uuid.UUID
	CourseTitle *string
	TeacherID   *uuid.UUID
	TeacherName *string
}

// addTo gắn khoá và giảng viên của lớp vào một dòng kết quả (nil-safe: lớp không tra được thì dòng giữ nguyên).
func (c *aiClassInfo) addTo(row map[string]interface{}) {
	if c == nil {
		return
	}
	if c.CourseID != nil && aiStrPtr(c.CourseTitle) != "" {
		row["course_id"], row["course_title"] = *c.CourseID, *c.CourseTitle
	}
	if c.TeacherID != nil && aiStrPtr(c.TeacherName) != "" {
		row["teacher_id"], row["teacher_name"] = *c.TeacherID, *c.TeacherName
	}
}

const aiClassInfoSelect = `SELECT c.id AS class_id, c.name AS class_name, co.id AS course_id, co.title AS course_title,
		u.id AS teacher_id, COALESCE(NULLIF(u.full_name, ''), u.user_name) AS teacher_name
	FROM classes c
	LEFT JOIN courses co ON co.id = c.course_id AND co.deleted_at IS NULL
	LEFT JOIN teacher_classes tc ON tc.class_id = c.id AND tc.role = 'primary'
	LEFT JOIN users u ON u.id = tc.teacher_id AND u.deleted_at IS NULL
	WHERE c.deleted_at IS NULL AND `

// classInfo tra khoá + giảng viên chính của các lớp theo id (chuỗi uuid); lỗi tra cứu thì trả map rỗng.
func (s *AIPlatformToolService) classInfo(ctx context.Context, classIDs []string) map[string]*aiClassInfo {
	out := map[string]*aiClassInfo{}
	ids := make([]uuid.UUID, 0, len(classIDs))
	for _, raw := range classIDs {
		if id, err := uuid.Parse(raw); err == nil {
			ids = append(ids, id)
		}
	}
	if s.d.DB == nil || len(ids) == 0 {
		return out
	}
	var rows []aiClassInfo
	if err := s.d.DB.WithContext(ctx).Raw(aiClassInfoSelect+`c.id IN ?`, ids).Scan(&rows).Error; err != nil {
		return out
	}
	for i := range rows {
		if _, seen := out[rows[i].ClassID.String()]; !seen {
			out[rows[i].ClassID.String()] = &rows[i]
		}
	}
	return out
}

// childClasses: lớp con đang học kèm khoá và giảng viên chính. Dùng đúng tập lớp mà lịch của con dùng (ghi danh lớp
// active, lớp còn hoạt động, quyền học khoá của lớp còn hạn) để tổng quan và lịch không lệch nhau.
func (s *AIPlatformToolService) childClasses(ctx context.Context, childID uuid.UUID) []map[string]interface{} {
	out := []map[string]interface{}{}
	if s.d.ParentDashboard == nil || s.d.ParentDashboard.scheduleRepo == nil {
		return out
	}
	ids, err := s.d.ParentDashboard.scheduleRepo.GetStudentClassIDs(ctx, childID)
	if err != nil {
		return out
	}
	raw := make([]string, 0, len(ids))
	for _, id := range ids {
		raw = append(raw, id.String())
	}
	classes := s.classInfo(ctx, raw)
	for _, id := range raw {
		info := classes[id]
		if info == nil {
			continue
		}
		row := map[string]interface{}{"class_id": info.ClassID, "class_name": info.ClassName}
		info.addTo(row)
		out = append(out, row)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i]["class_name"].(string) < out[j]["class_name"].(string) })
	return aiCapRows(out, 30)
}

// childClassSessions: các buổi lớp của con từ `since` tới hôm nay, lấy từ đúng thời khoá biểu học viên. Trạng thái có
// mặt/vắng của con chỉ được gắn khi liên kết có can_view_attendance (ParentDashboardService kiểm lại quyền đó).
func (s *AIPlatformToolService) childClassSessions(ctx context.Context, actor AIActor, childID uuid.UUID, since time.Time, withAttendance bool) ([]map[string]interface{}, bool) {
	if s.d.Schedule == nil {
		return nil, false
	}
	tt, err := s.d.Schedule.GetMyTimetableWithSessions(ctx, childID, "STUDENT", since, s.today(), dto.TimetableOrgFilter{})
	if err != nil {
		return nil, false
	}
	sessions, _ := aiTimetableView(tt)
	classIDs := make([]string, 0, len(sessions))
	for _, row := range sessions {
		classIDs = append(classIDs, row["class_id"].(uuid.UUID).String())
	}
	classes := s.classInfo(ctx, classIDs)
	attendance := map[string]string{}
	if withAttendance {
		if out, err := s.d.ParentDashboard.GetChildAttendance(ctx, actor.UserID, childID, 1, 50); err == nil {
			for _, r := range out.Records {
				attendance[r.ClassID+"|"+r.Date.Format(aiToolDateLayout)] = r.Status
			}
		}
	}
	for _, row := range sessions {
		classID := row["class_id"].(uuid.UUID).String()
		classes[classID].addTo(row)
		if status, ok := attendance[classID+"|"+row["date"].(string)]; ok {
			row["attendance"] = status
		}
	}
	return sessions, true
}
