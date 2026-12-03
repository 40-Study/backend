package service

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Thứ trong tuần được tính sẵn ở backend và gửi kèm mọi ngày: model hay tính sai thứ khi tự suy từ ngày tháng.

var aiWeekdaysVN = [7]string{"Chủ nhật", "Thứ Hai", "Thứ Ba", "Thứ Tư", "Thứ Năm", "Thứ Sáu", "Thứ Bảy"}

// aiWeekdayVN: 0 = Chủ nhật ... 6 = Thứ Bảy (cùng quy ước với day_of_week của lịch học và time.Weekday).
func aiWeekdayVN(day int) string {
	if day < 0 || day > 6 {
		return ""
	}
	return aiWeekdaysVN[day]
}

// aiAddWeekday gắn "weekday" cho một dòng có ngày dạng YYYY-MM-DD (ngày lịch Việt Nam, không đổi múi giờ).
func aiAddWeekday(row map[string]interface{}, date string) {
	if t, err := time.Parse(aiToolDateLayout, date); err == nil {
		row["weekday"] = aiWeekdayVN(int(t.Weekday()))
	}
}

// nameSubstituteTeachers gắn tên người dạy thay cho các buổi có substitute_teacher_id.
func (s *AIPlatformToolService) nameSubstituteTeachers(ctx context.Context, sessions []map[string]interface{}) {
	var ids []uuid.UUID
	for _, row := range sessions {
		if id, ok := row["substitute_teacher_id"].(uuid.UUID); ok {
			ids = append(ids, id)
		}
	}
	if s.d.DB == nil || len(ids) == 0 {
		return
	}
	var users []struct {
		ID   uuid.UUID
		Name string
	}
	if err := s.d.DB.WithContext(ctx).Raw(`SELECT id, COALESCE(NULLIF(full_name, ''), user_name) AS name FROM users
		WHERE id IN ? AND deleted_at IS NULL`, ids).Scan(&users).Error; err != nil {
		return
	}
	names := map[uuid.UUID]string{}
	for _, u := range users {
		names[u.ID] = u.Name
	}
	for _, row := range sessions {
		if id, ok := row["substitute_teacher_id"].(uuid.UUID); ok && names[id] != "" {
			row["substitute_teacher_name"] = names[id]
		}
	}
}
