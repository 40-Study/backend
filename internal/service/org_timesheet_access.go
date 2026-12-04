package service

// org_timesheet_access.go: quyền, người gọi và giờ Việt Nam dùng chung của bảng công. Mọi quyết định quyền theo tổ chức
// đi qua orgAllows (org_access.go): chỉ org role active trong ĐÚNG tổ chức trên URL, tổ chức còn hoạt động, quản trị hệ
// thống thì chỉ cần tổ chức còn hoạt động. Tổ chức hết hạn phí sàn là CHỈ ĐỌC (mọi thao tác ghi trả 403
// PLATFORM_FEE_EXPIRED, kể cả khi người gọi không đang chọn tổ chức đó trong token).

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
)

// ErrOrgForbidden: mã lỗi ổn định cho web khi thiếu quyền trong tổ chức.
var ErrOrgForbidden = apperr.ForbiddenCode("ORG_FORBIDDEN", "Bạn không có quyền thực hiện thao tác này trong tổ chức.")

// OrgActor: người gọi. IsAdmin = quản trị hệ thống theo vai đang chọn (handler tính từ token), không phải org role.
type OrgActor struct {
	UserID  uuid.UUID
	IsAdmin bool
}

// orgMemberLookup: phần ClassRepository mà luật bảng công cần.
type orgMemberLookup interface {
	OrgLiveness
	ActiveOrgMemberExists(ctx context.Context, userID, orgID uuid.UUID) (bool, error)
}

// orgTimesheetAccess: kiểm quyền + khoá phí sàn cho service bảng công.
type orgTimesheetAccess struct {
	orgs  orgMemberLookup
	authz ClassAuthorizer
}

// allowed: người gọi có một quyền trong perms ở tổ chức orgID (admin: chỉ cần tổ chức còn hoạt động).
func (a orgTimesheetAccess) allowed(ctx context.Context, actor OrgActor, orgID uuid.UUID, perms []string) (bool, error) {
	if a.orgs == nil {
		return false, nil
	}
	if actor.IsAdmin {
		live, err := a.orgs.OrganizationActive(ctx, orgID)
		if err != nil {
			return false, fmt.Errorf("failed to verify organization: %w", err)
		}
		return live, nil
	}
	return orgAllows(ctx, a.orgs, a.authz, actor.UserID, &orgID, perms...)
}

// require: 403 ORG_FORBIDDEN khi không có quyền. Quyền ghi (write=true) còn đòi tổ chức không bị khoá phí sàn.
func (a orgTimesheetAccess) require(ctx context.Context, actor OrgActor, orgID uuid.UUID, perms []string, write bool) error {
	ok, err := a.allowed(ctx, actor, orgID, perms)
	if err != nil {
		return err
	}
	if !ok {
		return ErrOrgForbidden
	}
	if write {
		return a.ensureWritable(ctx, orgID)
	}
	return nil
}

func (a orgTimesheetAccess) ensureWritable(ctx context.Context, orgID uuid.UUID) error {
	if orgPartnerLocked(ctx, orgID) {
		return ErrPartnerFeeExpiredManage
	}
	return nil
}

// Giờ Việt Nam: tháng công tính theo lịch Việt Nam, không theo múi giờ máy chủ.
var orgTimesheetLoc = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Ho_Chi_Minh"); err == nil {
		return loc
	}
	return time.FixedZone("ICT", 7*3600)
}()

// orgToday: ngày hôm nay theo lịch VN, dạng 00:00 UTC (khớp cột date đọc từ DB).
func orgToday(now time.Time) time.Time {
	y, m, d := now.In(orgTimesheetLoc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// formatOrgDate: ngày dạng "YYYY-MM-DD".
func formatOrgDate(t time.Time) string { return t.Format("2006-01-02") }
