package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
)

// Quản lý học viên của giảng viên (cảnh báo, chỉ số, hồ sơ học tập). Ba bảng MỚI, không chạm bảng cũ, nên an toàn khi
// backend bản cũ còn chạy trên DB dùng chung:
//   - student_alert_thresholds: ngưỡng cảnh báo theo 3 cấp (giảng viên / lớp / học viên trong lớp);
//   - student_alerts: trạng thái từng cảnh báo (open / auto_resolved / dismissed) kèm lý do + metadata;
//   - learning_inactivity_notices: sổ ghi nhắc học kiểu Duolingo đã gửi (chặn trùng, giới hạn 1 nhắc/ngày).

// Tín hiệu cảnh báo. SSOT cho CHECK của student_alerts.signal (TestStudentAlertSignalTagMatchesSSOT).
const (
	StudentAlertSignalAbsentStreak      = "absent_streak"      // vắng N buổi liên tiếp
	StudentAlertSignalMissedAssignments = "missed_assignments" // không nộp N bài liên tiếp
	StudentAlertSignalScoreDrop         = "score_drop"         // TB W bài gần nhất giảm >= P% so với W bài trước đó
	StudentAlertSignalInactive          = "inactive"           // không học D ngày
	StudentAlertSignalAINeedsAttention  = "ai_needs_attention" // đánh giá AI gần nhất ở mức needs_attention
	StudentAlertSignalNoParent          = "no_parent"          // chưa liên kết tài khoản phụ huynh
)

var StudentAlertSignals = []string{
	StudentAlertSignalAbsentStreak, StudentAlertSignalMissedAssignments, StudentAlertSignalScoreDrop,
	StudentAlertSignalInactive, StudentAlertSignalAINeedsAttention, StudentAlertSignalNoParent,
}

// Trạng thái cảnh báo. SSOT cho CHECK của student_alerts.status.
const (
	StudentAlertOpen         = "open"
	StudentAlertAutoResolved = "auto_resolved"
	StudentAlertDismissed    = "dismissed"
)

var StudentAlertStatuses = []string{StudentAlertOpen, StudentAlertAutoResolved, StudentAlertDismissed}

// Mức cảnh báo của một học viên trong một lớp (đã chốt 04/12): tính theo SỐ tín hiệu đang mở, không lưu cột — high khi
// có từ 2 cảnh báo mở trở lên, medium khi có 1, none khi không có.
const (
	StudentAlertLevelHigh   = "high"
	StudentAlertLevelMedium = "medium"
	StudentAlertLevelNone   = "none"
)

// StudentAlert: một lần xuất hiện (occurrence) của một tín hiệu cho một học viên trong một lớp.
//
// Chống trùng bằng DB:
//   - uq_student_alerts_open: mỗi (lớp, học viên, tín hiệu) có tối đa MỘT cảnh báo đang mở (hai job chạy song song không
//     tạo hai dòng);
//   - uq_student_alerts_occurrence: mỗi (lớp, học viên, tín hiệu, occurrence_key) chỉ có MỘT dòng ở mọi trạng thái, nên
//     cảnh báo đã bị giảng viên bỏ qua (dismissed) hay đã tự đóng không bị tạo lại cho cùng lần xuất hiện. Cách tính
//     occurrence_key của từng tín hiệu: xem service/student_insight_signals.go.
type StudentAlert struct {
	ID            uuid.UUID      `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	ClassID       uuid.UUID      `gorm:"type:uuid;not null;index;uniqueIndex:uq_student_alerts_open,priority:1,where:status = 'open';uniqueIndex:uq_student_alerts_occurrence,priority:1" json:"class_id"`
	StudentID     uuid.UUID      `gorm:"type:uuid;not null;index;uniqueIndex:uq_student_alerts_open,priority:2;uniqueIndex:uq_student_alerts_occurrence,priority:2" json:"student_id"`
	Signal        string         `gorm:"type:varchar(30);not null;uniqueIndex:uq_student_alerts_open,priority:3;uniqueIndex:uq_student_alerts_occurrence,priority:3;check:signal IN ('absent_streak', 'missed_assignments', 'score_drop', 'inactive', 'ai_needs_attention', 'no_parent')" json:"signal"`
	OccurrenceKey string         `gorm:"type:varchar(120);not null;uniqueIndex:uq_student_alerts_occurrence,priority:4" json:"occurrence_key"`
	Status        string         `gorm:"type:varchar(20);not null;default:'open';index;check:status IN ('open', 'auto_resolved', 'dismissed')" json:"status"`
	Reason        string         `gorm:"type:text;not null" json:"reason"`
	Metadata      datatypes.JSON `gorm:"type:jsonb;not null;default:'{}'" json:"metadata"`
	DetectedAt    time.Time      `gorm:"not null" json:"detected_at"`
	EvaluatedAt   time.Time      `gorm:"not null" json:"evaluated_at"`
	// ResolvedAt / ResolutionReason: lúc tự đóng và vì sao (signal_recovered: học viên đạt lại; signal_disabled: giảng viên
	// tắt tín hiệu; left_class: học viên không còn học lớp).
	ResolvedAt       *time.Time `json:"resolved_at,omitempty"`
	ResolutionReason *string    `gorm:"type:varchar(30)" json:"resolution_reason,omitempty"`
	DismissedAt      *time.Time `json:"dismissed_at,omitempty"`
	DismissedBy      *uuid.UUID `gorm:"type:uuid" json:"dismissed_by,omitempty"`
	DismissNote      *string    `gorm:"type:text" json:"dismiss_note,omitempty"`
	// ClearedAt: chỉ dùng cho dòng dismissed — lúc điều kiện tự đóng được đáp ứng sau khi bị bỏ qua. Tín hiệu theo đợt
	// (score_drop, no_parent) không tạo lại cảnh báo khi còn dòng dismissed chưa clear.
	ClearedAt *time.Time `json:"cleared_at,omitempty"`
	CreatedAt time.Time  `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt time.Time  `gorm:"autoUpdateTime" json:"updated_at"`

	Class   Class `gorm:"foreignKey:ClassID;constraint:OnDelete:CASCADE" json:"-"`
	Student User  `gorm:"foreignKey:StudentID;constraint:OnDelete:CASCADE" json:"-"`
}

func (StudentAlert) TableName() string { return "student_alerts" }

// Cấp của một dòng ngưỡng. SSOT cho CHECK của student_alert_thresholds.scope.
const (
	AlertThresholdScopeOrg     = "org"     // mặc định chung của một tổ chức (áp cho mọi lớp của tổ chức, thấp hơn cấp giảng viên)
	AlertThresholdScopeTeacher = "teacher" // mặc định riêng của một giảng viên (áp cho lớp người đó là giảng viên chính)
	AlertThresholdScopeClass   = "class"   // ghi đè cho một lớp
	AlertThresholdScopeStudent = "student" // ghi đè cho một học viên trong một lớp
)

var AlertThresholdScopes = []string{AlertThresholdScopeOrg, AlertThresholdScopeTeacher, AlertThresholdScopeClass, AlertThresholdScopeStudent}

// StudentAlertThreshold: một dòng ngưỡng ở một cấp. Mọi cột ngưỡng NULL = kế thừa cấp trên (học viên > lớp > giảng viên
// > tổ chức > mặc định hệ thống). Mỗi cấp có tối đa một dòng (unique partial index theo scope).
type StudentAlertThreshold struct {
	ID        uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	Scope     string     `gorm:"type:varchar(10);not null;check:scope IN ('teacher', 'class', 'student', 'org')" json:"scope"`
	TeacherID *uuid.UUID `gorm:"type:uuid;uniqueIndex:uq_alert_threshold_teacher,where:scope = 'teacher';check:chk_alert_threshold_scope_keys,(scope = 'teacher' AND teacher_id IS NOT NULL AND class_id IS NULL AND student_id IS NULL AND organization_id IS NULL) OR (scope = 'class' AND class_id IS NOT NULL AND teacher_id IS NULL AND student_id IS NULL AND organization_id IS NULL) OR (scope = 'student' AND class_id IS NOT NULL AND student_id IS NOT NULL AND teacher_id IS NULL AND organization_id IS NULL) OR (scope = 'org' AND organization_id IS NOT NULL AND teacher_id IS NULL AND class_id IS NULL AND student_id IS NULL)" json:"teacher_id,omitempty"`
	ClassID   *uuid.UUID `gorm:"type:uuid;index;uniqueIndex:uq_alert_threshold_class,where:scope = 'class';uniqueIndex:uq_alert_threshold_student,priority:1,where:scope = 'student'" json:"class_id,omitempty"`
	StudentID *uuid.UUID `gorm:"type:uuid;uniqueIndex:uq_alert_threshold_student,priority:2" json:"student_id,omitempty"`
	// OrganizationID: chỉ có ở cấp org (ngưỡng mặc định của tổ chức).
	OrganizationID *uuid.UUID `gorm:"type:uuid;uniqueIndex:uq_alert_threshold_org,where:scope = 'org'" json:"organization_id,omitempty"`

	AbsentEnabled           *bool `json:"absent_enabled"`
	AbsentConsecutive       *int  `json:"absent_consecutive"`
	MissedEnabled           *bool `json:"missed_enabled"`
	MissedConsecutive       *int  `json:"missed_consecutive"`
	ScoreDropEnabled        *bool `json:"score_drop_enabled"`
	ScoreDropPercent        *int  `json:"score_drop_percent"`
	ScoreWindow             *int  `json:"score_window"`
	InactiveEnabled         *bool `json:"inactive_enabled"`
	InactiveDays            *int  `json:"inactive_days"`
	AINeedsAttentionEnabled *bool `gorm:"column:ai_needs_attention_enabled" json:"ai_needs_attention_enabled"`
	NoParentEnabled         *bool `json:"no_parent_enabled"`

	UpdatedBy uuid.UUID `gorm:"type:uuid;not null" json:"updated_by"`
	CreatedAt time.Time `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt time.Time `gorm:"autoUpdateTime" json:"updated_at"`

	Teacher      *User         `gorm:"foreignKey:TeacherID;constraint:OnDelete:CASCADE" json:"-"`
	Class        *Class        `gorm:"foreignKey:ClassID;constraint:OnDelete:CASCADE" json:"-"`
	Student      *User         `gorm:"foreignKey:StudentID;constraint:OnDelete:CASCADE" json:"-"`
	Organization *Organization `gorm:"foreignKey:OrganizationID;constraint:OnDelete:CASCADE" json:"-"`
}

func (StudentAlertThreshold) TableName() string { return "student_alert_thresholds" }

// Loại nhắc học. SSOT cho CHECK của learning_inactivity_notices.kind.
const (
	InactivityNoticeStudentGentle = "student_gentle" // ngày 1-2: nhẹ nhàng, "chuỗi sắp mất"
	InactivityNoticeStudentStrong = "student_strong" // từ ngày 3: mạnh hơn
	InactivityNoticeParent        = "parent"         // ngày 7: báo phụ huynh, một lần mỗi đợt nghỉ
)

var InactivityNoticeKinds = []string{InactivityNoticeStudentGentle, InactivityNoticeStudentStrong, InactivityNoticeParent}

// LearningInactivityNotice: sổ ghi một nhắc học đã gửi. notice_key duy nhất là chốt chống trùng giữa nhiều instance:
// học viên "student:<id>:<ngày VN>" (tối đa 1 nhắc/ngày), phụ huynh "parent:<học viên>:<phụ huynh>:<ngày học gần nhất>"
// (một lần cho mỗi đợt nghỉ). Ghi sổ và thông báo trong cùng một transaction.
type LearningInactivityNotice struct {
	ID             uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	NoticeKey      string    `gorm:"type:varchar(160);not null;uniqueIndex" json:"notice_key"`
	StudentID      uuid.UUID `gorm:"type:uuid;not null;index" json:"student_id"`
	RecipientID    uuid.UUID `gorm:"type:uuid;not null;index" json:"recipient_id"`
	Kind           string    `gorm:"type:varchar(20);not null;check:kind IN ('student_gentle', 'student_strong', 'parent')" json:"kind"`
	InactiveDays   int       `gorm:"not null" json:"inactive_days"`
	LastActiveDate *string   `gorm:"type:varchar(10)" json:"last_active_date,omitempty"`
	NotificationID uuid.UUID `gorm:"type:uuid;not null" json:"notification_id"`
	SentAt         time.Time `gorm:"not null" json:"sent_at"`

	Student User `gorm:"foreignKey:StudentID;constraint:OnDelete:CASCADE" json:"-"`
}

func (LearningInactivityNotice) TableName() string { return "learning_inactivity_notices" }
