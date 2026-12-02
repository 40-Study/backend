package seeds

import (
	"fmt"
	"math/rand"
	"strings"
	"time"

	"study.com/v1/internal/model"
)

// demo_scale_sessions.go — buổi học, điểm danh và phiên livestream chữa bài của các lớp.
// Số buổi của mỗi lớp cố định (số tuần x số buổi mỗi tuần); buổi trước hôm nay là completed và có điểm danh,
// từ hôm nay là scheduled — cùng quy ước với seed lớp học demo.

func (w *scaleWorld) buildScaleSessions(classes []*scaleClass) (sessions []model.ClassSession, att []model.SessionAttendance, lives []model.LivestreamSession) {
	r := scaleRand("sessions")
	for _, cl := range classes {
		topics := cl.Course.Topics
		pastIdx := 0
		for k := 0; k < cl.sessionCount(); k++ {
			day := cl.sessionDate(k)
			past := day.Before(w.now)
			sid := scaleID("class_schedule", cl.Key, fmt.Sprint(cl.Sched.Days[k%len(cl.Sched.Days)]))
			row := model.ClassSession{ScheduleID: &sid, BaseModel: model.BaseModel{ID: scaleID("class_session", cl.Key, fmt.Sprint(k+1)), CreatedAt: cl.First.AddDate(0, 0, -14), UpdatedAt: day},
				ClassID: cl.ID, SessionNumber: k + 1, Date: day, StartTime: cl.Sched.Start, EndTime: cl.Sched.End, Status: model.SessionScheduled,
				Topic: ptr(fmt.Sprintf("Buổi %d: %s", k+1, strings.TrimPrefix(topics[k%len(topics)], "Bài đọc: ")))}
			row.CreatedAt = minTime(row.CreatedAt, w.now)
			if past {
				row.Status, row.Notes = model.SessionCompleted, ptr("Đã hoàn thành nội dung buổi học, bài tập về nhà xem trên hệ thống.")
				pastIdx++
				if pastIdx == 2 || pastIdx == 5 {
					live := w.newScaleLive(cl, pastIdx/3, day, row.Topic)
					lives = append(lives, live)
					cl.Lives = append(cl.Lives, live)
					row.LivestreamSessionID = &live.ID
				}
				att = append(att, w.scaleAttendance(r, cl, row, k)...)
			}
			sessions = append(sessions, row)
		}
	}
	return sessions, att, lives
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (w *scaleWorld) newScaleLive(cl *scaleClass, n int, day time.Time, topic *string) model.LivestreamSession {
	at, _ := cl.Sched.End.On(day, seedZone)
	start, _ := cl.Sched.Start.On(day, seedZone)
	ended := at.Add(30 * time.Minute)
	live := model.LivestreamSession{Title: "Live chữa bài - " + strings.TrimPrefix(*topic, "Buổi "), Description: ptr("Chữa bài tập tuần này và giải đáp thắc mắc của lớp."),
		HostID: cl.Teacher.User.ID, ClassID: cl.ID, CourseID: &cl.Course.ID, RoomName: fmt.Sprintf("scale-%s-live-%d", cl.Key, n+1),
		Status: model.LivestreamStatusEnded, StartedAt: &start, EndedAt: &ended, ScheduledAt: &start, MaxViewers: 100, IsRecorded: true,
		Settings: model.LivestreamSettings{IsChatEnabled: true, IsQAEnabled: true, IsWhiteboardEnabled: true, IsScreenShareEnabled: true}}
	live.ID, live.CreatedAt, live.UpdatedAt = scaleID("livestream", cl.Key, fmt.Sprint(n)), start.AddDate(0, 0, -3), ended
	return live
}

// scaleAttendance: điểm danh mọi học viên đã vào lớp trước buổi; người đã nghỉ học (dropped) chỉ đi 40% số buổi đầu.
func (w *scaleWorld) scaleAttendance(r *rand.Rand, cl *scaleClass, s model.ClassSession, k int) []model.SessionAttendance {
	var out []model.SessionAttendance
	startAt, _ := s.StartTime.On(s.Date, seedZone)
	endAt, _ := s.EndTime.On(s.Date, seedZone)
	for i, e := range cl.Students {
		if e.At.After(endAt) || (cl.Status == "archived" && i%11 == 3 && k > cl.sessionCount()*4/10) {
			continue
		}
		status, late, note := model.AttendancePresent, 0, ""
		switch x := r.Float64(); {
		case x < 0.06:
			status, note = model.AttendanceAbsent, "Vắng không báo trước"
		case x < 0.10:
			status, note = model.AttendanceExcused, "Xin nghỉ có phép, đã báo giáo viên"
		case x < 0.18:
			status, late = model.AttendanceLate, scaleBetween(r, 3, 20)
		}
		a := model.SessionAttendance{ID: scaleID("attendance", cl.Key, fmt.Sprint(s.SessionNumber), e.Student.User.Email), SessionID: s.ID,
			StudentID: e.Student.User.ID, Status: status, ExpectedTime: ptr(cl.Sched.Start), LateMinutes: late, Location: ptr("online"),
			VerifiedBy: &cl.Teacher.User.ID, CreatedAt: endAt, UpdatedAt: endAt}
		if note != "" {
			a.Note = ptr(note)
		}
		if status == model.AttendancePresent || status == model.AttendanceLate {
			in := startAt.Add(time.Duration(late) * time.Minute)
			a.CheckInTime, a.CheckOutTime = &in, &endAt
		}
		out = append(out, a)
	}
	return out
}

func (w *scaleWorld) insertScaleSessions(t *scaleTx) error {
	sessions, att, lives := w.sessions, w.attendance, w.lives
	for _, step := range []func() error{
		func() error { return scaleInsert(t, "livestream_sessions", lives) },
		func() error { return scaleInsert(t, "class_sessions", sessions) },
		func() error { return scaleInsert(t, "session_attendances", att) },
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}
