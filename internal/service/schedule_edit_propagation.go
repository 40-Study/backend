package service

// schedule_edit_propagation.go: sửa/xoá lịch tuần (class_schedules) lan sang các buổi đã sinh từ nó (class_sessions.schedule_id).
//
// Buổi được lan tới khi: chưa tới giờ bắt đầu (giờ Việt Nam), còn "scheduled", chưa có điểm danh, không phải buổi bù, và chưa ai
// sửa riêng (ngày/giờ vẫn khớp đúng luật cũ của lịch: model không có cờ "đã sửa", nên buổi nào đã bị dời tay thì không còn khớp).
// Buổi đã qua, đang/đã diễn ra, đã huỷ, đã điểm danh, buổi bù, buổi đã sửa riêng không bao giờ bị đụng tới.
//
// Với mỗi buổi được lan tới: buổi dời sang thứ/giờ mới TRONG CÙNG TUẦN (thứ hai tới chủ nhật), nên thứ tự bài học và giảng viên dạy
// thay giữ nguyên; buổi mà ngày mới rơi ngoài [effective_from, effective_until] bị xoá; ngày mới đã qua giờ bắt đầu thì buổi được
// để nguyên (tuần này vẫn học theo lịch cũ, luật mới áp từ tuần sau). Tuần nằm giữa buổi đầu và buổi cuối đã sinh mà hoàn toàn mới
// được luật phủ tới thì sinh thêm buổi. Tất cả trong MỘT transaction dưới khoá tạo buổi của lớp; buổi mới/dời trùng giờ thì cả lần
// sửa bị từ chối (409) kèm danh sách ngày, không buổi nào đổi.
//
// Lịch "Xác nhận lịch" (materialized) và lịch tạo tay dùng chung đường này. Buổi của lịch tạo tay chưa sinh thì thời khoá biểu vẫn vẽ
// theo luật mới như trước, nên không cần sinh sẵn.

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

var weekdayLabelsVN = [7]string{"Chủ nhật", "Thứ hai", "Thứ ba", "Thứ tư", "Thứ năm", "Thứ sáu", "Thứ bảy"}

// scheduleRule: phần của lịch tuần quyết định các buổi nó sinh ra.
type scheduleRule struct {
	day        int
	start, end model.TimeOfDay
	from       time.Time
	until      *time.Time
	active     bool
}

func ruleOf(sch *model.ClassSchedule) scheduleRule {
	r := scheduleRule{day: sch.DayOfWeek, start: sch.StartTime, end: sch.EndTime, from: dateOnly(sch.EffectiveFrom), active: sch.IsActive}
	if sch.EffectiveUntil != nil {
		u := dateOnly(*sch.EffectiveUntil)
		r.until = &u
	}
	return r
}

// sameOccurrences: hai luật sinh đúng cùng tập buổi (phòng không tính: phòng nằm ở lịch, buổi chỉ đọc lại).
func (r scheduleRule) sameOccurrences(o scheduleRule) bool {
	if r.day != o.day || r.start != o.start || r.end != o.end || r.active != o.active || !r.from.Equal(o.from) {
		return false
	}
	if (r.until == nil) != (o.until == nil) {
		return false
	}
	return r.until == nil || r.until.Equal(*o.until)
}

// covers: ngày d nằm trong [effective_from, effective_until] (không xét thứ).
func (r scheduleRule) covers(d time.Time) bool {
	return !d.Before(r.from) && (r.until == nil || !d.After(*r.until))
}

func (r scheduleRule) label() string {
	return fmt.Sprintf("%s %s-%s", weekdayLabelsVN[r.day], r.start, r.end)
}

func dateOnly(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// mondayOf: thứ hai của tuần chứa d (tuần thứ hai tới chủ nhật).
func mondayOf(d time.Time) time.Time {
	return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
}

// dateInWeekOf: ngày có thứ weekday (0 = chủ nhật) trong cùng tuần với d.
func dateInWeekOf(d time.Time, weekday int) time.Time {
	return mondayOf(d).AddDate(0, 0, (weekday+6)%7)
}

// schedulePropagation: kết quả lan truyền, để báo người trong lớp và đồng bộ phòng live sau khi commit.
type schedulePropagation struct {
	moved   []model.ClassSession
	created []model.ClassSession
	deleted []uuid.UUID
}

func (p *schedulePropagation) changed() bool {
	return p != nil && len(p.moved)+len(p.created)+len(p.deleted) > 0
}

// touchedIDs: buổi bị đổi (dời, thêm, xoá), để tìm giảng viên dạy thay cần báo.
func (p *schedulePropagation) touchedIDs() []uuid.UUID {
	ids := append([]uuid.UUID{}, p.deleted...)
	for i := range p.moved {
		ids = append(ids, p.moved[i].ID)
	}
	for i := range p.created {
		ids = append(ids, p.created[i].ID)
	}
	return ids
}

// scheduleChangeConflict: 409 liệt kê các ngày buổi mới/dời trùng giờ; không buổi nào đã đổi.
func scheduleChangeConflict(dates []time.Time) error {
	sort.Slice(dates, func(i, j int) bool { return dates[i].Before(dates[j]) })
	shown := make([]string, 0, len(dates))
	iso := make([]string, 0, len(dates))
	for i, d := range dates {
		if i > 0 && d.Equal(dates[i-1]) {
			continue
		}
		shown = append(shown, d.Format("02/01/2006"))
		iso = append(iso, d.Format(dateLayout))
	}
	msg := "Không thể đổi lịch vì các buổi ngày " + strings.Join(shown, ", ") +
		" sẽ trùng giờ với một buổi khác của lớp này, của giảng viên lớp hoặc phòng học. Chưa có buổi nào bị thay đổi."
	return apperr.ConflictCode("SCHEDULE_CHANGE_CONFLICT", msg).WithFields(map[string]any{"conflict_dates": iso})
}

// scheduleTeacherOverlapConflict: 409 khi lịch mới/sửa trùng lịch tuần của lớp khác mà giảng viên cũng dạy.
func scheduleTeacherOverlapConflict(overlaps []repository.TeacherScheduleOverlap) error {
	details := make([]string, 0, len(overlaps))
	conflicts := make([]dto.ScheduleOverlapWarningDTO, 0, len(overlaps))
	for _, o := range overlaps {
		details = append(details, fmt.Sprintf("%s (%s %s-%s)", o.ClassName, weekdayLabelsVN[o.DayOfWeek], o.StartTime, o.EndTime))
		conflicts = append(conflicts, dto.ScheduleOverlapWarningDTO{ClassID: o.ClassID, ClassName: o.ClassName, Weekday: o.DayOfWeek,
			StartTime: o.StartTime.String(), EndTime: o.EndTime.String()})
	}
	msg := "Lịch trùng giờ với lịch tuần của lớp khác mà giảng viên cũng dạy: " + strings.Join(details, "; ") + ". Hãy chọn giờ khác."
	return apperr.ConflictCode("SCHEDULE_TEACHER_OVERLAP", msg).WithFields(map[string]any{"conflicts": conflicts})
}

// ensureNoTeacherOverlap chặn lịch tuần trùng thứ + giờ + khoảng hiệu lực với lịch tuần đang hoạt động của lớp khác cùng giảng viên
// (cùng quy tắc "một giảng viên không dạy hai nơi cùng lúc" của buổi học). Chạy trên kết nối của ctx.
func (s *ScheduleService) ensureNoTeacherOverlap(ctx context.Context, sch *model.ClassSchedule) error {
	overlaps, err := s.repo.FindTeacherScheduleOverlaps(ctx, sch)
	if err != nil {
		return err
	}
	if len(overlaps) > 0 {
		return scheduleTeacherOverlapConflict(overlaps)
	}
	return nil
}

// isSlotConflict: lỗi do buổi trùng giờ hoặc trùng phòng (đều là 409 của buổi), khác lỗi hạ tầng.
func isSlotConflict(err error) bool {
	var known *apperr.KnownError
	return errors.Is(err, ErrSessionOverlap) || (errors.As(err, &known) && known.Status == 409)
}

// propagateScheduleEdit áp việc đổi luật của lịch lên các buổi đã sinh (mô tả đầu file). removed = lịch bị xoá: mọi buổi được
// lan tới đều bị xoá. Chỉ gọi trong RunInClassSessionLock; lịch (đã ghi luật mới) và buổi cùng nằm trong transaction của txCtx.
func (s *ScheduleService) propagateScheduleEdit(txCtx context.Context, schedule *model.ClassSchedule, old scheduleRule, removed bool, now time.Time) (*schedulePropagation, error) {
	out := &schedulePropagation{}
	all, err := s.repo.SessionsOfScheduleForUpdate(txCtx, schedule.ID)
	if err != nil || len(all) == 0 {
		return out, err
	}
	cur := ruleOf(schedule)

	// Buổi đủ điều kiện (chỉ chưa có điểm danh được xét ở dưới, một truy vấn cho cả lô).
	var pool []int
	var ids []uuid.UUID
	for i := range all {
		sess := &all[i]
		day := dateOnly(sess.Date)
		if sess.Status != model.SessionScheduled || sess.MakeupForSessionID != nil ||
			int(day.Weekday()) != old.day || sess.StartTime != old.start || sess.EndTime != old.end {
			continue
		}
		start, err := sess.StartTime.On(day, sessionDayZone)
		if err != nil {
			return nil, err
		}
		if !start.After(now) {
			continue
		}
		pool = append(pool, i)
		ids = append(ids, sess.ID)
	}
	attended, err := s.repo.SessionIDsWithAttendance(txCtx, ids)
	if err != nil {
		return nil, err
	}
	requested, err := s.repo.SessionIDsWithLeaveOrAbsenceRequests(txCtx, ids)
	if err != nil {
		return nil, err
	}
	roomCls, err := s.roomClass(txCtx, schedule.ClassID, false)
	if err != nil {
		return nil, err
	}

	// finalDay: ngày của từng buổi sau khi dời (để sinh thêm không chồng lên tuần đã có buổi).
	finalDay := make(map[uuid.UUID]time.Time, len(all))
	for i := range all {
		finalDay[all[i].ID] = dateOnly(all[i].Date)
	}
	var conflicts []time.Time
	var toDelete []uuid.UUID
	for _, i := range pool {
		sess := &all[i]
		if attended[sess.ID] {
			continue
		}
		// Xoá buổi còn dính dữ liệu khác (phòng live đã gắn, đơn xin nghỉ) sẽ làm chúng mồ côi: để nguyên buổi đó.
		deletable := sess.LivestreamSessionID == nil && !requested[sess.ID]
		day := dateOnly(sess.Date)
		target := dateInWeekOf(day, cur.day)
		if removed || !cur.covers(target) {
			if deletable {
				toDelete = append(toDelete, sess.ID)
				delete(finalDay, sess.ID)
			}
			continue
		}
		newStart, err := cur.start.On(target, sessionDayZone)
		if err != nil {
			return nil, err
		}
		if !newStart.After(now) || (target.Equal(day) && sess.StartTime == cur.start && sess.EndTime == cur.end) {
			continue
		}
		moved := *sess
		moved.Date, moved.StartTime, moved.EndTime = target, cur.start, cur.end
		if err := s.ensureScheduledSlot(txCtx, roomCls, &moved, &moved.ID); err != nil {
			if !isSlotConflict(err) {
				return nil, err
			}
			conflicts = append(conflicts, target)
			continue
		}
		if err := s.repo.UpdateSession(txCtx, &moved, "date", "start_time", "end_time"); err != nil {
			return nil, err
		}
		finalDay[sess.ID] = target
		out.moved = append(out.moved, moved)
	}

	if !removed && cur.active {
		created, clash, err := s.createMissingOccurrences(txCtx, schedule, old, cur, all, finalDay, roomCls, now)
		if err != nil {
			return nil, err
		}
		out.created = created
		conflicts = append(conflicts, clash...)
	}
	if len(conflicts) > 0 {
		return nil, scheduleChangeConflict(conflicts)
	}
	if err := s.repo.DeleteSessionsByIDs(txCtx, toDelete); err != nil {
		return nil, err
	}
	out.deleted = toDelete
	return out, nil
}

// ensureScheduledSlot: cùng luật giờ như sinh buổi hàng loạt (không trùng buổi khác của lớp/giảng viên lớp) cộng trùng phòng.
func (s *ScheduleService) ensureScheduledSlot(txCtx context.Context, roomCls *model.Class, sess *model.ClassSession, excludeID *uuid.UUID) error {
	if err := s.ensureSessionSlotFree(txCtx, sess.ClassID, sess.Date, sess.StartTime, sess.EndTime, excludeID); err != nil {
		return err
	}
	return guardSessionRoom(txCtx, s.rooms, roomCls, sess, excludeID, false)
}

// createMissingOccurrences sinh buổi cho các tuần nằm giữa buổi đầu và buổi cuối đã sinh của lịch mà luật cũ KHÔNG phủ tới và luật
// mới phủ tới (vd. mở rộng effective_from về trước), chưa có buổi nào của lịch trong tuần đó, và chưa qua giờ bắt đầu. Tuần luật
// cũ đã phủ mà không có buổi là cố ý (buổi đã huỷ/dời đi), không sinh lại.
func (s *ScheduleService) createMissingOccurrences(txCtx context.Context, schedule *model.ClassSchedule, old, cur scheduleRule,
	all []model.ClassSession, finalDay map[uuid.UUID]time.Time, roomCls *model.Class, now time.Time) ([]model.ClassSession, []time.Time, error) {
	weeks := make(map[string]bool, len(finalDay))
	first, last := dateOnly(all[0].Date), dateOnly(all[0].Date)
	for _, d := range finalDay {
		weeks[mondayOf(d).Format(dateLayout)] = true
	}
	for i := range all {
		d := dateOnly(all[i].Date)
		if d.Before(first) {
			first = d
		}
		if d.After(last) {
			last = d
		}
	}
	var created []model.ClassSession
	var conflicts []time.Time
	for week := mondayOf(first); !week.After(last); week = week.AddDate(0, 0, 7) {
		target := dateInWeekOf(week, cur.day)
		if weeks[week.Format(dateLayout)] || !cur.covers(target) {
			continue
		}
		if old.covers(dateInWeekOf(week, old.day)) {
			continue
		}
		start, err := cur.start.On(target, sessionDayZone)
		if err != nil {
			return nil, nil, err
		}
		if !start.After(now) {
			continue
		}
		sess := model.ClassSession{ClassID: schedule.ClassID, ScheduleID: &schedule.ID, Date: target, StartTime: cur.start, EndTime: cur.end,
			Status: model.SessionScheduled}
		if err := s.ensureScheduledSlot(txCtx, roomCls, &sess, nil); err != nil {
			if !isSlotConflict(err) {
				return nil, nil, err
			}
			conflicts = append(conflicts, target)
			continue
		}
		if err := s.repo.CreateNumberedSessionInTx(txCtx, &sess); err != nil {
			return nil, nil, err
		}
		created = append(created, sess)
	}
	return created, conflicts, nil
}

// afterSchedulePropagation: việc sau commit — xoá cache, đồng bộ phòng live của buổi bị dời, báo người trong lớp. rule nil = lịch bị xoá.
func (s *ScheduleService) afterSchedulePropagation(ctx context.Context, schedule *model.ClassSchedule, rule *scheduleRule, actorID uuid.UUID, res *schedulePropagation) {
	s.invalidateScheduleCache(ctx, schedule.ClassID)
	if !res.changed() {
		return
	}
	s.invalidateSessionCache(ctx, schedule.ClassID)
	for i := range res.moved {
		s.syncLiveRoom(ctx, &res.moved[i])
	}
	className := schedule.Class.Name
	if className == "" {
		if c, err := s.classRepo.GetByID(ctx, schedule.ClassID); err == nil && c != nil {
			className = c.Name
		}
	}
	var parts []string
	if len(res.moved) > 0 {
		parts = append(parts, fmt.Sprintf("đã dời %d buổi sắp tới", len(res.moved)))
	}
	if len(res.created) > 0 {
		parts = append(parts, fmt.Sprintf("thêm %d buổi", len(res.created)))
	}
	if len(res.deleted) > 0 {
		parts = append(parts, fmt.Sprintf("bỏ %d buổi", len(res.deleted)))
	}
	content := fmt.Sprintf("Lớp %s: lịch học hằng tuần đã thay đổi", className)
	if rule != nil {
		content += ", lịch mới " + rule.label()
	}
	content += " (" + strings.Join(parts, ", ") + ")."
	s.notifyClassScheduleAudience(ctx, schedule.ClassID, schedule.ID, actorID, res.touchedIDs(), "Lịch học đã thay đổi", content)
}
