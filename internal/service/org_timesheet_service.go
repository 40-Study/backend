package service

// org_timesheet_service.go: bảng công theo tháng. Luồng: tổ chức sinh bảng công (ORG_TIMESHEETS_APPROVE) -> giảng viên
// xem và xác nhận bảng của CHÍNH mình -> tổ chức duyệt từng dòng đã xác nhận và khoá tháng. Tháng đã khoá bất biến: sinh lại,
// xác nhận, duyệt đều 409 TIMESHEET_LOCKED. Mọi thao tác ghi cùng (tổ chức, tháng) nối đuôi nhau bằng khoá advisory.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type OrgTimesheetService struct {
	repo   *repository.OrgTimesheetRepository
	access orgTimesheetAccess
	now    func() time.Time
}

func NewOrgTimesheetService(repo *repository.OrgTimesheetRepository, orgs orgMemberLookup, authz ClassAuthorizer) *OrgTimesheetService {
	return &OrgTimesheetService{repo: repo, access: orgTimesheetAccess{orgs: orgs, authz: authz}, now: time.Now}
}

// parseTimesheetMonth: "YYYY-MM" -> ngày đầu tháng 00:00 UTC.
func parseTimesheetMonth(s string) (time.Time, error) {
	m, err := time.Parse("2006-01", s)
	if err != nil {
		return time.Time{}, ErrOrgTimesheetBadMonth
	}
	return m, nil
}

// currentMonth: ngày đầu của tháng hiện tại theo lịch VN.
func currentTimesheetMonth(now time.Time) time.Time {
	t := orgToday(now)
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func (s *OrgTimesheetService) parseNotFuture(monthStr string) (time.Time, error) {
	month, err := parseTimesheetMonth(monthStr)
	if err != nil {
		return time.Time{}, err
	}
	if month.After(currentTimesheetMonth(s.now())) {
		return time.Time{}, ErrOrgTimesheetFutureMonth
	}
	return month, nil
}

func (s *OrgTimesheetService) monthDTO(ctx context.Context, repo *repository.OrgTimesheetRepository, orgID uuid.UUID, month time.Time) (*dto.OrgTimesheetMonthResponse, error) {
	rows, err := repo.Rows(ctx, orgID, month, nil)
	if err != nil {
		return nil, err
	}
	locked, err := repo.LockedMonth(ctx, orgID, month)
	if err != nil {
		return nil, err
	}
	out := &dto.OrgTimesheetMonthResponse{Month: month.Format("2006-01"), Locked: locked != nil, Items: make([]dto.OrgTimesheetResponse, len(rows))}
	if locked != nil {
		at := locked.LockedAt
		out.LockedAt = &at
	}
	for i := range rows {
		out.Items[i] = timesheetToDTO(rows[i].OrgTimesheet, rows[i].TeacherName)
	}
	return out, nil
}

func timesheetToDTO(t model.OrgTimesheet, teacherName string) dto.OrgTimesheetResponse {
	id := t.ID
	return dto.OrgTimesheetResponse{
		ID: &id, OrganizationID: t.OrganizationID, TeacherID: t.TeacherID, TeacherName: teacherName, Month: t.Month.Format("2006-01"),
		SessionsCount: t.SessionsCount, SubstituteSessions: t.SubstituteSessions, TaughtMinutes: t.TaughtMinutes,
		AttendanceSessions: t.AttendanceSessions, LiveSessions: t.LiveSessions, LiveMinutes: t.LiveMinutes,
		Status: t.Status, Persisted: true, ConfirmedAt: t.ConfirmedAt, ApprovedAt: t.ApprovedAt,
	}
}

// ListMonth: bảng công đã sinh của tổ chức trong tháng (chưa sinh thì danh sách rỗng).
func (s *OrgTimesheetService) ListMonth(ctx context.Context, actor OrgActor, orgID uuid.UUID, monthStr string) (*dto.OrgTimesheetMonthResponse, error) {
	if err := s.access.require(ctx, actor, orgID, orgTimesheetReadPerms, false); err != nil {
		return nil, err
	}
	month, err := parseTimesheetMonth(monthStr)
	if err != nil {
		return nil, err
	}
	out, err := s.monthDTO(ctx, s.repo, orgID, month)
	if err == nil {
		out.FeeLocked = orgPartnerLocked(ctx, orgID)
	}
	return out, err
}

// Generate: sinh / sinh lại bảng công của tháng từ buổi học. Idempotent, và 409 TIMESHEET_LOCKED khi tháng đã khoá.
func (s *OrgTimesheetService) Generate(ctx context.Context, actor OrgActor, orgID uuid.UUID, monthStr string) (*dto.OrgTimesheetMonthResponse, error) {
	if err := s.access.require(ctx, actor, orgID, orgTimesheetWritePerms, true); err != nil {
		return nil, err
	}
	month, err := s.parseNotFuture(monthStr)
	if err != nil {
		return nil, err
	}
	var out *dto.OrgTimesheetMonthResponse
	err = s.repo.InMonthLock(ctx, orgID, month, func(tx *repository.OrgTimesheetRepository) error {
		if locked, err := tx.LockedMonth(ctx, orgID, month); err != nil || locked != nil {
			if err == nil {
				err = ErrOrgTimesheetLocked
			}
			return err
		}
		if err := syncMonth(ctx, tx, orgID, month, s.now(), false); err != nil {
			return err
		}
		out, err = s.monthDTO(ctx, tx, orgID, month)
		return err
	})
	return out, err
}

// Sessions: các buổi tạo nên số liệu công của một giảng viên trong tháng (đối chiếu), tính tại thời điểm gọi.
func (s *OrgTimesheetService) Sessions(ctx context.Context, actor OrgActor, orgID, teacherID uuid.UUID, monthStr string) ([]dto.OrgTimesheetSessionItem, error) {
	if err := s.access.require(ctx, actor, orgID, orgTimesheetReadPerms, false); err != nil {
		return nil, err
	}
	month, err := parseTimesheetMonth(monthStr)
	if err != nil {
		return nil, err
	}
	return s.sessionItems(ctx, orgID, month, teacherID)
}

func (s *OrgTimesheetService) sessionItems(ctx context.Context, orgID uuid.UUID, month time.Time, teacherID uuid.UUID) ([]dto.OrgTimesheetSessionItem, error) {
	_, rows, err := computeCounts(ctx, s.repo, orgID, month, s.now(), &teacherID)
	if err != nil {
		return nil, err
	}
	items := make([]dto.OrgTimesheetSessionItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, dto.OrgTimesheetSessionItem{
			SessionID: r.SessionID, ClassID: r.ClassID, ClassName: r.ClassName, Date: formatOrgDate(r.Date),
			StartTime: r.StartTime, EndTime: r.EndTime, Minutes: r.Minutes, IsSubstitute: r.IsSubstitute, AttendanceRecorded: r.AttendanceRecorded,
		})
	}
	return items, nil
}

// Approve: duyệt dòng bảng công ĐÃ xác nhận của một giảng viên. Số liệu được tính lại ngay trước khi duyệt: nếu khác với số liệu
// giảng viên đã xác nhận thì dòng về nháp (đã ghi) và trả 409 TIMESHEET_CHANGED, không bao giờ duyệt số liệu cũ. Duyệt lại dòng
// đã duyệt không đổi gì.
func (s *OrgTimesheetService) Approve(ctx context.Context, actor OrgActor, orgID, teacherID uuid.UUID, monthStr string) (*dto.OrgTimesheetResponse, error) {
	if err := s.access.require(ctx, actor, orgID, orgTimesheetWritePerms, true); err != nil {
		return nil, err
	}
	month, err := parseTimesheetMonth(monthStr)
	if err != nil {
		return nil, err
	}
	var out *dto.OrgTimesheetResponse
	var stale bool
	err = s.repo.InMonthLock(ctx, orgID, month, func(tx *repository.OrgTimesheetRepository) error {
		if locked, err := tx.LockedMonth(ctx, orgID, month); err != nil || locked != nil {
			if err == nil {
				err = ErrOrgTimesheetLocked
			}
			return err
		}
		row, err := tx.Get(ctx, orgID, teacherID, month)
		if err != nil {
			return err
		}
		if row == nil {
			return ErrOrgTimesheetNotFound
		}
		if row.Status == model.OrgTimesheetApproved {
			out = s.rowDTO(ctx, tx, *row)
			return nil
		}
		if row.Status != model.OrgTimesheetConfirmed {
			return ErrOrgTimesheetNotConfirmed
		}
		counts, _, err := computeCounts(ctx, tx, orgID, month, s.now(), &teacherID)
		if err != nil {
			return err
		}
		c := tsCounts{}
		if v := counts[teacherID]; v != nil {
			c = *v
		}
		if !c.matches(row) {
			// Ghi lại số liệu mới (về nháp) rồi báo; giao dịch commit vì trả nil, lỗi trả ra sau.
			if _, _, err := syncRow(ctx, tx, orgID, teacherID, month, c); err != nil {
				return err
			}
			stale = true
			return nil
		}
		now := s.now()
		row.Status, row.ApprovedAt, row.ApprovedBy = model.OrgTimesheetApproved, &now, &actor.UserID
		if err := tx.Save(ctx, row); err != nil {
			return err
		}
		out = s.rowDTO(ctx, tx, *row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if stale {
		return nil, ErrOrgTimesheetChanged
	}
	return out, nil
}

// rowDTO: DTO một dòng (tên giảng viên tra từ bảng users).
func (s *OrgTimesheetService) rowDTO(ctx context.Context, repo *repository.OrgTimesheetRepository, t model.OrgTimesheet) *dto.OrgTimesheetResponse {
	d := timesheetToDTO(t, repo.UserDisplayName(ctx, t.TeacherID))
	return &d
}

// LockMonth: khoá tháng đã kết thúc. Sinh lại số liệu lần cuối, duyệt nốt các dòng chưa duyệt (tổ chức chịu trách nhiệm số
// liệu cuối), ghi dòng khoá. Khoá lại tháng đã khoá không đổi gì.
func (s *OrgTimesheetService) LockMonth(ctx context.Context, actor OrgActor, orgID uuid.UUID, monthStr string) (*dto.OrgTimesheetMonthResponse, error) {
	if err := s.access.require(ctx, actor, orgID, orgTimesheetWritePerms, true); err != nil {
		return nil, err
	}
	month, err := parseTimesheetMonth(monthStr)
	if err != nil {
		return nil, err
	}
	if !month.Before(currentTimesheetMonth(s.now())) {
		return nil, ErrOrgTimesheetNotEnded
	}
	var out *dto.OrgTimesheetMonthResponse
	err = s.repo.InMonthLock(ctx, orgID, month, func(tx *repository.OrgTimesheetRepository) error {
		locked, err := tx.LockedMonth(ctx, orgID, month)
		if err != nil {
			return err
		}
		if locked == nil {
			now := s.now()
			if err := syncMonth(ctx, tx, orgID, month, now, true); err != nil {
				return err
			}
			if _, err := tx.ApproveAll(ctx, orgID, month, actor.UserID, now); err != nil {
				return err
			}
			if err := tx.LockMonth(ctx, orgID, month, actor.UserID, now); err != nil {
				return err
			}
		}
		out, err = s.monthDTO(ctx, tx, orgID, month)
		return err
	})
	return out, err
}
