package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

type SubmissionRepositoryInterface interface {
	Create(ctx context.Context, submission *model.Submission) error
	// CreateUnlessJudging creates submission unless the same student has a pending code submission (language
	// in codeLanguages, normalised lower-case) to the same assignment created after since, i.e. still being
	// graded. Serialised per student and assignment.
	CreateUnlessJudging(ctx context.Context, submission *model.Submission, since time.Time, codeLanguages []string) (bool, error)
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
	// UpdateJudgeResult stores a code verdict with its compiler/error output and per-test results.
	UpdateJudgeResult(ctx context.Context, id uuid.UUID, verdict model.SubmissionVerdict, execTime, memoryUsed, passed, total int, compileOutput *string, tests []byte) error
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

func (r *SubmissionRepository) CreateUnlessJudging(ctx context.Context, submission *model.Submission, since time.Time, codeLanguages []string) (bool, error) {
	created := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Parallel submits of one student wait here, so the check and the insert see each other.
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "submission:"+submission.AssignmentID.String()+":"+submission.UserID.String()).Error; err != nil {
			return err
		}
		var judging int64
		if err := tx.Model(&model.Submission{}).
			Where("assignment_id = ? AND user_id = ? AND verdict = ? AND created_at > ? AND lower(trim(language)) IN ?", submission.AssignmentID, submission.UserID, model.VerdictPending, since, codeLanguages).
			Count(&judging).Error; err != nil {
			return err
		}
		if judging > 0 {
			return nil
		}
		created = true
		return tx.Create(submission).Error
	})
	return created && err == nil, err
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

// submissionScoreExpr: the stored score, passed*100/total less the row's late_penalty_percent. The single
// place the late penalty is applied; readers use submissions.score as is.
func submissionScoreExpr(passed, total int) interface{} {
	if total <= 0 {
		return 0
	}
	return gorm.Expr("(? * 100 / ?) * (100 - LEAST(GREATEST(late_penalty_percent, 0), 100)) / 100", passed, total)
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
			"score":             submissionScoreExpr(passed, total),
		}).Error
}

func (r *SubmissionRepository) UpdateJudgeResult(ctx context.Context, id uuid.UUID, verdict model.SubmissionVerdict, execTime, memoryUsed, passed, total int, compileOutput *string, tests []byte) error {
	return r.db.WithContext(ctx).
		Model(&model.Submission{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"verdict":           verdict,
			"execution_time":    execTime,
			"memory_used":       memoryUsed,
			"test_cases_passed": passed,
			"total_test_cases":  total,
			"score":             submissionScoreExpr(passed, total),
			"compile_output":    compileOutput,
			"test_results":      datatypes.JSON(tests),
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
			"score":             submissionScoreExpr(passed, total),
			"code":              code,
		}).Error
}
