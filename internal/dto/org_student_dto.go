package dto

import (
	"time"

	"github.com/google/uuid"
)

// OrgStudentRowDTO: một học viên trong danh bạ học viên của tổ chức (ORG-2.1). Không có email / số điện thoại.
type OrgStudentRowDTO struct {
	Student InsightUserDTO `json:"student"`
	// IsMember: đang giữ vai ORG_STUDENT trong tổ chức. Học viên chỉ học lớp / khoá của tổ chức (chưa có vai) có false.
	IsMember bool `json:"is_member"`
	// ClassCount / ActiveClassCount / CourseCount: lớp (đang học) và khoá học của TỔ CHỨC mà học viên tham gia.
	ClassCount       int `json:"class_count"`
	ActiveClassCount int `json:"active_class_count"`
	CourseCount      int `json:"course_count"`
	// OpenAlerts: số cảnh báo đang mở ở các lớp của tổ chức; AlertLevel: high | medium | none (theo lớp nặng nhất).
	OpenAlerts int       `json:"open_alerts"`
	AlertLevel string    `json:"alert_level"`
	JoinedAt   time.Time `json:"joined_at"`
}

type OrgStudentListDTO struct {
	Items    []OrgStudentRowDTO `json:"items"`
	Total    int64              `json:"total"`
	Page     int                `json:"page"`
	PageSize int                `json:"page_size"`
}

// OrgStudentClassDTO: lớp của tổ chức để lọc danh bạ.
type OrgStudentClassDTO struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// OrgStudentCourseDTO: ghi danh của học viên vào một khoá HỌC CỦA TỔ CHỨC.
type OrgStudentCourseDTO struct {
	CourseID           uuid.UUID  `json:"course_id"`
	CourseTitle        string     `json:"course_title"`
	ProgressPercentage float64    `json:"progress_percentage"`
	CompletedLessons   int        `json:"completed_lessons"`
	TotalLessons       int        `json:"total_lessons"`
	EnrolledAt         time.Time  `json:"enrolled_at"`
	LastAccessedAt     *time.Time `json:"last_accessed_at,omitempty"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
}

// OrgStudentFeeItemDTO: một mục (khoá / lớp) của tổ chức trong đơn hàng của học viên.
type OrgStudentFeeItemDTO struct {
	CourseID    uuid.UUID  `json:"course_id"`
	CourseTitle string     `json:"course_title"`
	ClassID     *uuid.UUID `json:"class_id,omitempty"`
	ClassName   *string    `json:"class_name,omitempty"`
	FinalPrice  float64    `json:"final_price"`
}

// OrgStudentOrderDTO: đơn hàng của học viên, CHỈ phần thuộc tổ chức: Amount = tổng các mục của tổ chức (mục khoá / lớp khác
// trong cùng đơn không hiện, không cộng vào Amount).
type OrgStudentOrderDTO struct {
	ID          uuid.UUID              `json:"id"`
	OrderNumber string                 `json:"order_number"`
	Status      string                 `json:"status"`
	Currency    string                 `json:"currency"`
	Amount      float64                `json:"amount"`
	PaidAt      *time.Time             `json:"paid_at,omitempty"`
	CreatedAt   time.Time              `json:"created_at"`
	Items       []OrgStudentFeeItemDTO `json:"items"`
}

// OrgStudentFeesDTO: học phí của học viên tại tổ chức. TotalPaid = tổng Amount của đơn đã hoàn tất (completed).
type OrgStudentFeesDTO struct {
	Orders    []OrgStudentOrderDTO `json:"orders"`
	TotalPaid float64              `json:"total_paid"`
}

// OrgStudentProfileDTO: hồ sơ tổng quan của một học viên tại tổ chức (ORG-2.2). Chỉ dữ liệu phát sinh trong tổ chức; không có
// chuỗi ngày học (hoạt động toàn nền tảng). Fees = nil khi người gọi không có quyền xem học phí (FeesVisible = false).
// FeesOnly = true: người gọi chỉ có quyền học phí (ORG_FINANCE_VIEW, không có quyền đọc học viên) - chỉ có thông tin nhận diện
// (student, is_member, joined_at) và fees; classes / courses / parents luôn rỗng, has_parent = false.
type OrgStudentProfileDTO struct {
	Student     InsightUserDTO           `json:"student"`
	IsMember    bool                     `json:"is_member"`
	JoinedAt    time.Time                `json:"joined_at"`
	FeesOnly    bool                     `json:"fees_only"`
	Classes     []StudentProfileClassDTO `json:"classes"`
	Courses     []OrgStudentCourseDTO    `json:"courses"`
	Parents     []InsightParentDTO       `json:"parents"`
	HasParent   bool                     `json:"has_parent"`
	FeesVisible bool                     `json:"fees_visible"`
	Fees        *OrgStudentFeesDTO       `json:"fees"`
}

// OrgAlertRecomputeDTO: kết quả tính lại cảnh báo mọi lớp active của tổ chức. Queued = true: đã xếp task nền (HTTP 202), các bộ
// đếm bằng 0. Queued = false (môi trường không có hàng đợi): đã chạy đồng bộ, bộ đếm là tổng các lớp (bỏ lớp khoá phí sàn),
// Errors = số lớp tính lỗi (bị bỏ qua, các lớp khác vẫn chạy).
type OrgAlertRecomputeDTO struct {
	Queued bool `json:"queued"`
	// Deduped: tổ chức đã có task tính lại đang chờ / đang chạy (hoặc khoá duy nhất chưa hết hạn), không xếp thêm.
	Deduped bool `json:"deduped"`
	Errors  int  `json:"errors"`
	Classes int  `json:"classes"`
	Opened  int  `json:"opened"`
	Updated int  `json:"updated"`
	Closed  int  `json:"closed"`
}
