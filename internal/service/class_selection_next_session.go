package service

import (
	"time"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// nextSessionLookaheadDays: số ngày tới tìm buổi học kế tiếp khi suy từ lịch định kỳ (đủ cho mọi lịch theo tuần, kể cả vừa nghỉ một tuần).
const nextSessionLookaheadDays = 14

// sessionAlreadyStarted: buổi hôm nay đã qua giờ bắt đầu (giờ VN) thì không còn là "buổi kế tiếp". Ngày sau luôn chưa bắt đầu.
func sessionAlreadyStarted(se model.ClassSession, now time.Time) bool {
	return se.Date.Format(dateLayout) == now.Format(dateLayout) && string(se.StartTime) < now.Format("15:04")
}

// nextSessionFromSchedules suy buổi học kế tiếp từ lịch định kỳ đang hoạt động khi lớp chưa tạo buổi cụ thể nào: ngày gần nhất
// (từ hôm nay giờ VN) khớp thứ, nằm trong [effective_from, effective_until] của lịch và trong [start_date, end_date] của lớp.
// So sánh theo chuỗi YYYY-MM-DD / HH:MM để không phụ thuộc múi giờ driver gán cho cột DATE. Không có = nil.
func nextSessionFromSchedules(class *model.Class, schedules []model.ClassSchedule, now time.Time) *dto.OpenClassNextSession {
	var best *dto.OpenClassNextSession
	nowHM := now.Format("15:04")
	for d := 0; d <= nextSessionLookaheadDays; d++ {
		day := now.AddDate(0, 0, d)
		date := day.Format(dateLayout)
		if class.StartDate != nil && date < class.StartDate.Format(dateLayout) {
			continue
		}
		if class.EndDate != nil && date > class.EndDate.Format(dateLayout) {
			break
		}
		for _, sc := range schedules {
			if int(day.Weekday()) != sc.DayOfWeek || !sc.IsActive {
				continue
			}
			if date < sc.EffectiveFrom.Format(dateLayout) || (sc.EffectiveUntil != nil && date > sc.EffectiveUntil.Format(dateLayout)) {
				continue
			}
			if d == 0 && string(sc.StartTime) < nowHM {
				continue
			}
			cand := &dto.OpenClassNextSession{Date: date, StartTime: string(sc.StartTime), EndTime: string(sc.EndTime)}
			if best == nil || cand.StartTime < best.StartTime {
				best = cand
			}
		}
		if best != nil { // ngày sớm nhất có buổi; trong ngày đó đã lấy giờ sớm nhất
			return best
		}
	}
	return nil
}
