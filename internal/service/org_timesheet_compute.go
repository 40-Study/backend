package service

// org_timesheet_compute.go: tính số liệu công từ dữ liệu buổi học và đồng bộ vào org_timesheets.
//
// Nguồn: class_sessions (buổi đã dạy của lớp tổ chức, tính cho NGƯỜI DẠY THẬT: người dạy thay chứ không phải giảng viên gốc),
// session_attendances (buổi đã có điểm danh), livestream_sessions (livestream đã kết thúc do người đó host). Đồng bộ idempotent:
// chạy lại với dữ liệu không đổi thì không ghi gì; dữ liệu đổi thì số liệu cập nhật và dòng về nháp (xác nhận / duyệt cũ không
// còn đúng với số liệu mới).

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// tsCounts: số liệu công của một giảng viên trong một tháng.
type tsCounts struct {
	Sessions, Substitute, Minutes, Attendance, LiveSessions, LiveMinutes int
}

func (c tsCounts) matches(t *model.OrgTimesheet) bool {
	return t.SessionsCount == c.Sessions && t.SubstituteSessions == c.Substitute && t.TaughtMinutes == c.Minutes &&
		t.AttendanceSessions == c.Attendance && t.LiveSessions == c.LiveSessions && t.LiveMinutes == c.LiveMinutes
}

func (c tsCounts) applyTo(t *model.OrgTimesheet) {
	t.SessionsCount, t.SubstituteSessions, t.TaughtMinutes = c.Sessions, c.Substitute, c.Minutes
	t.AttendanceSessions, t.LiveSessions, t.LiveMinutes = c.Attendance, c.LiveSessions, c.LiveMinutes
}

// computeCounts: số liệu công theo từng giảng viên trong tháng (teacher != nil: chỉ người đó) và các buổi tạo nên số liệu.
func computeCounts(ctx context.Context, repo *repository.OrgTimesheetRepository, orgID uuid.UUID, month, now time.Time,
	teacher *uuid.UUID) (map[uuid.UUID]*tsCounts, []repository.OrgTimesheetSessionRow, error) {
	to := month.AddDate(0, 1, 0)
	sessions, err := repo.Sessions(ctx, orgID, month, to, now, teacher)
	if err != nil {
		return nil, nil, err
	}
	live, err := repo.LiveByHost(ctx, orgID, month, to, teacher)
	if err != nil {
		return nil, nil, err
	}
	out := map[uuid.UUID]*tsCounts{}
	at := func(id uuid.UUID) *tsCounts {
		if out[id] == nil {
			out[id] = &tsCounts{}
		}
		return out[id]
	}
	for _, s := range sessions {
		if s.TeacherID == nil {
			continue
		}
		c := at(*s.TeacherID)
		c.Sessions++
		c.Minutes += s.Minutes
		if s.IsSubstitute {
			c.Substitute++
		}
		if s.AttendanceRecorded {
			c.Attendance++
		}
	}
	for _, l := range live {
		c := at(l.HostID)
		c.LiveSessions, c.LiveMinutes = l.Sessions, l.Minutes
	}
	return out, sessions, nil
}

// syncRow: đưa dòng bảng công của (tổ chức, giảng viên, tháng) về đúng số liệu c. Chưa có dòng thì tạo (nháp). Có dòng mà số
// liệu khác thì cập nhật và về nháp. Giống thì không đụng (changed = false, status giữ nguyên).
func syncRow(ctx context.Context, repo *repository.OrgTimesheetRepository, orgID, teacherID uuid.UUID, month time.Time, c tsCounts) (row *model.OrgTimesheet, changed bool, err error) {
	row, err = repo.Get(ctx, orgID, teacherID, month)
	if err != nil {
		return nil, false, err
	}
	if row == nil {
		row = &model.OrgTimesheet{OrganizationID: orgID, TeacherID: teacherID, Month: month, Status: model.OrgTimesheetDraft}
		c.applyTo(row)
		return row, true, repo.Create(ctx, row)
	}
	if c.matches(row) {
		return row, false, nil
	}
	c.applyTo(row)
	row.Status, row.ConfirmedAt, row.ApprovedAt, row.ApprovedBy = model.OrgTimesheetDraft, nil, nil, nil
	return row, true, repo.Save(ctx, row)
}

// syncMonth: đồng bộ cả tháng: mọi giảng viên có buổi dạy / livestream, và mọi giảng viên đã có dòng (số liệu về 0 nếu hết buổi).
// keepApproved = true (khoá tháng): dòng ĐÃ duyệt giữ nguyên số liệu và người duyệt, không bị sinh lại kéo về nháp rồi duyệt đè.
func syncMonth(ctx context.Context, repo *repository.OrgTimesheetRepository, orgID uuid.UUID, month, now time.Time, keepApproved bool) error {
	counts, _, err := computeCounts(ctx, repo, orgID, month, now, nil)
	if err != nil {
		return err
	}
	existing, err := repo.Rows(ctx, orgID, month, nil)
	if err != nil {
		return err
	}
	approved := map[uuid.UUID]bool{}
	for _, e := range existing {
		if keepApproved && e.Status == model.OrgTimesheetApproved {
			approved[e.TeacherID] = true
			continue
		}
		if counts[e.TeacherID] == nil {
			counts[e.TeacherID] = &tsCounts{}
		}
	}
	for teacherID, c := range counts {
		if approved[teacherID] {
			continue
		}
		if _, _, err := syncRow(ctx, repo, orgID, teacherID, month, *c); err != nil {
			return err
		}
	}
	return nil
}
