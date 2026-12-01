package model

import (
	"time"

	"github.com/google/uuid"
)

// Hình thức học của khoá (contract plans/reports/course-delivery-mode-intake-contract-261201.md). NGUỒN SỰ THẬT DUY NHẤT cho
// giá trị hợp lệ của courses.delivery_mode, cùng khuôn với CourseStatuses (course_status.go): RunPostMigrations sinh CHECK
// constraint từ CourseDeliveryModes, tag `check:` của Course.DeliveryMode là literal tĩnh nên course_delivery_mode_test.go
// đối chiếu hai chiều.
const (
	// CourseDeliveryModeSelfPaced: học qua video, mua là học ngay (hành vi cũ — mặc định cho mọi khoá đang có).
	CourseDeliveryModeSelfPaced = "self_paced"
	// CourseDeliveryModeCohort: học theo lớp có lịch; chỉ bán khi có lớp đang mở còn chỗ.
	CourseDeliveryModeCohort = "cohort"
)

var CourseDeliveryModes = []string{CourseDeliveryModeSelfPaced, CourseDeliveryModeCohort}

// CourseIntakeSubscription: học viên đăng ký "báo khi khoá mở lớp". NotifiedAt nil = còn chờ; có giá trị = đã báo (đăng ký lại
// sẽ đặt về nil). Mỗi (course_id, user_id) đúng một dòng.
type CourseIntakeSubscription struct {
	ID         uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CourseID   uuid.UUID  `gorm:"type:uuid;not null;index;uniqueIndex:idx_course_intake_course_user" json:"course_id"`
	UserID     uuid.UUID  `gorm:"type:uuid;not null;index;uniqueIndex:idx_course_intake_course_user" json:"user_id"`
	CreatedAt  time.Time  `json:"created_at"`
	NotifiedAt *time.Time `gorm:"type:timestamptz" json:"notified_at"`

	Course Course `gorm:"foreignKey:CourseID;constraint:OnDelete:CASCADE" json:"-"`
	User   User   `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
}

func (CourseIntakeSubscription) TableName() string {
	return "course_intake_subscriptions"
}
