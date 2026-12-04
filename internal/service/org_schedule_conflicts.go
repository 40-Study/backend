package service

// org_schedule_conflicts.go (ORG-1.7): phát hiện xung đột lịch của tổ chức. Hai buổi xung đột khi cùng ngày, giờ giao nhau
// (bắt đầu < kết thúc của buổi kia, hai chiều) và cùng giảng viên hoặc cùng phòng. Buổi đã huỷ không tham gia (truy vấn đã loại).
// Hàm thuần, không đụng DB.

import (
	"sort"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

// pairConflict: một cặp buổi xung đột và tài nguyên chung (giảng viên hoặc phòng).
type pairConflict struct {
	kind       string
	resourceID uuid.UUID
	a, b       repository.OrgSessionRow
}

// detectOrgConflicts trả mọi cặp xung đột trong rows, theo thứ tự ngày, giờ bắt đầu. Một cặp vừa cùng giảng viên vừa cùng phòng
// cho hai xung đột (giảng viên trước, phòng sau).
func detectOrgConflicts(rows []repository.OrgSessionRow) []pairConflict {
	byDate := map[string][]repository.OrgSessionRow{}
	var dates []string
	for _, r := range rows {
		if _, ok := byDate[r.Date]; !ok {
			dates = append(dates, r.Date)
		}
		byDate[r.Date] = append(byDate[r.Date], r)
	}
	sort.Strings(dates)

	var out []pairConflict
	for _, date := range dates {
		day := byDate[date]
		// HH:MM so chuỗi = so thời gian (xem model.TimeOfDay).
		sort.SliceStable(day, func(i, j int) bool { return day[i].StartTime < day[j].StartTime })
		for i := range day {
			for j := i + 1; j < len(day) && day[j].StartTime < day[i].EndTime; j++ {
				a, b := day[i], day[j]
				if a.TeacherID != nil && b.TeacherID != nil && *a.TeacherID == *b.TeacherID {
					out = append(out, pairConflict{dto.OrgConflictTeacher, *a.TeacherID, a, b})
				}
				if a.RoomID != nil && b.RoomID != nil && *a.RoomID == *b.RoomID {
					out = append(out, pairConflict{dto.OrgConflictRoom, *a.RoomID, a, b})
				}
			}
		}
	}
	return out
}

func conflictSession(r repository.OrgSessionRow) dto.OrgScheduleConflictSessionDTO {
	return dto.OrgScheduleConflictSessionDTO{SessionID: r.SessionID, ClassID: r.ClassID, ClassName: r.ClassName, StartTime: r.StartTime, EndTime: r.EndTime}
}
