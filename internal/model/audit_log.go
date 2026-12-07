package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
)

// Mã hành động quản trị được ghi vào nhật ký (contract C2, plan D6). SSOT là slice AuditActions
// bên dưới: endpoint GET /admin/audit-logs/actions và nhãn tiếng Việt ở web đều đọc từ đó.
const (
	AuditActionUserLock                  = "user.lock"
	AuditActionUserUnlock                = "user.unlock"
	AuditActionUserRoleAssign            = "user.role_assign"
	AuditActionUserRoleRevoke            = "user.role_revoke"
	AuditActionSystemRoleCreate          = "system_role.create"
	AuditActionSystemRoleUpdate          = "system_role.update"
	AuditActionSystemRoleDelete          = "system_role.delete"
	AuditActionSystemRoleRestore         = "system_role.restore"
	AuditActionSystemRolePermissions     = "system_role.permissions_change"
	AuditActionPermissionUpdate          = "permission.update"
	AuditActionCourseApprove             = "course.approve"
	AuditActionCourseReject              = "course.reject"
	AuditActionTeacherApplicationApprove = "teacher_application.approve"
	AuditActionTeacherApplicationReject  = "teacher_application.reject"
	AuditActionReportStatusUpdate        = "report.status_update"
	AuditActionReportDelete              = "report.delete"
	AuditActionReportModerate            = "report.moderate"
	AuditActionOrderRefund               = "order.refund"
	AuditActionOrderLateRefund           = "order.late_refund"
	AuditActionWithdrawalApprove         = "withdrawal.approve"
	AuditActionWithdrawalReject          = "withdrawal.reject"
	AuditActionWithdrawalMarkCompleted   = "withdrawal.mark_completed"
	AuditActionSettingPlatformFeeUpdate  = "setting.platform_fee_update"
	AuditActionNotificationBroadcast     = "notification.broadcast"

	// QA3-06: tổ chức, danh mục, voucher, vai trò tổ chức, gán vai trò tổ chức, cuộc thi (duyệt/chốt) trước đây không ghi nhật ký.
	AuditActionOrganizationCreate  = "organization.create"
	AuditActionOrganizationUpdate  = "organization.update"
	AuditActionOrganizationDelete  = "organization.delete"
	AuditActionCategoryCreate      = "category.create"
	AuditActionCategoryUpdate      = "category.update"
	AuditActionCategoryDelete      = "category.delete"
	AuditActionVoucherCreate       = "voucher.create"
	AuditActionVoucherUpdate       = "voucher.update"
	AuditActionVoucherDelete       = "voucher.delete"
	AuditActionVoucherRestore      = "voucher.restore"
	AuditActionVoucherActivate     = "voucher.activate"
	AuditActionVoucherDeactivate   = "voucher.deactivate"
	AuditActionOrgRoleCreate       = "org_role.create"
	AuditActionOrgRoleUpdate       = "org_role.update"
	AuditActionOrgRoleDelete       = "org_role.delete"
	AuditActionOrgRoleRestore      = "org_role.restore"
	AuditActionOrgRolePermissions  = "org_role.permissions_change"
	AuditActionUserOrgRoleAssign   = "user.org_role_assign"
	AuditActionUserOrgRoleRevoke   = "user.org_role_revoke"
	AuditActionContestApprove      = "contest.approve"
	AuditActionContestReject       = "contest.reject"
	AuditActionContestCancel       = "contest.cancel"
	AuditActionContestPrizesUpdate = "contest.prizes_update"
	AuditActionContestFinalize     = "contest.finalize"
	// QA4-A09
	AuditActionTagCreate    = "tag.create"
	AuditActionTagUpdate    = "tag.update"
	AuditActionTagDelete    = "tag.delete"
	AuditActionCourseDelete = "course.delete"

	AuditActionPlatformFeeAssign        = "platform_fee.assign"
	AuditActionPlatformFeeUnassign      = "platform_fee.unassign"
	AuditActionPlatformFeeReviewResolve = "platform_fee.review_resolve"
)

// Mã hành động của khu quản trị tổ chức (GD0–GD2, khai báo trước để các PR sau dùng chung, không đặt tên lệch nhau).
// CHƯA nằm trong AuditActions: mỗi mã được thêm vào đó ở PR bắt đầu ghi nó (ô lọc không nên liệt kê mã chưa ai ghi).
// org_role.create/update/delete dùng lại AuditActionOrgRoleCreate/Update/Delete ở trên.
const (
	AuditActionOrganizationProfileUpdate            = "organization.profile_update"
	AuditActionOrganizationOwnershipTransferRequest = "organization.ownership_transfer_request"
	AuditActionOrganizationOwnershipTransferAccept  = "organization.ownership_transfer_accept"
	AuditActionOrganizationOwnershipTransferCancel  = "organization.ownership_transfer_cancel"
	// GD0 B0d (review L8): người nhận từ chối yêu cầu chuyển quyền (DELETE bởi người nhận).
	AuditActionOrganizationOwnershipTransferDecline = "organization.ownership_transfer_decline"
	AuditActionOrgMemberAssign                      = "org_member.assign"
	AuditActionOrgMemberRevoke                      = "org_member.revoke"
	AuditActionOrgInvitationCreate                  = "org_invitation.create"
	AuditActionOrgInvitationRevoke                  = "org_invitation.revoke"
	AuditActionOrgInvitationAccept                  = "org_invitation.accept"
	AuditActionOrgInvitationDecline                 = "org_invitation.decline"
	AuditActionClassCreate                          = "class.create"
	AuditActionClassArchive                         = "class.archive"
	AuditActionCourseOrgReviewApprove               = "course.org_review_approve"
	AuditActionCourseOrgReviewReject                = "course.org_review_reject"
	AuditActionLeaveApprove                         = "leave.approve"
	AuditActionLeaveReject                          = "leave.reject"
	AuditActionStaffCreate                          = "staff.create"
	AuditActionStaffUpdate                          = "staff.update"
	AuditActionStaffDelete                          = "staff.delete"
	AuditActionContractCreate                       = "contract.create"
	AuditActionContractUpdate                       = "contract.update"
	AuditActionContractTerminate                    = "contract.terminate"
	AuditActionContractDelete                       = "contract.delete"
	AuditActionTimesheetSubmit                      = "timesheet.submit"
	AuditActionTimesheetApprove                     = "timesheet.approve"
	AuditActionTimesheetReject                      = "timesheet.reject"
	// GD2 2.3: sửa / bỏ ngưỡng cảnh báo học viên qua route tổ chức (cấp tổ chức, lớp, học viên) và tính lại cảnh báo.
	AuditActionStudentAlertThresholdUpdate = "student_alert_threshold.update"
	AuditActionStudentAlertRecompute       = "student_alert.recompute"
)

// Thao tác trên lớp của tổ chức (route /classes, /courses/:course_id/classes; tổ chức do handler gắn từ lớp, lớp cá nhân thì
// handler bỏ qua nhật ký). class.activate chỉ ghi khi PUT đưa lớp sang trạng thái active.
const (
	AuditActionClassActivate      = "class.activate"
	AuditActionClassStudentEnroll = "class.student_enroll"
	AuditActionClassTeacherAssign = "class.teacher_assign"
	AuditActionClassTeacherChange = "class.teacher_change"
	AuditActionClassTeacherRemove = "class.teacher_remove"
	AuditActionClassStudentRemove = "class.student_remove"
)

// GD1 B1d: chi nhánh / phòng học của tổ chức (route /organizations/:organization_id/branches, /rooms; ghi kèm tổ chức).
const (
	AuditActionOrgBranchCreate = "org_branch.create"
	AuditActionOrgBranchUpdate = "org_branch.update"
	AuditActionOrgBranchDelete = "org_branch.delete"
	AuditActionOrgRoomCreate   = "org_room.create"
	AuditActionOrgRoomUpdate   = "org_room.update"
	AuditActionOrgRoomDelete   = "org_room.delete"
)

// AuditActions: toàn bộ mã hành động hợp lệ, theo thứ tự nhóm trong bảng của phase 8.
var AuditActions = []string{
	AuditActionUserLock, AuditActionUserUnlock, AuditActionUserRoleAssign, AuditActionUserRoleRevoke,
	AuditActionSystemRoleCreate, AuditActionSystemRoleUpdate, AuditActionSystemRoleDelete,
	AuditActionSystemRoleRestore, AuditActionSystemRolePermissions,
	AuditActionPermissionUpdate,
	AuditActionCourseApprove, AuditActionCourseReject,
	AuditActionTeacherApplicationApprove, AuditActionTeacherApplicationReject,
	AuditActionReportStatusUpdate, AuditActionReportDelete, AuditActionReportModerate,
	AuditActionOrderRefund, AuditActionOrderLateRefund,
	AuditActionWithdrawalApprove, AuditActionWithdrawalReject, AuditActionWithdrawalMarkCompleted,
	AuditActionSettingPlatformFeeUpdate,
	AuditActionNotificationBroadcast,
	AuditActionOrganizationCreate, AuditActionOrganizationUpdate, AuditActionOrganizationDelete,
	AuditActionCategoryCreate, AuditActionCategoryUpdate, AuditActionCategoryDelete,
	AuditActionVoucherCreate, AuditActionVoucherUpdate, AuditActionVoucherDelete, AuditActionVoucherRestore,
	AuditActionVoucherActivate, AuditActionVoucherDeactivate,
	AuditActionOrgRoleCreate, AuditActionOrgRoleUpdate, AuditActionOrgRoleDelete, AuditActionOrgRoleRestore,
	AuditActionOrgRolePermissions,
	AuditActionUserOrgRoleAssign, AuditActionUserOrgRoleRevoke,
	AuditActionContestApprove, AuditActionContestReject, AuditActionContestCancel,
	AuditActionContestPrizesUpdate, AuditActionContestFinalize,
	AuditActionTagCreate, AuditActionTagUpdate, AuditActionTagDelete, AuditActionCourseDelete,
	AuditActionPlatformFeeAssign, AuditActionPlatformFeeUnassign, AuditActionPlatformFeeReviewResolve,
	// GD0 B0d
	AuditActionOrganizationOwnershipTransferRequest, AuditActionOrganizationOwnershipTransferAccept,
	AuditActionOrganizationOwnershipTransferCancel, AuditActionOrganizationOwnershipTransferDecline,
	// GD1 B1d
	AuditActionOrgBranchCreate, AuditActionOrgBranchUpdate, AuditActionOrgBranchDelete,
	AuditActionOrgRoomCreate, AuditActionOrgRoomUpdate, AuditActionOrgRoomDelete,
	// GD2 B2b
	AuditActionLeaveApprove, AuditActionLeaveReject,
	// GD2 2.3
	AuditActionStudentAlertThresholdUpdate, AuditActionStudentAlertRecompute,
	AuditActionTimesheetSubmit, AuditActionTimesheetApprove,
	// Lớp của tổ chức
	AuditActionClassCreate, AuditActionClassActivate, AuditActionClassStudentEnroll,
	AuditActionClassTeacherAssign, AuditActionClassTeacherChange,
	AuditActionClassTeacherRemove, AuditActionClassStudentRemove,
}

// OrgAuditActions: mã hành động mà nhật ký TỔ CHỨC (GET /organizations/:organization_id/audit-logs) liệt kê và nhận làm
// bộ lọc — chỉ những mã đang được ghi kèm organization_id. Mỗi PR bắt đầu ghi mã tổ chức mới thì thêm vào đây.
var OrgAuditActions = []string{
	AuditActionOrganizationUpdate,
	AuditActionOrgRoleCreate, AuditActionOrgRoleUpdate, AuditActionOrgRoleDelete, AuditActionOrgRoleRestore,
	AuditActionOrgRolePermissions,
	AuditActionUserOrgRoleAssign, AuditActionUserOrgRoleRevoke,
	AuditActionOrganizationOwnershipTransferRequest, AuditActionOrganizationOwnershipTransferAccept,
	AuditActionOrganizationOwnershipTransferCancel, AuditActionOrganizationOwnershipTransferDecline,
	// GD1 B1d
	AuditActionOrgBranchCreate, AuditActionOrgBranchUpdate, AuditActionOrgBranchDelete,
	AuditActionOrgRoomCreate, AuditActionOrgRoomUpdate, AuditActionOrgRoomDelete,
	// GD2 B2b
	AuditActionLeaveApprove, AuditActionLeaveReject,
	// GD2 2.3
	AuditActionStudentAlertThresholdUpdate, AuditActionStudentAlertRecompute,
	AuditActionTimesheetSubmit, AuditActionTimesheetApprove,
	// Lớp của tổ chức
	AuditActionClassCreate, AuditActionClassActivate, AuditActionClassStudentEnroll,
	AuditActionClassTeacherAssign, AuditActionClassTeacherChange,
	AuditActionClassTeacherRemove, AuditActionClassStudentRemove,
}

// AuditLog là một dòng nhật ký hoạt động quản trị. Chỉ-thêm (append-only): không có đường update
// hay delete. Tên + email người thực hiện KHÔNG lưu ở đây mà JOIN từ users khi đọc (không có cột
// dẫn xuất); cũng không khai báo FK tới users để lịch sử không bị ràng buộc bởi vòng đời tài khoản.
//
// OrganizationID (GD0 B0c): tổ chức mà hành động thuộc về, NULL = hành động hệ thống/cá nhân. Chỉ được gắn từ tổ chức
// đã được phân quyền trên URL (middleware.AuditOrg) hoặc do handler biết từ chính đối tượng (SetAuditOrganization), KHÔNG
// BAO GIỜ suy ra từ active_org_id của token. Dòng cũ không được điền lại (không backfill). Cột thêm và index
// idx_audit_logs_org_created (organization_id, created_at DESC) tạo bằng SQL riêng (database/audit_log_org_migration.go):
// bảng nhật ký lớn, index phải CONCURRENTLY nên không khai báo bằng tag GORM.
type AuditLog struct {
	ID             uuid.UUID      `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	CreatedAt      time.Time      `gorm:"not null;index:idx_audit_logs_created_at,sort:desc;index:idx_audit_logs_actor_created,priority:2,sort:desc"`
	OrganizationID *uuid.UUID     `gorm:"type:uuid"`
	ActorID        uuid.UUID      `gorm:"type:uuid;not null;index:idx_audit_logs_actor_created,priority:1"`
	Action         string         `gorm:"type:varchar(60);not null;index"`
	TargetType     string         `gorm:"type:varchar(40);not null;default:'';index:idx_audit_logs_target,priority:1"`
	TargetID       *string        `gorm:"type:varchar(64);index:idx_audit_logs_target,priority:2"`
	StatusCode     int            `gorm:"not null"`
	IP             *string        `gorm:"type:varchar(45)"`
	Metadata       datatypes.JSON `gorm:"type:jsonb"`
}

func (AuditLog) TableName() string { return "audit_logs" }

// AuditEntry là dữ liệu middleware/handler gửi cho recorder; service làm sạch Metadata rồi mới
// chuyển thành AuditLog. TargetID rỗng = không có đối tượng đích; IP rỗng = không xác định.
type AuditEntry struct {
	ActorID uuid.UUID
	// OrganizationID: nil = không thuộc tổ chức nào (xem AuditLog.OrganizationID).
	OrganizationID *uuid.UUID
	Action         string
	TargetType     string
	TargetID       string
	StatusCode     int
	IP             string
	Metadata       map[string]any
}
