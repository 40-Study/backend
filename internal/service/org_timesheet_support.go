package service

import "study.com/v1/internal/apperr"

const (
	permOrgTimesheetsView    = "ORG_TIMESHEETS_VIEW"
	permOrgTimesheetsApprove = "ORG_TIMESHEETS_APPROVE"
)

// Tập quyền any-of của bảng công: duyệt ngụ ý xem.
var (
	orgTimesheetReadPerms  = []string{permOrgTimesheetsView, permOrgTimesheetsApprove}
	orgTimesheetWritePerms = []string{permOrgTimesheetsApprove}
)

// Mã lỗi ổn định của bảng công.
var (
	ErrOrgTimesheetNotFound     = apperr.NotFound("Chưa có bảng công cho tháng này.")
	ErrOrgTimesheetLocked       = apperr.ConflictCode("TIMESHEET_LOCKED", "Tháng này đã khoá bảng công, không thể thay đổi.")
	ErrOrgTimesheetApproved     = apperr.ConflictCode("TIMESHEET_APPROVED", "Bảng công đã được duyệt nên không thể xác nhận lại.")
	ErrOrgTimesheetNotEnded     = apperr.ConflictCode("TIMESHEET_MONTH_NOT_ENDED", "Chỉ khoá được bảng công của tháng đã kết thúc.")
	ErrOrgTimesheetFutureMonth  = apperr.BadRequestCode("TIMESHEET_FUTURE_MONTH", "Không thể lập bảng công cho tháng chưa tới.")
	ErrOrgTimesheetNotConfirmed = apperr.ConflictCode("TIMESHEET_NOT_CONFIRMED", "Giảng viên chưa xác nhận bảng công nên chưa duyệt được.")
	ErrOrgTimesheetChanged      = apperr.ConflictCode("TIMESHEET_CHANGED", "Số liệu buổi dạy đã thay đổi sau khi giảng viên xác nhận. Bảng công được đưa về nháp để giảng viên xác nhận lại.")
	ErrOrgTimesheetBadMonth     = apperr.BadRequestCode("TIMESHEET_BAD_MONTH", "Tháng không hợp lệ (định dạng YYYY-MM).")
)
