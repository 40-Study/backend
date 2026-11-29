package dto

import "time"

// DTO cho các route chỉ-đọc mới của phụ huynh về LỚP HỌC của con (#11, #12). Client là app mobile nên tên trường
// (snake_case) là contract cố định — đổi tên là phá app.

// ParentChildClassItemDto - một lớp con đang/đã học (GET /parent/children/:id/classes).
type ParentChildClassItemDto struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	CourseID *string `json:"course_id"`
	// TeacherName/InstructorID: giảng viên chính của lớp (rỗng nếu lớp chưa có giảng viên).
	TeacherName  string `json:"teacher_name"`
	InstructorID string `json:"instructor_id"`
	// ScheduleSummary: tóm tắt lịch lặp tuần, vd "T2, T4 · 19:00–20:30"; rỗng nếu lớp không có lịch.
	ScheduleSummary string `json:"schedule_summary"`
	Status          string `json:"status"` // trạng thái lớp: draft, active, archived
}

// ParentChildClassesResponseDto - danh sách lớp, phân trang như /assignments.
type ParentChildClassesResponseDto struct {
	Items    []ParentChildClassItemDto `json:"items"`
	Total    int64                     `json:"total"`
	Page     int                       `json:"page"`
	PageSize int                       `json:"page_size"`
}

// ParentChildTeacherDto - giảng viên chính của lớp.
type ParentChildTeacherDto struct {
	InstructorID string  `json:"instructor_id"`
	Name         string  `json:"name"`
	AvatarURL    *string `json:"avatar_url"`
}

// ParentChildClassSessionDto - một buổi học của lớp kèm trạng thái điểm danh CỦA CON (null = chưa điểm danh).
type ParentChildClassSessionDto struct {
	ID               string    `json:"id"`
	Title            string    `json:"title"`
	StartTime        time.Time `json:"start_time"`
	EndTime          time.Time `json:"end_time"`
	Status           string    `json:"status"`            // scheduled, in_progress, completed, cancelled
	AttendanceStatus *string   `json:"attendance_status"` // present, absent, late, excused hoặc null
}

// ParentChildClassGradeDto - một đầu điểm của con trong lớp.
type ParentChildClassGradeDto struct {
	AssignmentID *string   `json:"assignment_id"` // null với điểm không gắn bài tập (giữa kỳ, chuyên cần, ...)
	Title        string    `json:"title"`
	Score        float64   `json:"score"`
	MaxScore     float64   `json:"max_score"`
	GradedAt     time.Time `json:"graded_at"`
}

// ParentChildClassAttendanceDto - tổng hợp điểm danh của con trong lớp (cùng định nghĩa với /attendance:
// total_sessions = số buổi đã có bản ghi điểm danh).
type ParentChildClassAttendanceDto struct {
	TotalSessions int `json:"total_sessions"`
	Present       int `json:"present"`
	Absent        int `json:"absent"`
	Late          int `json:"late"`
	Excused       int `json:"excused"`
}

// ParentChildClassDetailDto - GET /parent/children/:id/classes/:classId.
type ParentChildClassDetailDto struct {
	ID         string                        `json:"id"`
	Name       string                        `json:"name"`
	CourseID   *string                       `json:"course_id"`
	Status     string                        `json:"status"`
	Teacher    *ParentChildTeacherDto        `json:"teacher"`
	Sessions   []ParentChildClassSessionDto  `json:"sessions"`
	Grades     []ParentChildClassGradeDto    `json:"grades"`
	Attendance ParentChildClassAttendanceDto `json:"attendance"`
}
