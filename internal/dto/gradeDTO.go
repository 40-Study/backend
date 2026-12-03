package dto

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// ============================================================================
// GRADE COLUMN
// ============================================================================

type CreateGradeColumnDTO struct {
	Name         string  `json:"name" validate:"required,min=1,max=100"`
	GradeType    string  `json:"grade_type" validate:"required,oneof=assignment quiz midterm final attendance participation project other"`
	Weight       float64 `json:"weight" validate:"required,gt=0,lte=1"` // phân số: 0.3 = 30%
	MaxScore     float64 `json:"max_score,omitempty"`
	DisplayOrder int     `json:"display_order"`
	IsRequired   *bool   `json:"is_required,omitempty"`
}

type UpdateGradeColumnDTO struct {
	Name         *string  `json:"name" validate:"omitempty,min=1,max=100"`
	GradeType    *string  `json:"grade_type" validate:"omitempty,oneof=assignment quiz midterm final attendance participation project other"`
	Weight       *float64 `json:"weight" validate:"omitempty,gt=0,lte=1"`
	MaxScore     *float64 `json:"max_score" validate:"omitempty,gt=0"`
	DisplayOrder *int     `json:"display_order"`
	IsRequired   *bool    `json:"is_required"`
	// Force: xác nhận đổi max_score của cột ĐÃ có điểm. Điểm đã nhập giữ nguyên số (8 trên thang 10 thành 8 trên
	// thang mới), nên thiếu force thì 409 GRADE_COLUMN_HAS_GRADES.
	Force bool `json:"force"`
}

type GradeColumnResponseDTO struct {
	ID           uuid.UUID       `json:"id"`
	ClassID      uuid.UUID       `json:"class_id"`
	Name         string          `json:"name"`
	GradeType    string          `json:"grade_type"`
	Weight       decimal.Decimal `json:"weight"`
	MaxScore     decimal.Decimal `json:"max_score"`
	DisplayOrder int             `json:"display_order"`
	IsRequired   bool            `json:"is_required"`
}

type ReorderGradeColumnsDTO struct {
	ColumnIDs []string `json:"column_ids" validate:"required,min=1"`
}

// ============================================================================
// GRADE
// ============================================================================

type CreateGradeDTO struct {
	StudentID string `json:"student_id" validate:"required,uuid"`
	// ColumnID: cột điểm của sổ điểm. Có thì tên/loại/max/trọng số lấy theo cột (title, grade_type, max_score
	// gửi kèm bị bỏ qua). Không có (client cũ) thì vẫn nhận title + grade_type và tự nối vào cột cùng tên + loại.
	ColumnID  string `json:"column_id,omitempty" validate:"omitempty,uuid"`
	GradeType string `json:"grade_type" validate:"required_without=ColumnID,omitempty,oneof=assignment quiz midterm final attendance participation project other"`
	Title     string `json:"title" validate:"required_without=ColumnID,omitempty,min=1,max=255"`
	// Score là con trỏ: required trên số không-con-trỏ coi 0 là "thiếu" (điểm 0 của bài làm sai hết bị 400),
	// còn gte=0 một mình lại để body thiếu `score` ghi thầm thành 0. Con trỏ + required tách được hai trường hợp:
	// thiếu field thì 400, gửi 0 thì hợp lệ.
	Score        *float64 `json:"score" validate:"required,gte=0"`
	MaxScore     float64  `json:"max_score" validate:"required_without=ColumnID,omitempty,gt=0"`
	Weight       float64  `json:"weight,omitempty"`
	AssignmentID string   `json:"assignment_id,omitempty" validate:"omitempty,uuid"`
	QuizID       string   `json:"quiz_id,omitempty" validate:"omitempty,uuid"`
	SessionID    string   `json:"session_id,omitempty" validate:"omitempty,uuid"`
	Feedback     string   `json:"feedback,omitempty"`
}

type UpdateGradeDTO struct {
	// ColumnID: gắn (hoặc chuyển) điểm vào một cột của cùng lớp. Điểm đã gắn cột thì max_score/weight theo cột,
	// max_score/weight gửi kèm bị bỏ qua.
	ColumnID *string  `json:"column_id" validate:"omitempty,uuid"`
	Score    *float64 `json:"score"`
	MaxScore *float64 `json:"max_score"`
	Weight   *float64 `json:"weight"`
	Feedback *string  `json:"feedback"`
	IsFinal  *bool    `json:"is_final"`
}

type BulkCreateGradesDTO struct {
	Grades []CreateGradeDTO `json:"grades" validate:"required,min=1,dive"`
}

type GradeResponseDTO struct {
	ID          uuid.UUID `json:"id"`
	StudentID   uuid.UUID `json:"student_id"`
	StudentName string    `json:"student_name"`
	ClassID     uuid.UUID `json:"class_id"`
	// ClassName: tên lớp để trang "Điểm của tôi" nhóm điểm theo lớp mà không phải gọi thêm từng lớp. Rỗng khi
	// truy vấn không Preload lớp (gradebook của giảng viên đã ở trong ngữ cảnh một lớp nên không cần).
	ClassName    string     `json:"class_name,omitempty"`
	AssignmentID *uuid.UUID `json:"assignment_id,omitempty"`
	QuizID       *uuid.UUID `json:"quiz_id,omitempty"`
	SessionID    *uuid.UUID `json:"session_id,omitempty"`
	// ColumnID: null khi điểm cũ chưa nối được vào cột nào (client cũ vẫn nối theo title + grade_type).
	ColumnID  *uuid.UUID      `json:"column_id"`
	GradeType string          `json:"grade_type"`
	Title     string          `json:"title"`
	Score     decimal.Decimal `json:"score"`
	MaxScore  decimal.Decimal `json:"max_score"`
	Weight    decimal.Decimal `json:"weight"`
	GradedBy  uuid.UUID       `json:"graded_by"`
	// GradedByName: họ tên (hoặc username) người chấm, để web hiển thị "Chấm bởi …". Rỗng khi chưa nạp được người chấm.
	GradedByName string    `json:"graded_by_name"`
	GradedAt     time.Time `json:"graded_at"`
	Feedback     *string   `json:"feedback,omitempty"`
	IsFinal      bool      `json:"is_final"`
}

type GradeBookDTO struct {
	ClassID uuid.UUID `json:"class_id"`
	// IsFinalized: điểm tổng kết đã chốt; mọi thao tác sửa điểm/cột trả 409 GRADES_FINALIZED.
	IsFinalized bool                     `json:"is_finalized"`
	Columns     []GradeColumnResponseDTO `json:"columns"`
	Students    []StudentGradeRowDTO     `json:"students"`
}

// StudentGradeRowDTO: một dòng cho MỖI học viên đang học lớp; chưa có điểm thì Grades là [] (không phải null).
type StudentGradeRowDTO struct {
	StudentID   uuid.UUID `json:"student_id"`
	StudentName string    `json:"student_name"`
	// MembershipStatus: "active" cho học viên đang học; "dropped"/"completed"… (theo student_classes) hoặc "removed"
	// cho người không còn học nhưng còn điểm trong lớp (vẫn hiện để màn chấm bài xem/sửa được điểm).
	MembershipStatus string             `json:"membership_status"`
	Grades           []GradeResponseDTO `json:"grades"`
}

// ============================================================================
// FINAL GRADE
// ============================================================================

type FinalGradeResponseDTO struct {
	ID              uuid.UUID        `json:"id"`
	StudentID       uuid.UUID        `json:"student_id"`
	StudentName     string           `json:"student_name"`
	ClassID         uuid.UUID        `json:"class_id"`
	WeightedAverage decimal.Decimal  `json:"weighted_average"`
	LetterGrade     *string          `json:"letter_grade,omitempty"`
	GPA             *decimal.Decimal `json:"gpa,omitempty"`
	Rank            *int             `json:"rank,omitempty"`
	Status          string           `json:"status"`
	Notes           *string          `json:"notes,omitempty"`
	CalculatedAt    time.Time        `json:"calculated_at"`
	FinalizedAt     *time.Time       `json:"finalized_at,omitempty"`
	// true khi letter_grade/gpa là giá trị giảng viên sửa tay (tính lại/chốt giữ nguyên), false khi tính từ điểm.
	LetterGradeOverridden bool `json:"letter_grade_overridden"`
	GPAOverridden         bool `json:"gpa_overridden"`
}

// UpdateFinalGradeDTO: letter_grade và gpa theo quy ước clearable_update_dto.go — vắng mặt: giữ nguyên; null hoặc "":
// bỏ sửa tay, quay về giá trị tính từ điểm; có giá trị: sửa tay (đặt cờ *_overridden). notes: null/vắng = giữ nguyên.
type UpdateFinalGradeDTO struct {
	LetterGrade *string  `json:"letter_grade"`
	GPA         *float64 `json:"gpa"`
	Notes       *string  `json:"notes"`

	LetterGradeCleared bool `json:"-"`
	GPACleared         bool `json:"-"`
}
