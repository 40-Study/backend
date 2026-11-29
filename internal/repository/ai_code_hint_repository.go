package repository

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// AICodeHintRepository (lane BE-AI): truy vấn chỉ-đọc cho POST /api/ai/code-hint. Mọi truy vấn bài nộp đều lọc
// theo user_id của người gọi, nên id bài nộp của người khác trả "không thấy" như id không tồn tại.
type AICodeHintRepository struct {
	db *gorm.DB
}

func NewAICodeHintRepository(db *gorm.DB) *AICodeHintRepository {
	return &AICodeHintRepository{db: db}
}

// HintLessonContent: phần của lesson_contents cần để tìm bài tập; nil khi không có nội dung đó.
type HintLessonContent struct {
	LessonID   uuid.UUID
	Type       string
	ExerciseID *uuid.UUID
}

func (r *AICodeHintRepository) LessonContent(ctx context.Context, contentID uuid.UUID) (*HintLessonContent, error) {
	var row model.LessonContent
	err := r.db.WithContext(ctx).Select("id", "lesson_id", "type", "exercise_id").First(&row, "id = ?", contentID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &HintLessonContent{LessonID: row.LessonID, Type: row.Type, ExerciseID: row.ExerciseID}, nil
}

// AssignmentVerdict: verdict bài nộp của user cho assignment. submissionID != nil -> đúng bài nộp đó (found=false
// nếu không phải của user/assignment này); nil -> bài nộp ĐÃ chấm gần nhất (found=true, verdict "" nếu chưa có).
func (r *AICodeHintRepository) AssignmentVerdict(ctx context.Context, assignmentID, userID uuid.UUID, submissionID *uuid.UUID) (string, bool, error) {
	q := r.db.WithContext(ctx).Model(&model.Submission{}).Where("assignment_id = ? AND user_id = ?", assignmentID, userID)
	return latestVerdict(q, submissionID)
}

// ExerciseVerdict: như AssignmentVerdict cho exercise_submissions (bài tập trong bài học).
func (r *AICodeHintRepository) ExerciseVerdict(ctx context.Context, exerciseID, userID uuid.UUID, submissionID *uuid.UUID) (string, bool, error) {
	q := r.db.WithContext(ctx).Model(&model.ExerciseSubmission{}).Where("exercise_id = ? AND user_id = ?", exerciseID, userID)
	return latestVerdict(q, submissionID)
}

func latestVerdict(q *gorm.DB, submissionID *uuid.UUID) (string, bool, error) {
	var verdicts []string
	if submissionID != nil {
		if err := q.Where("id = ?", *submissionID).Limit(1).Pluck("verdict", &verdicts).Error; err != nil {
			return "", false, err
		}
		if len(verdicts) == 0 {
			return "", false, nil
		}
		return verdicts[0], true, nil
	}
	// Bài chưa chấm xong (pending/system_error) không nói gì về lỗi của code: lấy lần đã chấm gần nhất.
	err := q.Where("verdict NOT IN ?", unjudgedSubmissionVerdicts).Order("created_at DESC").Limit(1).Pluck("verdict", &verdicts).Error
	if err != nil {
		return "", false, err
	}
	if len(verdicts) == 0 {
		return "", true, nil
	}
	return verdicts[0], true, nil
}
