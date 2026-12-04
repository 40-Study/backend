package model

import (
	"time"

	"github.com/google/uuid"
)

// Quản lý bài tập của giảng viên (trang "Việc cần làm"): nhắc nộp bài, báo phụ huynh khi con quá hạn chưa nộp, gia hạn và
// đóng bài. Bảng chỉ được THÊM (DB dùng chung, bản backend cũ vẫn có thể chạy): không đổi cột của bảng sẵn có.

// Loại thông báo của nhóm bài tập (đã nằm trong NotificationTypes + CHECK chk_notifications_notification_type).
const (
	// NotificationTypeAssignmentReminder: giảng viên nhắc học viên nộp bài. reference_type = assignment, reference_id = id bài,
	// data = { assignment_id, class_id, end_time }.
	NotificationTypeAssignmentReminder = "assignment_reminder"
	// NotificationTypeChildAssignmentOverdue: phụ huynh nhận khi bài của con đã quá hạn mà con chưa nộp (một lần cho mỗi bài và
	// mỗi học viên). reference_type = assignment, data = { child_id, child_name, assignment_id, assignment_title, class_id, end_time }.
	NotificationTypeChildAssignmentOverdue = "child_assignment_overdue"
	// NotificationTypeAssignmentExtensionDecided: học viên nhận kết quả xin gia hạn. reference_type = extension_request,
	// data = { request_id, assignment_id, status, approved_until? }.
	NotificationTypeAssignmentExtensionDecided = "assignment_extension_decided"
	// NotificationTypeAssignmentDeadlineChanged: học viên lớp nhận khi giảng viên gia hạn cả lớp hoặc đóng bài sớm.
	// reference_type = assignment, data = { assignment_id, class_id, action: extended|closed, end_time?, closed_at? }.
	NotificationTypeAssignmentDeadlineChanged = "assignment_deadline_changed"
)

// AssignmentReminder: lịch sử nhắc nộp bài. Mỗi (bài, học viên) chỉ được nhắc lại sau AssignmentReminderCooldown (kiểm trong
// transaction có khoá advisory theo bài, xem AssignmentManageRepository.RecordReminders).
type AssignmentReminder struct {
	ID           uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	AssignmentID uuid.UUID `gorm:"type:uuid;not null;index:idx_assignment_reminders_lookup,priority:1" json:"assignment_id"`
	StudentID    uuid.UUID `gorm:"type:uuid;not null;index:idx_assignment_reminders_lookup,priority:2" json:"student_id"`
	SentBy       uuid.UUID `gorm:"type:uuid;not null" json:"sent_by"`
	Message      *string   `gorm:"type:text" json:"message,omitempty"`
	CreatedAt    time.Time `gorm:"type:timestamptz;not null;default:now();index:idx_assignment_reminders_lookup,priority:3" json:"created_at"`

	Assignment *Assignment `gorm:"foreignKey:AssignmentID;constraint:OnDelete:CASCADE" json:"-"`
	Student    *User       `gorm:"foreignKey:StudentID;constraint:OnDelete:CASCADE" json:"-"`
}

func (AssignmentReminder) TableName() string { return "assignment_reminders" }

// AssignmentReminderCooldown: cùng một học viên của cùng một bài chỉ được nhắc một lần trong 24 giờ (cửa sổ trượt tính từ lần nhắc trước, quyết định PO 04/12).
const AssignmentReminderCooldown = 24 * time.Hour

// AssignmentOverdueParentNotice: dấu "đã báo phụ huynh" cho một (bài, học viên) quá hạn chưa nộp. Khoá chính ghép làm job
// idempotent và an toàn khi nhiều instance cùng chạy: chỉ instance INSERT được dòng mới gửi thông báo.
type AssignmentOverdueParentNotice struct {
	AssignmentID uuid.UUID `gorm:"type:uuid;primaryKey" json:"assignment_id"`
	StudentID    uuid.UUID `gorm:"type:uuid;primaryKey" json:"student_id"`
	ParentCount  int       `gorm:"not null;default:0" json:"parent_count"`
	CreatedAt    time.Time `gorm:"type:timestamptz;not null;default:now()" json:"created_at"`

	Assignment *Assignment `gorm:"foreignKey:AssignmentID;constraint:OnDelete:CASCADE" json:"-"`
	Student    *User       `gorm:"foreignKey:StudentID;constraint:OnDelete:CASCADE" json:"-"`
}

func (AssignmentOverdueParentNotice) TableName() string { return "assignment_overdue_parent_notices" }
