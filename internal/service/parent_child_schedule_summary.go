package service

import (
	"sort"
	"strings"

	"study.com/v1/internal/model"
)

// vietnameseWeekdayShort: day_of_week của class_schedules (0=Chủ nhật ... 6=Thứ bảy) -> nhãn ngắn tiếng Việt.
var vietnameseWeekdayShort = [7]string{"CN", "T2", "T3", "T4", "T5", "T6", "T7"}

// mondayFirst: thứ tự hiển thị trong tuần kiểu Việt Nam (Thứ 2 trước, Chủ nhật cuối).
func mondayFirst(dayOfWeek int) int {
	return (dayOfWeek + 6) % 7
}

// buildScheduleSummary tóm tắt lịch lặp tuần của MỘT lớp thành chuỗi ngắn cho thẻ lớp trên mobile.
//
// Các buổi cùng khung giờ được gộp thành một nhóm ("T2, T4 · 19:00–20:30"); lớp có nhiều khung giờ thì các nhóm nối
// bằng "; " theo ngày đầu tiên trong tuần của nhóm. Gộp theo khung giờ (không theo ngày) vì lớp thường học cùng giờ
// nhiều hôm, liệt kê từng ngày sẽ lặp giờ và quá dài cho một dòng. Không có lịch -> "".
func buildScheduleSummary(schedules []model.ClassSchedule) string {
	type slot struct {
		start, end model.TimeOfDay
		days       []int
	}
	slots := map[string]*slot{}
	for _, sch := range schedules {
		if sch.DayOfWeek < 0 || sch.DayOfWeek > 6 {
			continue
		}
		key := sch.StartTime.String() + "-" + sch.EndTime.String()
		s, ok := slots[key]
		if !ok {
			s = &slot{start: sch.StartTime, end: sch.EndTime}
			slots[key] = s
		}
		if !containsInt(s.days, sch.DayOfWeek) {
			s.days = append(s.days, sch.DayOfWeek)
		}
	}
	if len(slots) == 0 {
		return ""
	}

	ordered := make([]*slot, 0, len(slots))
	for _, s := range slots {
		sort.Slice(s.days, func(i, j int) bool { return mondayFirst(s.days[i]) < mondayFirst(s.days[j]) })
		ordered = append(ordered, s)
	}
	sort.Slice(ordered, func(i, j int) bool {
		a, b := ordered[i], ordered[j]
		if mondayFirst(a.days[0]) != mondayFirst(b.days[0]) {
			return mondayFirst(a.days[0]) < mondayFirst(b.days[0])
		}
		return a.start < b.start
	})

	parts := make([]string, 0, len(ordered))
	for _, s := range ordered {
		labels := make([]string, len(s.days))
		for i, d := range s.days {
			labels[i] = vietnameseWeekdayShort[d]
		}
		parts = append(parts, strings.Join(labels, ", ")+" · "+s.start.String()+"–"+s.end.String())
	}
	return strings.Join(parts, "; ")
}

func containsInt(xs []int, x int) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
