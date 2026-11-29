package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

type SubmissionRepositoryInterface interface {
	Create(ctx context.Context, submission *model.Submission) error
	GetByID(ctx context.Context, id uuid.UUID) (*model.Submission, error)
	GetByAssignment(ctx context.Context, assignmentID uuid.UUID, page, pageSize int) ([]model.Submission, int64, error)
	GetByUser(ctx context.Context, userID uuid.UUID, page, pageSize int) ([]model.Submission, int64, error)
	// Bài tập của MỌI lớp học sinh đang theo học (kể cả bài chưa nộp): xem submission_student_assignments.go.
	ListStudentClassAssignments(ctx context.Context, studentID uuid.UUID, status string, now time.Time, page, pageSize int) ([]model.Assignment, int64, error)
	FindStudentClassAssignment(ctx context.Context, studentID, assignmentID uuid.UUID) (*model.Assignment, error)
	ListUserSubmissionsForAssignments(ctx context.Context, userID uuid.UUID, assignmentIDs []uuid.UUID) ([]model.Submission, error)
	StudentClassAssignmentStats(ctx context.Context, studentID uuid.UUID, now time.Time) (StudentAssignmentStats, error)
	// ListMySubmissionSummaries (QA5 S5-02, contract C1): bài nộp mới nhất + điểm của người gọi cho mỗi bài tập.
	ListMySubmissionSummaries(ctx context.Context, userID uuid.UUID, assignmentIDs []uuid.UUID) (map[uuid.UUID]MySubmissionSummary, error)
	GetByAssignmentAndUser(ctx context.Context, assignmentID, userID uuid.UUID) ([]model.Submission, error)
	GetLatestByAssignmentAndUser(ctx context.Context, assignmentID, userID uuid.UUID) (*model.Submission, error)
	Update(ctx context.Context, submission *model.Submission) error
	UpdateVerdict(ctx context.Context, id uuid.UUID, verdict model.SubmissionVerdict, execTime, memoryUsed, passed, total int) error
	UpdateVerdictWithCode(ctx context.Context, id uuid.UUID, verdict model.SubmissionVerdict, execTime, memoryUsed, passed, total int, code string) error
}

type SubmissionRepository struct {
	db *gorm.DB
}

func NewSubmissionRepository(db *gorm.DB) *SubmissionRepository {
	return &SubmissionRepository{db: db}
}

func (r *SubmissionRepository) Create(ctx context.Context, submission *model.Submission) error {
	return r.db.WithContext(ctx).Create(submission).Error
}

func (r *SubmissionRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.Submission, error) {
	var submission model.Submission
	err := r.db.WithContext(ctx).
		Preload("Assignment").
		First(&submission, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &submission, nil
}

func (r *SubmissionRepository) GetByAssignment(ctx context.Context, assignmentID uuid.UUID, page, pageSize int) ([]model.Submission, int64, error) {
	var submissions []model.Submission
	var total int64

	query := r.db.WithContext(ctx).Model(&model.Submission{}).Where("assignment_id = ?", assignmentID)

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	err := utils.ApplyPagination(query, page, pageSize).
		Preload("User").
		Order("created_at DESC").
		Find(&submissions).Error

	return submissions, total, err
}

func (r *SubmissionRepository) GetByUser(ctx context.Context, userID uuid.UUID, page, pageSize int) ([]model.Submission, int64, error) {
	var submissions []model.Submission
	var total int64

	query := r.db.WithContext(ctx).Model(&model.Submission{}).Where("user_id = ?", userID)

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	err := utils.ApplyPagination(query, page, pageSize).
		Preload("Assignment").
		Order("created_at DESC").
		Find(&submissions).Error

	return submissions, total, err
}

func (r *SubmissionRepository) GetByAssignmentAndUser(ctx context.Context, assignmentID, userID uuid.UUID) ([]model.Submission, error) {
	var submissions []model.Submission
	err := r.db.WithContext(ctx).
		Where("assignment_id = ? AND user_id = ?", assignmentID, userID).
		Order("created_at DESC").
		Find(&submissions).Error
	return submissions, err
}

func (r *SubmissionRepository) GetLatestByAssignmentAndUser(ctx context.Context, assignmentID, userID uuid.UUID) (*model.Submission, error) {
	var submission model.Submission
	err := r.db.WithContext(ctx).
		Where("assignment_id = ? AND user_id = ?", assignmentID, userID).
		Order("created_at DESC").
		First(&submission).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &submission, nil
}

func (r *SubmissionRepository) Update(ctx context.Context, submission *model.Submission) error {
	return r.db.WithContext(ctx).Save(submission).Error
}

func (r *SubmissionRepository) UpdateVerdict(ctx context.Context, id uuid.UUID, verdict model.SubmissionVerdict, execTime, memoryUsed, passed, total int) error {
	return r.db.WithContext(ctx).
		Model(&model.Submission{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"verdict":           verdict,
			"execution_time":    execTime,
			"memory_used":       memoryUsed,
			"test_cases_passed": passed,
			"total_test_cases":  total,
		}).Error
}

func (r *SubmissionRepository) UpdateVerdictWithCode(ctx context.Context, id uuid.UUID, verdict model.SubmissionVerdict, execTime, memoryUsed, passed, total int, code string) error {
	return r.db.WithContext(ctx).
		Model(&model.Submission{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"verdict":           verdict,
			"execution_time":    execTime,
			"memory_used":       memoryUsed,
			"test_cases_passed": passed,
			"total_test_cases":  total,
			"code":              code,
		}).Error
}
