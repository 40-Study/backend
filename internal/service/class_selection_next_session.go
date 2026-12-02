package service

import (
	"time"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// nextSessionLookaheadDays: số ngày tìm buổi học kế tiếp khi suy từ lịch định kỳ, tính từ max(hôm nay, start_date) (đủ cho mọi lịch theo tuần, kể cả vừa nghỉ một tuần).
const nextSessionLookaheadDays = 14

// nextSessionFromSchedules suy buổi học kế tiếp từ lịch định kỳ đang hoạt động khi lớp chưa có buổi cụ thể nào còn ở tương lai: ngày
// gần nhất khớp thứ, bắt đầu từ max(hôm nay, start_date của lớp) giờ VN (lớp khai giảng xa vẫn có buổi), nằm trong
// [effective_from, effective_until] của lịch và không quá end_date của lớp. Buổi hôm nay chỉ tính khi chưa quá giờ bắt đầu.
// So sánh theo chuỗi YYYY-MM-DD / HH:MM để không phụ thuộc múi giờ driver gán cho cột DATE. Không có = nil.
func nextSessionFromSchedules(class *model.Class, schedules []model.ClassSchedule, now time.Time) *dto.OpenClassNextSession {
	var best *dto.OpenClassNextSession
	nowHM := now.Format("15:04")
	today := now.Format(dateLayout)
	base := now
	if class.StartDate != nil && class.StartDate.Format(dateLayout) > today {
		sd := class.StartDate
		base = time.Date(sd.Year(), sd.Month(), sd.Day(), 0, 0, 0, 0, vnZone)
	}
	for d := 0; d <= nextSessionLookaheadDays; d++ {
		day := base.AddDate(0, 0, d)
		date := day.Format(dateLayout)
		if class.EndDate != nil && date > class.EndDate.Format(dateLayout) {
			break
		}
		for _, sc := range schedules {
			// Lịch của "Xác nhận lịch" (materialized): buổi thật đã có sẵn, hết buổi là hết lớp, không suy thêm buổi từ lịch lặp.
			if int(day.Weekday()) != sc.DayOfWeek || !sc.IsActive || sc.Materialized {
				continue
			}
			if date < sc.EffectiveFrom.Format(dateLayout) || (sc.EffectiveUntil != nil && date > sc.EffectiveUntil.Format(dateLayout)) {
				continue
			}
			if date == today && string(sc.StartTime) < nowHM {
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
