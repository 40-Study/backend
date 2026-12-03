package dto

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// ============================================================================
// QUIZ
// ============================================================================

type CreateQuizDTO struct {
	LessonID           string `json:"lesson_id" validate:"omitempty,uuid"`
	CourseID           string `json:"course_id" validate:"omitempty,uuid"`
	SessionID          string `json:"session_id" validate:"omitempty,uuid"`
	Title              string `json:"title" validate:"required,min=3,max=255"`
	Description        string `json:"description,omitempty"`
	TimeLimitMins      *int   `json:"time_limit_minutes,omitempty"`
	PassPercentage     *float64 `json:"pass_percentage,omitempty" validate:"omitnil,gte=0,lte=100"`
	MaxAttempts        *int   `json:"max_attempts,omitempty" validate:"omitnil,gte=1,lte=100"`
	TriggerType        string `json:"trigger_type" validate:"omitempty,oneof=manual scheduled ai_triggered video_checkpoint"`
	ScheduledAt        string `json:"scheduled_at,omitempty"`
	VideoTimestamp     *int   `json:"video_timestamp,omitempty"`
	ShuffleQuestions   *bool  `json:"shuffle_questions,omitempty"`
	ShuffleAnswers     *bool  `json:"shuffle_answers,omitempty"`
	ShowCorrectAnswers *bool  `json:"show_correct_answers,omitempty"`
}

type UpdateQuizDTO struct {
	Title              *string  `json:"title" validate:"omitempty,min=3,max=255"`
	Description        *string  `json:"description"`
	TimeLimitMins      *int     `json:"time_limit_minutes"`
	PassPercentage     *float64 `json:"pass_percentage" validate:"omitnil,gte=0,lte=100"`
	MaxAttempts        *int     `json:"max_attempts" validate:"omitnil,gte=1,lte=100"`
	TriggerType        *string  `json:"trigger_type" validate:"omitempty,oneof=manual scheduled ai_triggered video_checkpoint"`
	ScheduledAt        *string  `json:"scheduled_at"`
	VideoTimestamp     *int     `json:"video_timestamp"`
	ShuffleQuestions   *bool    `json:"shuffle_questions"`
	ShuffleAnswers     *bool    `json:"shuffle_answers"`
	ShowCorrectAnswers *bool    `json:"show_correct_answers"`
}

type QuizResponseDTO struct {
	ID                 uuid.UUID        `json:"id"`
	LessonID           *uuid.UUID       `json:"lesson_id,omitempty"`
	CourseID           *uuid.UUID       `json:"course_id,omitempty"`
	SessionID          *uuid.UUID       `json:"session_id,omitempty"`
	Title              string           `json:"title"`
	Description        *string          `json:"description,omitempty"`
	TimeLimitMins      *int             `json:"time_limit_minutes,omitempty"`
	PassPercentage     decimal.Decimal  `json:"pass_percentage"`
	MaxAttempts        *int             `json:"max_attempts,omitempty"`
	TriggerType        string           `json:"trigger_type"`
	ScheduledAt        *time.Time       `json:"scheduled_at,omitempty"`
	VideoTimestamp     *int             `json:"video_timestamp,omitempty"`
	ShuffleQuestions   bool             `json:"shuffle_questions"`
	ShuffleAnswers     bool             `json:"shuffle_answers"`
	ShowCorrectAnswers bool             `json:"show_correct_answers"`
	QuestionCount      int              `json:"question_count"`
	AttemptCount       int              `json:"attempt_count,omitempty"`
	CreatedAt          time.Time        `json:"created_at"`
	UpdatedAt          time.Time        `json:"updated_at"`
}

type QuizListDTO struct {
	Data     []QuizResponseDTO `json:"data"`
	Total    int64             `json:"total"`
	Page     int               `json:"page"`
	PageSize int               `json:"page_size"`
}

type QuizDetailDTO struct {
	QuizResponseDTO
	Questions []QuestionResponseDTO `json:"questions"`
}

// ============================================================================
// QUESTION
// ============================================================================

type CreateQuestionDTO struct {
	QuestionText string              `json:"question_text" validate:"required"`
	QuestionType string              `json:"question_type" validate:"required,oneof=single_choice multiple_choice true_false fill_blank essay"`
	Explanation  string              `json:"explanation,omitempty"`
	Points       *float64            `json:"points,omitempty"`
	DisplayOrder int                 `json:"display_order"`
	ImageURL     string              `json:"image_url,omitempty"`
	Answers      []CreateAnswerDTO   `json:"answers" validate:"required_unless=QuestionType essay,dive"`
}

type UpdateQuestionDTO struct {
	QuestionText *string           `json:"question_text"`
	QuestionType *string           `json:"question_type" validate:"omitempty,oneof=single_choice multiple_choice true_false fill_blank essay"`
	Explanation  *string           `json:"explanation"`
	Points       *float64          `json:"points"`
	DisplayOrder *int              `json:"display_order"`
	ImageURL     *string           `json:"image_url"`
	Answers      []CreateAnswerDTO `json:"answers,omitempty"`
}

type CreateAnswerDTO struct {
	AnswerText   string `json:"answer_text" validate:"required"`
	IsCorrect    bool   `json:"is_correct"`
	DisplayOrder int    `json:"display_order"`
}

type QuestionResponseDTO struct {
	ID           uuid.UUID           `json:"id"`
	QuizID       uuid.UUID           `json:"quiz_id"`
	QuestionText string              `json:"question_text"`
	QuestionType string              `json:"question_type"`
	Explanation  *string             `json:"explanation,omitempty"`
	Points       decimal.Decimal     `json:"points"`
	DisplayOrder int                 `json:"display_order"`
	ImageURL     *string             `json:"image_url,omitempty"`
	Answers      []AnswerResponseDTO `json:"answers"`
}

type AnswerResponseDTO struct {
	ID         uuid.UUID `json:"id"`
	AnswerText string    `json:"answer_text"`
	// IsCorrect (B-3, review vòng 2): đổi thành pointer — nil = bị GIẤU khỏi người xem không
	// phải chủ khoá học/instructor/admin (GET /quizzes/:id, GET /quizzes/:id/questions, trước
	// khi nộp bài). Trước bản vá này field là `bool` với `omitempty`: `false` bị omitempty ẩn đi
	// (vô tình) nhưng `true` luôn hiện — nghĩa là "biết field bị thiếu = đáp án đó SAI", một
	// side-channel lộ đáp án còn tệ hơn cả để lộ thẳng. LƯU Ý cho web: field này giờ optional,
	// QuizAnswer.is_correct phía FE phải đổi sang kiểu optional (team-lead đã báo web riêng).
	IsCorrect    *bool `json:"is_correct,omitempty"`
	DisplayOrder int   `json:"display_order"`
}

type ReorderQuestionsDTO struct {
	QuestionIDs []string `json:"question_ids" validate:"required,min=1"`
}

type BulkCreateQuestionsDTO struct {
	Questions []CreateQuestionDTO `json:"questions" validate:"required,min=1,dive"`
}

// ============================================================================
// QUIZ ATTEMPT
// ============================================================================

// StartQuizDTO là body của POST /quizzes/:id/start (Phase 1 §6). Optional — thiếu hoặc rỗng
// mặc định "official", đúng ý contract "mặc định official".
type StartQuizDTO struct {
	Mode string `json:"mode" validate:"omitempty,oneof=official practice"`
}

type StartQuizResponseDTO struct {
	AttemptID     uuid.UUID             `json:"attempt_id"`
	QuizID        uuid.UUID             `json:"quiz_id"`
	Title         string                `json:"title"`
	TimeLimitMins *int                  `json:"time_limit_minutes,omitempty"`
	Questions     []AttemptQuestionDTO  `json:"questions"`
	StartedAt     time.Time             `json:"started_at"`
	// Mode (Phase 1 §6): "official" | "practice" — phản hồi lại đúng chế độ đã bắt đầu.
	Mode string `json:"mode"`
}

type AttemptQuestionDTO struct {
	ID           uuid.UUID           `json:"id"`
	QuestionText string              `json:"question_text"`
	QuestionType string              `json:"question_type"`
	Points       decimal.Decimal     `json:"points"`
	DisplayOrder int                 `json:"display_order"`
	ImageURL     *string             `json:"image_url,omitempty"`
	Answers      []AttemptAnswerDTO  `json:"answers"`
}

type AttemptAnswerDTO struct {
	ID           uuid.UUID `json:"id"`
	AnswerText   string    `json:"answer_text"`
	DisplayOrder int       `json:"display_order"`
}

type SubmitQuizDTO struct {
	Answers []SubmitAnswerDTO `json:"answers" validate:"required"`
	// AttemptID (CAO-6, review vòng 2): optional — client (đã nhận attempt_id từ POST
	// /quizzes/:id/start) gửi lại để nộp ĐÚNG attempt đang dở, tránh mơ hồ khi người dùng có
	// CẢ MỘT attempt "official" VÀ một attempt "practice" cùng dang dở cho cùng quiz (ví dụ mở
	// hai tab). Không gửi (client cũ) → giữ hành vi cũ: chọn attempt dang dở MỚI NHẤT.
	AttemptID *string `json:"attempt_id" validate:"omitempty,uuid"`
}

type SubmitAnswerDTO struct {
	QuestionID        string   `json:"question_id" validate:"required,uuid"`
	SelectedAnswerIDs []string `json:"selected_answer_ids,omitempty"`
	TextAnswer        string   `json:"text_answer,omitempty"`
}

type SaveAnswerDTO struct {
	QuestionID        string   `json:"question_id" validate:"required,uuid"`
	SelectedAnswerIDs []string `json:"selected_answer_ids,omitempty"`
	TextAnswer        string   `json:"text_answer,omitempty"`
}

type QuizAttemptResponseDTO struct {
	ID            uuid.UUID        `json:"id"`
	UserID        uuid.UUID        `json:"user_id"`
	QuizID        uuid.UUID        `json:"quiz_id"`
	// Mode (QA S4): "official" | "practice" | "contest" — client cần để không đếm bài luyện tập
	// vào "số lần làm chính thức còn lại". Không omitempty: cột NOT NULL default 'official'.
	Mode          string           `json:"mode"`
	Score         *decimal.Decimal `json:"score,omitempty"`
	TotalPoints   *decimal.Decimal `json:"total_points,omitempty"`
	Percentage    *decimal.Decimal `json:"percentage,omitempty"`
	IsPassed      *bool            `json:"is_passed,omitempty"`
	TimeSpentSecs *int             `json:"time_spent_seconds,omitempty"`
	StartedAt     time.Time        `json:"started_at"`
	CompletedAt   *time.Time       `json:"completed_at,omitempty"`
}

// QuizHistoryItemDTO: một lượt làm quiz trong GET /me/quiz-history, kèm tên quiz và khoá để client hiện danh sách không cần
// gọi thêm. course_* vắng khi quiz không gắn khoá (quiz độc lập) hoặc khoá đã xoá.
type QuizHistoryItemDTO struct {
	QuizAttemptResponseDTO
	QuizTitle   string     `json:"quiz_title"`
	LessonID    *uuid.UUID `json:"lesson_id,omitempty"`
	LessonTitle *string    `json:"lesson_title,omitempty"`
	CourseID    *uuid.UUID `json:"course_id,omitempty"`
	CourseTitle *string    `json:"course_title,omitempty"`
}

type QuizAttemptDetailDTO struct {
	QuizAttemptResponseDTO
	Answers []QuizAttemptAnswerDTO `json:"answers"`
	// AnswersHidden (QA6, contract C10): true khi giảng viên tắt show_correct_answers và người xem không phải người quản lý
	// quiz: mọi dòng trong Answers khi đó có correct_answer_ids = null và explanation = null.
	AnswersHidden bool `json:"answers_hidden"`
	// SavedAnswers: đáp án đang làm dở đã lưu qua POST /attempts/:attemptId/save-answer, để client khôi phục khi mở lại bài.
	// Chỉ GET /attempts/:attemptId/progress điền ([] khi chưa lưu gì, đã nộp, hoặc người xem không phải chủ bài làm).
	SavedAnswers *[]SaveAnswerDTO `json:"saved_answers,omitempty"`
}

type QuizAttemptAnswerDTO struct {
	ID                uuid.UUID       `json:"id"`
	QuestionID        uuid.UUID       `json:"question_id"`
	QuestionText      string          `json:"question_text"`
	SelectedAnswerIDs []string        `json:"selected_answer_ids"`
	TextAnswer        *string         `json:"text_answer,omitempty"`
	IsCorrect         *bool           `json:"is_correct,omitempty"`
	PointsEarned      decimal.Decimal `json:"points_earned"`
	CorrectAnswerIDs  []string        `json:"correct_answer_ids,omitempty"`
	Explanation       *string         `json:"explanation,omitempty"`
	// Chỉ review bài thi cuộc thi điền (contract ĐÍNH CHÍNH 3); review quiz thường để nil nên vắng.
	// Con trỏ để với cuộc thi, mảng rỗng vẫn ra "[]" thay vì bị omitempty bỏ đi.
	QuestionType    string                   `json:"question_type,omitempty"`
	Options         *[]ReviewAnswerOptionDTO `json:"options,omitempty"`
	AcceptedAnswers *[]string                `json:"accepted_answers,omitempty"`

	// AnswersHidden (QA6, contract C10): đặt true thì JSON ghi RÕ correct_answer_ids, explanation, is_correct và
	// points_earned là null (không bỏ vắng như omitempty), để web phân biệt "giảng viên đã ẩn" với "câu này chưa có đáp án
	// để hiện". Không ra JSON.
	AnswersHidden bool `json:"-"`
}

// MarshalJSON: dòng đã ẩn đáp án ghi null tường minh cho correct_answer_ids, explanation, is_correct và points_earned
// (hai trường sau lộ đáp án đúng của từng câu); dòng thường giữ nguyên dạng cũ.
func (a QuizAttemptAnswerDTO) MarshalJSON() ([]byte, error) {
	type plain QuizAttemptAnswerDTO
	if !a.AnswersHidden {
		return json.Marshal(plain(a))
	}
	// Field cùng tên JSON ở tầng nông hơn thắng field của plain (encoding/json), nên các field dưới ghi null thay vì giá trị/omitempty.
	return json.Marshal(struct {
		plain
		CorrectAnswerIDs []string `json:"correct_answer_ids"`
		Explanation      *string  `json:"explanation"`
		IsCorrect        *bool    `json:"is_correct"`
		PointsEarned     *string  `json:"points_earned"`
	}{plain: plain(a)})
}

// ReviewAnswerOptionDTO — một lựa chọn của câu hỏi trong phần xem lại bài (đã qua giờ mở đáp án).
type ReviewAnswerOptionDTO struct {
	ID           uuid.UUID `json:"id"`
	AnswerText   string    `json:"answer_text"`
	DisplayOrder int       `json:"display_order"`
}

type QuizResultsDTO struct {
	QuizID       uuid.UUID                `json:"quiz_id"`
	Title        string                   `json:"title"`
	TotalStudents int                     `json:"total_students"`
	Attempts     []QuizAttemptResponseDTO `json:"attempts"`
}

type QuizStatisticsDTO struct {
	QuizID          uuid.UUID       `json:"quiz_id"`
	Title           string          `json:"title"`
	TotalAttempts   int             `json:"total_attempts"`
	AverageScore    decimal.Decimal `json:"average_score"`
	HighestScore    decimal.Decimal `json:"highest_score"`
	LowestScore     decimal.Decimal `json:"lowest_score"`
	PassRate        decimal.Decimal `json:"pass_rate"`
	AverageTimeSecs int             `json:"average_time_seconds"`
}
