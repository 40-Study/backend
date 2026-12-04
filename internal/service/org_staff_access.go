package service

// org_staff_access.go: quyền và lỗi dùng chung của hồ sơ nhân sự, hợp đồng, bảng công. Mọi quyết định
// quyền theo tổ chức đi qua orgAllows (org_access.go): chỉ org role active trong ĐÚNG tổ chức trên URL, tổ chức còn hoạt động,
// quản trị hệ thống thì chỉ cần tổ chức còn hoạt động. Tổ chức hết hạn phí sàn là CHỈ ĐỌC (mọi thao tác ghi trả 403
// PLATFORM_FEE_EXPIRED, kể cả khi người gọi không đang chọn tổ chức đó trong token).

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
)

const (
	permOrgStaffView   = "ORG_STAFF_VIEW"
	permOrgStaffManage = "ORG_STAFF_MANAGE"
)

// Tập quyền any-of: ghi ngụ ý đọc.
var (
	orgStaffReadPerms  = []string{permOrgStaffView, permOrgStaffManage}
	orgStaffWritePerms = []string{permOrgStaffManage}
)

// Mã lỗi ổn định cho web.
var (
	ErrOrgForbidden = apperr.ForbiddenCode("ORG_FORBIDDEN", "Bạn không có quyền thực hiện thao tác này trong tổ chức.")

	ErrOrgStaffNotFound  = apperr.NotFound("Không tìm thấy hồ sơ nhân sự.")
	ErrOrgStaffExists    = apperr.ConflictCode("ORG_STAFF_EXISTS", "Người này đã có hồ sơ nhân sự trong tổ chức.")
	ErrOrgStaffNotMember = apperr.BadRequestCode("ORG_STAFF_NOT_MEMBER", "Người dùng chưa là thành viên của tổ chức. Hãy mời vào tổ chức trước khi tạo hồ sơ.")
)

// OrgActor: người gọi. IsAdmin = quản trị hệ thống theo vai đang chọn (handler tính từ token), không phải org role.
type OrgActor struct {
	UserID  uuid.UUID
	IsAdmin bool
}

// orgMemberLookup: phần ClassRepository mà luật nhân sự cần.
type orgMemberLookup interface {
	OrgLiveness
	ActiveOrgMemberExists(ctx context.Context, userID, orgID uuid.UUID) (bool, error)
}

// orgStaffAccess: kiểm quyền + khoá phí sàn cho ba service nhân sự.
type orgStaffAccess struct {
	orgs  orgMemberLookup
	authz ClassAuthorizer
}

// allowed: người gọi có một quyền trong perms ở tổ chức orgID (admin: chỉ cần tổ chức còn hoạt động).
func (a orgStaffAccess) allowed(ctx context.Context, actor OrgActor, orgID uuid.UUID, perms []string) (bool, error) {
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
func (a orgStaffAccess) require(ctx context.Context, actor OrgActor, orgID uuid.UUID, perms []string, write bool) error {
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

func (a orgStaffAccess) ensureWritable(ctx context.Context, orgID uuid.UUID) error {
	if orgPartnerLocked(ctx, orgID) {
		return ErrPartnerFeeExpiredManage
	}
	return nil
}

// Giờ Việt Nam: tháng công và hạn hợp đồng tính theo lịch Việt Nam, không theo múi giờ máy chủ.
var orgStaffLoc = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Ho_Chi_Minh"); err == nil {
		return loc
	}
	return time.FixedZone("ICT", 7*3600)
}()

// orgToday: ngày hôm nay theo lịch VN, dạng 00:00 UTC (khớp cột date đọc từ DB).
func orgToday(now time.Time) time.Time {
	y, m, d := now.In(orgStaffLoc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

const orgDateLayout = "2006-01-02"

// parseOrgDate: "YYYY-MM-DD" -> 00:00 UTC.
func parseOrgDate(s string) (time.Time, error) {
	return time.Parse(orgDateLayout, strings.TrimSpace(s))
}

func formatOrgDate(t time.Time) string { return t.Format(orgDateLayout) }

func formatOrgDatePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := formatOrgDate(*t)
	return &s
}
