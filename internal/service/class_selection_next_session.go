package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// nextSessionLookaheadDays: số ngày tìm buổi học kế tiếp khi suy từ lịch định kỳ, tính từ max(hôm nay, start_date) (đủ cho mọi lịch theo tuần, kể cả vừa nghỉ một tuần).
const nextSessionLookaheadDays = 14

// slotTaken: ô (lịch lặp sc, ngày date) đã có buổi thật trong DB (mọi trạng thái, kể cả đã huỷ): buổi đó thay cho ô lịch lặp,
// nên ô không được suy thêm. Khớp theo schedule_id, hoặc cùng ngày + cùng giờ bắt đầu (buổi tạo tay trùng lịch).
func slotTaken(taken []model.ClassSession, sc model.ClassSchedule, date string) bool {
	for _, t := range taken {
		if t.Date.Format(dateLayout) != date {
			continue
		}
		if (t.ScheduleID != nil && *t.ScheduleID == sc.ID) || string(t.StartTime) == string(sc.StartTime) {
			return true
		}
	}
	return false
}

// earlierSession: buổi sớm hơn theo (ngày, giờ bắt đầu); một bên nil thì trả bên kia.
func earlierSession(a, b *dto.OpenClassNextSession) *dto.OpenClassNextSession {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case b.Date < a.Date || (b.Date == a.Date && b.StartTime < a.StartTime):
		return b
	}
	return a
}

// nextSessionsFor: MỘT luật "buổi học kế tiếp" cho trang khoá, checkout, thông báo xếp lớp: sớm nhất giữa buổi thật chưa huỷ
// (class_sessions) và ô lịch lặp tuần chưa được sinh thành buổi thật, theo giờ VN. Trước đây buổi thật còn ở tương lai thì
// bỏ hẳn lịch lặp nên ngày bị đẩy lùi (vd lớp mới có buổi thật từ 16/12 nhưng lịch lặp thứ Tư đã có ô 09/12).
func (s *ClassSelectionService) nextSessionsFor(ctx context.Context, classes []*model.Class, schedulesBy map[uuid.UUID][]model.ClassSchedule, now time.Time) (map[uuid.UUID]*dto.OpenClassNextSession, error) {
	out := make(map[uuid.UUID]*dto.OpenClassNextSession, len(classes))
	if len(classes) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(classes))
	for i, c := range classes {
		ids[i] = c.ID
	}
	today := now.Format(dateLayout)
	real, err := s.repo.NextSessions(ctx, ids, today, now.Format("15:04"))
	if err != nil {
		return nil, err
	}
	taken, err := s.repo.SessionSlots(ctx, ids, today)
	if err != nil {
		return nil, err
	}
	for _, c := range classes {
		var fromRule *dto.OpenClassNextSession
		if len(schedulesBy[c.ID]) > 0 {
			fromRule = nextSessionFromSchedules(c, schedulesBy[c.ID], now, taken[c.ID])
		}
		var fromReal *dto.OpenClassNextSession
		if se, ok := real[c.ID]; ok {
			fromReal = &dto.OpenClassNextSession{Date: se.Date.Format(dateLayout), StartTime: string(se.StartTime), EndTime: string(se.EndTime)}
		}
		if next := earlierSession(fromReal, fromRule); next != nil {
			out[c.ID] = next
		}
	}
	return out, nil
}

// nextSessionFromSchedules suy buổi học kế tiếp từ lịch định kỳ đang hoạt động: ngày gần nhất khớp thứ mà chưa có buổi
// thật (taken), bắt đầu từ max(hôm nay, start_date của lớp) giờ VN (lớp khai giảng xa vẫn có buổi), nằm trong
// [effective_from, effective_until] của lịch và không quá end_date của lớp. Buổi hôm nay chỉ tính khi chưa quá giờ bắt đầu.
// So sánh theo chuỗi YYYY-MM-DD / HH:MM để không phụ thuộc múi giờ driver gán cho cột DATE. Không có = nil.
func nextSessionFromSchedules(class *model.Class, schedules []model.ClassSchedule, now time.Time, taken []model.ClassSession) *dto.OpenClassNextSession {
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
			if slotTaken(taken, sc, date) {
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
