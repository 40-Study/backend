package dto

import "github.com/google/uuid"

// WeeklySlotDTO: một khung giờ của lịch tuần (0 = Chủ nhật ... 6 = Thứ bảy, giờ "HH:MM" theo giờ Việt Nam).
type WeeklySlotDTO struct {
	DayOfWeek int    `json:"day_of_week" validate:"min=0,max=6"`
	StartTime string `json:"start_time" validate:"required"`
	EndTime   string `json:"end_time" validate:"required"`
	Room      string `json:"room,omitempty" validate:"max=100"`
}

// ScheduleProposalRequestDTO: POST /api/schedule-proposals. Gửi class_id (lớp đã có) hoặc course_id (đang tạo lớp, chưa có lớp).
type ScheduleProposalRequestDTO struct {
	ClassID   *uuid.UUID      `json:"class_id,omitempty"`
	CourseID  *uuid.UUID      `json:"course_id,omitempty"`
	StartDate string          `json:"start_date" validate:"required"`
	Slots     []WeeklySlotDTO `json:"slots" validate:"required,min=1,max=14,dive"`
	// LessonsPerSession: hiện chỉ hỗ trợ 1 (mỗi buổi lưu một bài; dồn bài khi huỷ đi theo từng bài). Bỏ trống = 1.
	LessonsPerSession int `json:"lessons_per_session,omitempty" validate:"omitempty,min=1,max=1"`
}

// ProposedLessonDTO: một bài của khoá.
type ProposedLessonDTO struct {
	ID           uuid.UUID `json:"id"`
	Title        string    `json:"title"`
	SectionID    uuid.UUID `json:"section_id"`
	SectionTitle string    `json:"section_title"`
}

// ProposedSessionDTO: một buổi của bản đề xuất. lesson_id là bài đầu của buổi (bài được lưu vào buổi khi xác nhận); lessons là mọi bài
// của buổi (một bài). Conflict = trùng giờ với buổi đã có của lớp hoặc của giảng viên lớp (chỉ khi gửi class_id).
type ProposedSessionDTO struct {
	SessionNumber int                 `json:"session_number"`
	Date          string              `json:"date"`
	DayOfWeek     int                 `json:"day_of_week"`
	StartTime     string              `json:"start_time"`
	EndTime       string              `json:"end_time"`
	Room          string              `json:"room,omitempty"`
	LessonID      *uuid.UUID          `json:"lesson_id,omitempty"`
	LessonTitle   *string             `json:"lesson_title,omitempty"`
	SectionID     *uuid.UUID          `json:"section_id,omitempty"`
	Lessons       []ProposedLessonDTO `json:"lessons"`
	Conflict      bool                `json:"conflict"`
}

// ScheduleProposalDTO: bản đề xuất, chưa lưu gì.
type ScheduleProposalDTO struct {
	CourseID          uuid.UUID            `json:"course_id"`
	ClassID           *uuid.UUID           `json:"class_id,omitempty"`
	StartDate         string               `json:"start_date"`
	EndDate           string               `json:"end_date"`
	LessonCount       int                  `json:"lesson_count"`
	LessonsPerSession int                  `json:"lessons_per_session"`
	SessionCount      int                  `json:"session_count"`
	Slots             []WeeklySlotDTO      `json:"slots"`
	Sessions          []ProposedSessionDTO `json:"sessions"`
}

// ConfirmSessionDTO: một buổi giảng viên chốt (có thể đã sửa ngày, giờ, bài).
type ConfirmSessionDTO struct {
	Date      string     `json:"date" validate:"required"`
	StartTime string     `json:"start_time" validate:"required"`
	EndTime   string     `json:"end_time" validate:"required"`
	LessonID  *uuid.UUID `json:"lesson_id,omitempty"`
	Room      string     `json:"room,omitempty" validate:"max=100"`
}

// ConfirmSchedulePlanDTO: POST /api/classes/:classId/schedule-plan. Lưu lịch tuần (slots) và sinh đúng các buổi trong sessions, một lần.
type ConfirmSchedulePlanDTO struct {
	StartDate string              `json:"start_date" validate:"required"`
	Slots     []WeeklySlotDTO     `json:"slots" validate:"required,min=1,max=14,dive"`
	Sessions  []ConfirmSessionDTO `json:"sessions" validate:"required,min=1,max=500,dive"`
}

// ConfirmSchedulePlanResultDTO: lịch tuần và các buổi vừa lưu.
type ConfirmSchedulePlanResultDTO struct {
	ClassID      uuid.UUID                  `json:"class_id"`
	StartDate    string                     `json:"start_date"`
	EndDate      string                     `json:"end_date"`
	SessionCount int                        `json:"session_count"`
	Schedules    []ClassScheduleResponseDTO `json:"schedules"`
	Sessions     []ClassSessionResponseDTO  `json:"sessions"`
}

// SessionCancelResultDTO: kết quả huỷ buổi. MakeupSession có khi buổi huỷ có bài (bài dồn sang buổi sau, thêm buổi bù cuối lịch).
type SessionCancelResultDTO struct {
	CancelledSessionID uuid.UUID                `json:"cancelled_session_id"`
	ShiftedSessions    int                      `json:"shifted_sessions"`
	MakeupSession      *ClassSessionResponseDTO `json:"makeup_session,omitempty"`
	ClassEndDate       *string                  `json:"class_end_date,omitempty"`
}
