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
