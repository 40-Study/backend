package service

// org_timesheet_mine_service.go: phía giảng viên. Không đòi quyền tổ chức nào: giảng viên luôn xem và xác nhận bảng
// công của CHÍNH mình (người gọi là chủ dòng, không nhận teacher_id từ client). Bảng công dựa trên buổi người này đã dạy ở lớp
// của tổ chức nên người dạy thay (không phải thành viên) cũng xác nhận được phần mình dạy. Tổ chức không còn hoạt động -> 403.

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func (s *OrgTimesheetService) requireLiveOrg(ctx context.Context, orgID uuid.UUID) error {
	live, err := s.access.orgs.OrganizationActive(ctx, orgID)
	if err != nil {
		return err
	}
	if !live {
		return ErrOrgForbidden
	}
	return nil
}

// MyOrganizations lists places the signed-in user can select for their own
// timesheet, including organizations where they taught without membership.
func (s *OrgTimesheetService) MyOrganizations(ctx context.Context, userID uuid.UUID, monthStr string) ([]dto.OrgTimesheetOrganizationResponse, error) {
	month, err := parseTimesheetMonth(monthStr)
	if err != nil {
		return nil, err
	}
	rows, err := s.repo.MyOrganizations(ctx, userID, month, s.now())
	if err != nil {
		return nil, err
	}
	out := make([]dto.OrgTimesheetOrganizationResponse, len(rows))
	for i, row := range rows {
		out[i] = dto.OrgTimesheetOrganizationResponse{ID: row.ID, Name: row.Name, FeeLocked: orgPartnerLocked(ctx, row.ID)}
	}
	return out, nil
}

// My trả số liệu trực tiếp cho dòng chưa duyệt của tháng chưa khoá. Dòng đã duyệt
// giữ số liệu đã lưu cho đến khi tổ chức sinh lại. Tháng đã khoá chỉ trả dòng
// đã chốt (không có thì 404). Chi tiết buổi dạy luôn đọc dữ liệu hiện tại.
func (s *OrgTimesheetService) My(ctx context.Context, actor OrgActor, orgID uuid.UUID, monthStr string) (*dto.OrgMyTimesheetResponse, error) {
	if err := s.requireLiveOrg(ctx, orgID); err != nil {
		return nil, err
	}
	month, err := parseTimesheetMonth(monthStr)
	if err != nil {
		return nil, err
	}
	stored, err := s.repo.Get(ctx, orgID, actor.UserID, month)
	if err != nil {
		return nil, err
	}
	locked, err := s.repo.LockedMonth(ctx, orgID, month)
	if err != nil {
		return nil, err
	}
	name := s.repo.UserDisplayName(ctx, actor.UserID)
	var row model.OrgTimesheet
	switch {
	case locked != nil && stored == nil:
		return nil, ErrOrgTimesheetNotFound
	case locked != nil || (stored != nil && stored.Status == model.OrgTimesheetApproved):
		row = *stored
	default:
		counts, _, err := computeCounts(ctx, s.repo, orgID, month, s.now(), &actor.UserID)
		if err != nil {
			return nil, err
		}
		live := tsCounts{}
		if v := counts[actor.UserID]; v != nil {
			live = *v
		}
		if stored != nil && live.matches(stored) {
			row = *stored
		} else {
			row = model.OrgTimesheet{OrganizationID: orgID, TeacherID: actor.UserID, Month: month, Status: model.OrgTimesheetDraft}
			live.applyTo(&row)
			if stored != nil {
				row.ID = stored.ID
			}
		}
	}
	d := timesheetToDTO(row, name)
	d.Persisted = stored != nil
	if stored == nil {
		d.ID = nil
	}
	sessions, err := s.sessionItems(ctx, orgID, month, actor.UserID)
	if err != nil {
		return nil, err
	}
	return &dto.OrgMyTimesheetResponse{Month: month.Format("2006-01"), Locked: locked != nil, FeeLocked: orgPartnerLocked(ctx, orgID), Timesheet: d, Sessions: sessions}, nil
}

// Confirm: giảng viên xác nhận bảng công của chính mình. Số liệu tính lại ngay lúc xác nhận (dòng ghi theo số liệu mới nhất).
// Đã duyệt -> 409 TIMESHEET_APPROVED; tháng khoá -> 409 TIMESHEET_LOCKED; chưa có buổi nào trong tháng -> 404. Tổ chức hết
// hạn phí sàn là chỉ đọc nên không xác nhận được.
func (s *OrgTimesheetService) Confirm(ctx context.Context, actor OrgActor, orgID uuid.UUID, monthStr string) (*dto.OrgTimesheetResponse, error) {
	if err := s.requireLiveOrg(ctx, orgID); err != nil {
		return nil, err
	}
	if err := s.access.ensureWritable(ctx, orgID); err != nil {
		return nil, err
	}
	month, err := s.parseNotFuture(monthStr)
	if err != nil {
		return nil, err
	}
	var out *dto.OrgTimesheetResponse
	err = s.repo.InMonthLock(ctx, orgID, month, func(tx *repository.OrgTimesheetRepository) error {
		if locked, err := tx.LockedMonth(ctx, orgID, month); err != nil || locked != nil {
			if err == nil {
				err = ErrOrgTimesheetLocked
			}
			return err
		}
		stored, err := tx.Get(ctx, orgID, actor.UserID, month)
		if err != nil {
			return err
		}
		if stored != nil && stored.Status == model.OrgTimesheetApproved {
			return ErrOrgTimesheetApproved
		}
		counts, _, err := computeCounts(ctx, tx, orgID, month, s.now(), &actor.UserID)
		if err != nil {
			return err
		}
		c := tsCounts{}
		if v := counts[actor.UserID]; v != nil {
			c = *v
		}
		if stored == nil && c == (tsCounts{}) {
			return ErrOrgTimesheetNotFound
		}
		row, _, err := syncRow(ctx, tx, orgID, actor.UserID, month, c)
		if err != nil {
			return err
		}
		if row.Status != model.OrgTimesheetConfirmed {
			now := s.now()
			row.Status, row.ConfirmedAt = model.OrgTimesheetConfirmed, &now
			if err := tx.Save(ctx, row); err != nil {
				return err
			}
		}
		out = s.rowDTO(ctx, tx, *row)
		return nil
	})
	return out, err
}
