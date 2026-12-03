package dto

import "github.com/google/uuid"

// OpenClassDTO: một lớp đang mở của khoá học, hiển thị cho học viên TRƯỚC khi mua (GET /courses/:course_id/open-classes).
// Chỉ dữ liệu công khai: không có danh sách học viên hay thông tin riêng tư.
type OpenClassDTO struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description *string   `json:"description"`
	// StartDate/EndDate: ngày lịch "2006-01-02" (cột DATE), null khi không giới hạn.
	StartDate *string `json:"start_date"`
	EndDate   *string `json:"end_date"`
	// MaxStudents null = không giới hạn; SeatsLeft null khi MaxStudents null.
	MaxStudents      *int                  `json:"max_students"`
	StudentCount     int                   `json:"student_count"`
	SeatsLeft        *int                  `json:"seats_left"`
	IsFull           bool                  `json:"is_full"`
	OrganizationName *string               `json:"organization_name"`
	Teachers         []OpenClassTeacher    `json:"teachers"`
	Schedules        []OpenClassSchedule   `json:"schedules"`
	NextSession      *OpenClassNextSession `json:"next_session"`
	// IsMember: người gọi đã ở trong lớp (luôn false với khách).
	IsMember bool `json:"is_member"`
}

type OpenClassTeacher struct {
	ID       uuid.UUID `json:"id"`
	FullName string    `json:"full_name"`
}

// OpenClassSchedule: một lịch học định kỳ đang hoạt động. DayOfWeek 0=Chủ nhật ... 6=Thứ bảy; giờ "HH:MM".
type OpenClassSchedule struct {
	DayOfWeek      int     `json:"day_of_week"`
	StartTime      string  `json:"start_time"`
	EndTime        string  `json:"end_time"`
	Room           *string `json:"room"`
	EffectiveFrom  *string `json:"effective_from"`
	EffectiveUntil *string `json:"effective_until"`
}

// OpenClassNextSession: buổi học kế tiếp (giờ VN), từ buổi đã tạo hoặc suy ra từ lịch định kỳ khi lớp chưa có buổi nào.
type OpenClassNextSession struct {
	Date      string `json:"date"`
	StartTime string `json:"start_time"`
	EndTime   string `json:"end_time"`
}

// MyClassDTO: lớp người gọi đang học trong một khoá (GET /courses/:course_id/my-class; "data" null khi chưa có lớp).
// Status là trạng thái của lớp (active/archived/...), IsEnded = lớp đã qua end_date.
type MyClassDTO struct {
	ClassID   uuid.UUID `json:"class_id"`
	ClassName string    `json:"class_name"`
	Status    string    `json:"status"`
	IsEnded   bool      `json:"is_ended"`
	// PartnerLocked: trung tâm của lớp đang hết hạn phí sàn — học viên vẫn là thành viên nhưng tạm không vào lớp được.
	PartnerLocked bool `json:"partner_locked"`
}
