package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
)

// Các loại thông báo. SSOT cho CHECK chk_notifications_notification_type: tag `check:` của
// Notification.NotificationType phải khớp slice này (TestNotificationTypeTagMatchesSSOT) và
// RunPostMigrations đồng bộ constraint trên DB cũ theo slice (buildCheckConstraintSQL, NOT VALID
// rồi VALIDATE nên rollback về bản cũ không làm backend chết lúc khởi động).
const (
	NotificationTypeFriendRequest  = "friend_request"
	NotificationTypeFriendAccepted = "friend_accepted"
	NotificationTypeGroupAdded     = "group_added"

	// Discord #4: các loại này đã được worker/task tạo từ lâu nhưng thiếu trong CHECK nên mọi INSERT bị DB từ
	// chối (lời mời phụ huynh) hoặc không bao giờ được ghi (nhắc sự kiện).
	NotificationTypeEventReminder            = "event_reminder"
	NotificationTypeParentInvitationSent     = "parent_invitation_sent"
	NotificationTypeParentInvitationAccepted = "parent_invitation_accepted"
	NotificationTypeParentInvitationRejected = "parent_invitation_rejected"

	// Discord #6 xin phép vắng: giảng viên nhận khi có đơn mới, phụ huynh nhận khi đơn được duyệt/từ chối.
	NotificationTypeAbsenceRequestCreated  = "absence_request_created"
	NotificationTypeAbsenceRequestApproved = "absence_request_approved"
	NotificationTypeAbsenceRequestRejected = "absence_request_rejected"
	// Học sinh tự xin phép vắng: phụ huynh đang liên kết chỉ nhận thông báo (không duyệt), giảng viên lớp duyệt.
	// Kết quả duyệt/từ chối gửi cả học sinh và phụ huynh bằng absence_request_approved/_rejected.
	NotificationTypeChildAbsenceRequested = "child_absence_requested"
)

// Lane BE-TRACK (contract C1): phụ huynh nhận khi con vắng/đi muộn một buổi học hoặc nhận huy hiệu. Dữ liệu kèm
// (child_id, child_name, session_id, late_minutes, achievement_id, achievement_name) nằm ở cột Data.
// Session AI Evaluation (UC-G8): gửi báo cáo đánh giá hiệu suất buổi học (video/live) tới phụ huynh và học sinh.
const (
	NotificationTypeChildAbsent           = "child_absent"
	NotificationTypeChildLate             = "child_late"
	NotificationTypeChildAchievement      = "child_achievement"
	NotificationTypeChildSessionEvaluated = "child_session_evaluated"
	NotificationTypeSessionEvaluated      = "session_evaluated"
)

// NotificationTypeNewMessage: tin nhắn mới khi người nhận không online. Mỗi hội thoại giữ MỘT thông báo chưa đọc (gộp, không
// spam): tin sau cập nhật nội dung và data.message_count; reference_type = conversation, reference_id = id hội thoại. Mở hội
// thoại (POST /conversations/:id/read) đánh dấu nó đã đọc.
const NotificationTypeNewMessage = "new_message"

// NotificationTypeLiveRoomOpened: phòng live của buổi học theo lịch đã tự mở (T-15), gửi giảng viên và học viên của
// lớp; reference_type = livestream, reference_id = id phiên live (web mở /rooms/:id).
const NotificationTypeLiveRoomOpened = "live_room_opened"

// Duyệt đơn xin nghỉ của giảng viên (teacher_leave_requests): người xin nghỉ nhận kết quả duyệt/từ chối, người dạy thay nhận
// khi được giao buổi. reference_type = teacher_leave_request, reference_id = id đơn; data có session_id, class_id.
const (
	NotificationTypeTeacherLeaveApproved = "teacher_leave_approved"
	NotificationTypeTeacherLeaveRejected = "teacher_leave_rejected"
	NotificationTypeSubstituteAssigned   = "substitute_assigned"
	// Buổi học đổi người dạy (duyệt đơn xin nghỉ có người dạy thay): học viên của lớp, và phụ huynh đang liên kết
	// với học viên, nhận khi buổi đó có người dạy thay. reference_type = class_session, reference_id = id buổi.
	NotificationTypeSessionSubstituteChanged = "session_substitute_changed"
	NotificationTypeChildSubstituteChanged   = "child_substitute_changed"
)

// NotificationTypeOrgMemberAdded: người dùng nhận khi tổ chức thêm họ làm thành viên hoặc cấp thêm vai (POST
// /users/:id/org-roles; không gửi khi tự gán cho chính mình). reference_type = organization, reference_id = id tổ chức;
// data = { organization_id, organization_name, role_names (tên vai gốc), is_new_member }.
const NotificationTypeOrgMemberAdded = "org_member_added"

// NotificationTypeChildInactive: phụ huynh nhận khi con không học đủ 7 ngày liên tiếp (nhắc học kiểu Duolingo, một lần
// cho mỗi đợt nghỉ). reference_type = user, reference_id = id con; data có child_id, child_name, inactive_days,
// last_active_date. Nhắc chính học viên dùng loại "streak" có sẵn (theo cài đặt push_streak_reminders).
const NotificationTypeChildInactive = "child_inactive"

// NotificationTypeChildDistracted: phụ huynh nhận khi một phiên học video của con bị chấm distracted/superficial (luật ở
// service/learning_focus_alert.go). reference_type = user, reference_id = id con; data có child_id, child_name,
// learning_session_id, lesson_id, session_title, focus_score, focus_label, tab_switches, away_minutes. Tắt được bằng
// notification_settings.push_child_focus_alerts (tắt thì vẫn lưu hộp thông báo, chỉ không đẩy).
const NotificationTypeChildDistracted = "child_distracted"

// Điểm được chốt (grades.is_final false -> true). grade_published: gửi học viên; child_grade_published: gửi phụ huynh có
// can_view_grades. reference_type = grade (học viên) / user (phụ huynh); data có grade_id, class_id, assignment_id.
const (
	NotificationTypeGradePublished      = "grade_published"
	NotificationTypeChildGradePublished = "child_grade_published"
)

// ResolvedFriendRequestNoticeSQL (QA hồi quy A-14): điều kiện WHERE (trên bảng notifications, không alias) chọn thông
// báo "lời mời kết bạn" ĐÃ HẾT HIỆU LỰC: lời mời đã bị huỷ/từ chối/chấp nhận/chặn nên không còn dòng PENDING nào
// gửi tới đúng người nhận thông báo. Bấm vào thông báo như vậy dẫn tới tab Lời mời trống. SSOT cho cả đường xoá
// ngay khi lời mời đổi trạng thái (NotificationRepository) và bước sửa một lần dữ liệu cũ (database).
const ResolvedFriendRequestNoticeSQL = `notification_type = 'friend_request' AND reference_type = 'friendship'
	AND NOT EXISTS (SELECT 1 FROM friendships f WHERE f.id = notifications.reference_id
		AND f.status = 'PENDING' AND f.addressee_id = notifications.user_id)`

var NotificationTypes = []string{
	"course_update", "new_lesson", "quiz_reminder", "certificate_earned", "payment_success",
	"payment_failed", "promotion", "system", "achievement", "streak", "point_earned",
	NotificationTypeFriendRequest, NotificationTypeFriendAccepted, NotificationTypeGroupAdded, "lesson_reminder",
	NotificationTypeEventReminder, NotificationTypeParentInvitationSent, NotificationTypeParentInvitationAccepted,
	NotificationTypeParentInvitationRejected, NotificationTypeAbsenceRequestCreated,
	NotificationTypeAbsenceRequestApproved, NotificationTypeAbsenceRequestRejected,
	// Lane BE-TRACK & UC-G8 session AI evaluation.
	NotificationTypeChildAbsent, NotificationTypeChildLate, NotificationTypeChildAchievement,
	NotificationTypeLiveRoomOpened,
	NotificationTypeChildSessionEvaluated, NotificationTypeSessionEvaluated,
	NotificationTypeNewMessage,
	NotificationTypeTeacherLeaveApproved, NotificationTypeTeacherLeaveRejected, NotificationTypeSubstituteAssigned,
	NotificationTypeSessionSubstituteChanged, NotificationTypeChildSubstituteChanged,
	NotificationTypeChildAbsenceRequested,
	NotificationTypeChildInactive,
	NotificationTypeChildDistracted,
	// Quản lý bài tập của giảng viên (model/assignment_manage.go).
	NotificationTypeAssignmentReminder, NotificationTypeChildAssignmentOverdue,
	NotificationTypeAssignmentExtensionDecided, NotificationTypeAssignmentDeadlineChanged,
	NotificationTypeGradePublished, NotificationTypeChildGradePublished,
	NotificationTypeAssignmentPublished,
	NotificationTypeAssignmentExtensionRequested,
	NotificationTypeOrgMemberAdded,
}

type Notification struct {
	ID               uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CreatedAt        time.Time  `json:"created_at"`
	UserID           uuid.UUID  `gorm:"type:uuid;not null;index" json:"user_id"`
	Title            string     `gorm:"type:varchar(255);not null" json:"title"`
	Content          string     `gorm:"type:text;not null" json:"content"`
	NotificationType string     `gorm:"type:varchar(30);not null;check:notification_type IN ('course_update', 'new_lesson', 'quiz_reminder', 'certificate_earned', 'payment_success', 'payment_failed', 'promotion', 'system', 'achievement', 'streak', 'point_earned', 'friend_request', 'friend_accepted', 'group_added', 'lesson_reminder', 'event_reminder', 'parent_invitation_sent', 'parent_invitation_accepted', 'parent_invitation_rejected', 'absence_request_created', 'absence_request_approved', 'absence_request_rejected', 'child_absent', 'child_late', 'child_achievement', 'live_room_opened', 'child_session_evaluated', 'session_evaluated', 'new_message', 'teacher_leave_approved', 'teacher_leave_rejected', 'substitute_assigned', 'session_substitute_changed', 'child_substitute_changed', 'child_absence_requested', 'child_inactive', 'child_distracted', 'assignment_reminder', 'child_assignment_overdue', 'assignment_extension_decided', 'assignment_deadline_changed', 'grade_published', 'child_grade_published', 'assignment_published', 'assignment_extension_requested', 'org_member_added')" json:"notification_type"`
	ReferenceType    *string    `gorm:"type:varchar(30)" json:"reference_type,omitempty"`
	ReferenceID      *uuid.UUID `gorm:"type:uuid;index" json:"reference_id,omitempty"`
	IsRead           bool       `gorm:"default:false;index" json:"is_read"`
	ReadAt           *time.Time `json:"read_at,omitempty"`

	// Data (lane BE-TRACK): dữ liệu có cấu trúc kèm thông báo cho client dựng link/nhãn mà không phải parse Content.
	// NULL với mọi loại cũ; hiện chỉ child_absent/child_late/child_achievement ghi.
	Data datatypes.JSON `gorm:"type:jsonb" json:"data,omitempty"`

	// Relationships
	User User `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
}

func (Notification) TableName() string {
	return "notifications"
}

type NotificationSettings struct {
	BaseModel
	UserID               uuid.UUID `gorm:"type:uuid;uniqueIndex;not null" json:"user_id"`
	EmailCourseUpdates   bool      `gorm:"default:true" json:"email_course_updates"`
	EmailPromotions      bool      `gorm:"default:true" json:"email_promotions"`
	EmailRecommendations bool      `gorm:"default:true" json:"email_recommendations"`
	PushCourseUpdates    bool      `gorm:"default:true" json:"push_course_updates"`
	PushQuizReminders    bool      `gorm:"default:true" json:"push_quiz_reminders"`
	PushPromotions       bool      `gorm:"default:false" json:"push_promotions"`
	PushAchievements     bool      `gorm:"default:true" json:"push_achievements"`
	PushStreakReminders  bool      `gorm:"default:true" json:"push_streak_reminders"`
	// PushChildFocusAlerts: phụ huynh nhận đẩy child_distracted (con mất tập trung khi học video). AutoMigrate thêm cột
	// với DEFAULT true nên dòng cũ cũng bật.
	PushChildFocusAlerts bool `gorm:"default:true" json:"push_child_focus_alerts"`

	// Relationships
	User User `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
}

func (NotificationSettings) TableName() string {
	return "notification_settings"
}
