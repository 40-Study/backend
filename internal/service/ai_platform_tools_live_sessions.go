package service

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

const aiLiveSessionPages = 4 // tối đa 4 trang x 50 buổi của người gọi

// myLiveSessions: buổi học trực tuyến của người gọi trong [from, until), lấy từ đúng danh sách mà trang lịch dùng
// (LivestreamService.GetAll, đã lọc theo người gọi). Buổi đã gắn với một buổi lớp trong thời khoá biểu thì không lặp
// lại ở đây.
func (s *AIPlatformToolService) myLiveSessions(ctx context.Context, actor AIActor, tt *dto.TimetableResponseDTO, from, until time.Time) []map[string]interface{} {
	out := []map[string]interface{}{}
	if s.d.Livestream == nil {
		return out
	}
	onTimetable := map[uuid.UUID]bool{}
	if tt != nil {
		for _, e := range tt.Entries {
			if e.LivestreamSessionID != nil {
				onTimetable[*e.LivestreamSessionID] = true
			}
		}
	}
	var picked []dto.LivestreamResponseDTO
	starts := map[uuid.UUID]time.Time{}
	for page := 1; page <= aiLiveSessionPages; page++ {
		list, err := s.d.Livestream.GetAll(ctx, actor.UserID, actor.IsAdmin(), page, 50, "", nil, nil, nil)
		if err != nil || list == nil {
			break
		}
		for _, live := range list.Data {
			start, ok := aiLiveStart(live)
			if !ok || start.Before(from) || !start.Before(until) || onTimetable[live.ID] || live.Status == "cancelled" {
				continue
			}
			starts[live.ID] = start
			picked = append(picked, live)
		}
		if int64(page*50) >= list.Total {
			break
		}
	}
	sort.SliceStable(picked, func(i, j int) bool { return starts[picked[i].ID].Before(starts[picked[j].ID]) })
	classIDs := make([]string, 0, len(picked))
	for _, live := range picked {
		classIDs = append(classIDs, live.ClassID.String())
	}
	classes := s.classInfo(ctx, classIDs)
	for _, live := range picked {
		start := starts[live.ID].In(vnZone)
		row := map[string]interface{}{"live_session_id": live.ID, "title": aiClip(live.Title, 200), "status": live.Status,
			"date": start.Format(aiToolDateLayout), "weekday": aiWeekdayVN(int(start.Weekday())), "start_time": start.Format("15:04"), "class_id": live.ClassID}
		if end, err := time.Parse(time.RFC3339, aiStrPtr(live.ScheduledEndAt)); err == nil {
			row["end_time"] = end.In(vnZone).Format("15:04")
		}
		if info := classes[live.ClassID.String()]; info != nil {
			row["class_name"] = info.ClassName
			info.addTo(row)
		}
		out = append(out, row)
	}
	return aiCapRows(out, 30)
}

// aiLiveStart: giờ bắt đầu của buổi (giờ đã lên lịch, không có thì giờ thực tế bắt đầu).
func aiLiveStart(live dto.LivestreamResponseDTO) (time.Time, bool) {
	for _, raw := range []*string{live.ScheduledAt, live.StartedAt} {
		if t, err := time.Parse(time.RFC3339, aiStrPtr(raw)); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
