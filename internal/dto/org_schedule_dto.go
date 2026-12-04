package dto

import "github.com/google/uuid"

// Loại xung đột lịch của tổ chức (OrgScheduleConflictDTO.Type).
const (
	OrgConflictTeacher = "teacher" // một giảng viên có hai buổi chồng giờ cùng ngày
	OrgConflictRoom    = "room"    // một phòng có hai buổi chồng giờ cùng ngày
)

// OrgScheduleEntryDTO: một buổi học của lớp thuộc tổ chức. Các trường dùng chung với TimetableEntryDTO (session_id, class_*,
// date, start_time, end_time, room, topic, status, teacher_name) có cùng tên và nghĩa để web vẽ bằng cùng một bộ dựng lịch;
// Room là nhãn hiển thị "Phòng · Chi nhánh". Giảng viên của buổi = giảng viên dạy thay (nếu có), không thì giảng viên chính.
type OrgScheduleEntryDTO struct {
	SessionID    uuid.UUID  `json:"session_id"`
	ClassID      uuid.UUID  `json:"class_id"`
	ClassName    string     `json:"class_name"`
	DayOfWeek    int        `json:"day_of_week"`
	Date         string     `json:"date"`
	StartTime    string     `json:"start_time"`
	EndTime      string     `json:"end_time"`
	Status       string     `json:"status"`
	Topic        *string    `json:"topic,omitempty"`
	TeacherID    *uuid.UUID `json:"teacher_id,omitempty"`
	TeacherName  string     `json:"teacher_name,omitempty"`
	IsSubstitute bool       `json:"is_substitute"`
	// RoomID là phòng hiệu lực: phòng riêng của buổi, không có thì phòng mặc định của lớp.
	RoomID     *uuid.UUID `json:"room_id,omitempty"`
	Room       string     `json:"room,omitempty"`
	BranchID   *uuid.UUID `json:"branch_id,omitempty"`
	BranchName string     `json:"branch_name,omitempty"`
	// HasConflict: buổi này nằm trong ít nhất một xung đột của danh sách conflicts.
	HasConflict bool `json:"has_conflict"`
}

// OrgScheduleConflictSessionDTO: một buổi tham gia xung đột.
type OrgScheduleConflictSessionDTO struct {
	SessionID uuid.UUID `json:"session_id"`
	ClassID   uuid.UUID `json:"class_id"`
	ClassName string    `json:"class_name"`
	StartTime string    `json:"start_time"`
	EndTime   string    `json:"end_time"`
}

// OrgScheduleConflictDTO: hai buổi chồng giờ cùng giảng viên hoặc cùng phòng. Chỉ là cảnh báo, không chặn thao tác.
type OrgScheduleConflictDTO struct {
	Type         string                           `json:"type"` // teacher | room
	Date         string                           `json:"date"`
	ResourceID   uuid.UUID                        `json:"resource_id"`
	ResourceName string                           `json:"resource_name"`
	Sessions     [2]OrgScheduleConflictSessionDTO `json:"sessions"`
}

type OrgScheduleResponseDTO struct {
	From      string                   `json:"from"`
	To        string                   `json:"to"`
	Entries   []OrgScheduleEntryDTO    `json:"entries"`
	Conflicts []OrgScheduleConflictDTO `json:"conflicts"`
}

// SessionConflictWarningDTO: cảnh báo trên phản hồi tạo/sửa buổi học của lớp thuộc tổ chức (mảng `warnings`).
// Mô tả đúng buổi vừa lưu và buổi còn lại bị chồng.
type SessionConflictWarningDTO struct {
	Type         string `json:"type"` // teacher | room
	ResourceName string `json:"resource_name"`
	Message      string `json:"message"`
	// Other: buổi còn lại trong cặp chồng giờ.
	Other OrgScheduleConflictSessionDTO `json:"other"`
}
