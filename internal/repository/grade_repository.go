package repository

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

type GradeRepositoryInterface interface {
	// GradeColumn
	CreateGradeColumn(ctx context.Context, col *model.GradeColumn) error
	GetGradeColumnByID(ctx context.Context, id uuid.UUID) (*model.GradeColumn, error)
	GetGradeColumnsByClassID(ctx context.Context, classID uuid.UUID) ([]model.GradeColumn, error)
	UpdateGradeColumn(ctx context.Context, col *model.GradeColumn) error
	DeleteGradeColumn(ctx context.Context, id uuid.UUID) error
	ReorderGradeColumns(ctx context.Context, classID uuid.UUID, columnIDs []uuid.UUID) error

	// Grade
	CreateGrade(ctx context.Context, grade *model.Grade) error
	BulkCreateGrades(ctx context.Context, grades []model.Grade) error
	GetGradeByID(ctx context.Context, id uuid.UUID) (*model.Grade, error)
	GetGradesByClassID(ctx context.Context, classID uuid.UUID) ([]model.Grade, error)
	GetGradesByStudentAndClass(ctx context.Context, studentID, classID uuid.UUID) ([]model.Grade, error)
	GetFinalGradesByStudentID(ctx context.Context, studentID uuid.UUID) ([]model.Grade, error)
	UpdateGrade(ctx context.Context, grade *model.Grade) error
	DeleteGrade(ctx context.Context, id uuid.UUID) error

	// FinalGrade
	CreateFinalGrade(ctx context.Context, fg *model.FinalGrade) error
	UpsertFinalGrade(ctx context.Context, fg *model.FinalGrade) error
	GetFinalGradesByClassID(ctx context.Context, classID uuid.UUID) ([]model.FinalGrade, error)
	GetFinalGradeByID(ctx context.Context, id uuid.UUID) (*model.FinalGrade, error)
	UpdateFinalGrade(ctx context.Context, fg *model.FinalGrade) error
	GetFinalGradeByStudentAndClass(ctx context.Context, studentID, classID uuid.UUID) (*model.FinalGrade, error)
	FinalizeFinalGrades(ctx context.Context, classID, finalizedBy uuid.UUID) error
	FinalizeClassGrades(ctx context.Context, classID uuid.UUID) ([]model.Grade, error)
	ClearFinalGradeRanksOfDepartedStudents(ctx context.Context, classID uuid.UUID) error

	// Gradebook theo cột + khoá lớp + khoá sau khi chốt (grade_repository_gradebook.go)
	WithClassLock(ctx context.Context, classID uuid.UUID, fn func(tx GradeRepositoryInterface) error) error
	GetActiveClassStudents(ctx context.Context, classID uuid.UUID) ([]model.User, error)
	GetMembershipStatuses(ctx context.Context, classID uuid.UUID, studentIDs []uuid.UUID) (map[uuid.UUID]string, error)
	CountGradesInColumn(ctx context.Context, columnID uuid.UUID) (int64, error)
	UpsertGradesByColumn(ctx context.Context, grades []model.Grade) error
	GetGradeByStudentAndColumn(ctx context.Context, studentID, columnID uuid.UUID) (*model.Grade, error)
	FindLiveGradeColumnsByNameAndType(ctx context.Context, classID uuid.UUID, name string, gradeType model.GradeType) ([]model.GradeColumn, error)
	GradeExistsForStudentInColumn(ctx context.Context, studentID, columnID uuid.UUID, excludeGradeID *uuid.UUID) (bool, error)
	MaxScoreInColumn(ctx context.Context, columnID uuid.UUID) (*float64, error)
	UpdateGradeColumnAndLinkedGrades(ctx context.Context, col *model.GradeColumn) error
	IsClassGradesFinalized(ctx context.Context, classID uuid.UUID) (bool, error)
}

type GradeRepository struct {
	db *gorm.DB
}

func NewGradeRepository(db *gorm.DB) *GradeRepository {
	return &GradeRepository{db: db}
}

// ============================================================================
// GRADE COLUMN
// ============================================================================

func (r *GradeRepository) CreateGradeColumn(ctx context.Context, col *model.GradeColumn) error {
	return r.db.WithContext(ctx).Create(col).Error
}

func (r *GradeRepository) GetGradeColumnByID(ctx context.Context, id uuid.UUID) (*model.GradeColumn, error) {
	var col model.GradeColumn
	err := r.db.WithContext(ctx).First(&col, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &col, nil
}

func (r *GradeRepository) GetGradeColumnsByClassID(ctx context.Context, classID uuid.UUID) ([]model.GradeColumn, error) {
	var cols []model.GradeColumn
	err := r.db.WithContext(ctx).
		Where("class_id = ?", classID).
		Order("display_order ASC").
		Find(&cols).Error
	return cols, err
}

func (r *GradeRepository) UpdateGradeColumn(ctx context.Context, col *model.GradeColumn) error {
	return r.db.WithContext(ctx).Save(col).Error
}

func (r *GradeRepository) DeleteGradeColumn(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).Delete(&model.GradeColumn{}, "id = ?", id).Error
}

func (r *GradeRepository) ReorderGradeColumns(ctx context.Context, classID uuid.UUID, columnIDs []uuid.UUID) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for i, colID := range columnIDs {
			if err := tx.Model(&model.GradeColumn{}).
				Where("id = ? AND class_id = ?", colID, classID).
				Update("display_order", i+1).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// ============================================================================
// GRADE
// ============================================================================

func (r *GradeRepository) CreateGrade(ctx context.Context, grade *model.Grade) error {
	return r.db.WithContext(ctx).Create(grade).Error
}

func (r *GradeRepository) BulkCreateGrades(ctx context.Context, grades []model.Grade) error {
	return r.db.WithContext(ctx).Create(&grades).Error
}

func (r *GradeRepository) GetGradeByID(ctx context.Context, id uuid.UUID) (*model.Grade, error) {
	var grade model.Grade
	err := r.db.WithContext(ctx).
		Preload("Student").
		Preload("Grader").
		First(&grade, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &grade, nil
}

func (r *GradeRepository) GetGradesByClassID(ctx context.Context, classID uuid.UUID) ([]model.Grade, error) {
	var grades []model.Grade
	err := r.db.WithContext(ctx).
		Preload("Student").
		Preload("Grader").
		Where("class_id = ?", classID).
		Order("student_id ASC, grade_type ASC").
		Find(&grades).Error
	return grades, err
}

func (r *GradeRepository) GetGradesByStudentAndClass(ctx context.Context, studentID, classID uuid.UUID) ([]model.Grade, error) {
	var grades []model.Grade
	err := r.db.WithContext(ctx).
		Preload("Student").
		Preload("Class").
		Preload("Grader").
		Where("student_id = ? AND class_id = ?", studentID, classID).
		Order("grade_type ASC, created_at ASC").
		Find(&grades).Error
	return grades, err
}

// GetFinalGradesByStudentID: điểm ĐÃ CHỐT (is_final) của học viên ở mọi lớp. Dành cho người xem là học viên / phụ huynh:
// điểm chưa chốt (chấm tay, nhập sổ, 0 điểm tự động) giảng viên còn sửa/hoàn tác được nên chưa được lộ ra.
func (r *GradeRepository) GetFinalGradesByStudentID(ctx context.Context, studentID uuid.UUID) ([]model.Grade, error) {
	var grades []model.Grade
	err := r.db.WithContext(ctx).
		Preload("Class").
		Preload("Grader").
		Where("student_id = ? AND is_final = TRUE", studentID).
		Order("created_at DESC").
		Find(&grades).Error
	return grades, err
}

func (r *GradeRepository) UpdateGrade(ctx context.Context, grade *model.Grade) error {
	// Omit associations: Grader/Student đã Preload sẽ bị GORM dùng để GHI ĐÈ khoá ngoại (graded_by) bằng id
	// người chấm cũ, nên đổi người chấm khi sửa điểm không có hiệu lực.
	return r.db.WithContext(ctx).Omit(clause.Associations).Save(grade).Error
}

func (r *GradeRepository) DeleteGrade(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).Delete(&model.Grade{}, "id = ?", id).Error
}

// ============================================================================
// FINAL GRADE
// ============================================================================

func (r *GradeRepository) CreateFinalGrade(ctx context.Context, fg *model.FinalGrade) error {
	return r.db.WithContext(ctx).Create(fg).Error
}

func (r *GradeRepository) UpsertFinalGrade(ctx context.Context, fg *model.FinalGrade) error {
	// Assign bằng map (không phải struct): struct bỏ qua giá trị rỗng, nên học viên chuyển sang "incomplete" sẽ
	// giữ lại hạng/điểm chữ cũ. letter_grade/gpa ghi đúng giá trị service đưa vào: service đã thay bằng giá trị sửa
	// tay khi dòng có cờ *_overridden (đọc trong cùng transaction khoá lớp). Cờ không nằm trong Assign nên tính lại
	// không bao giờ xoá cờ.
	return r.db.WithContext(ctx).
		Where("student_id = ? AND class_id = ?", fg.StudentID, fg.ClassID).
		Assign(map[string]interface{}{
			"weighted_average": fg.WeightedAverage,
			"letter_grade":     fg.LetterGrade,
			"gpa":              fg.GPA,
			"rank":             fg.Rank,
			"status":           fg.Status,
			"calculated_at":    fg.CalculatedAt,
		}).
		FirstOrCreate(fg).Error
}

func (r *GradeRepository) GetFinalGradesByClassID(ctx context.Context, classID uuid.UUID) ([]model.FinalGrade, error) {
	var fgs []model.FinalGrade
	err := r.db.WithContext(ctx).
		Preload("Student").
		Where("class_id = ?", classID).
		Order("rank ASC NULLS LAST").
		Find(&fgs).Error
	return fgs, err
}

func (r *GradeRepository) GetFinalGradeByID(ctx context.Context, id uuid.UUID) (*model.FinalGrade, error) {
	var fg model.FinalGrade
	err := r.db.WithContext(ctx).
		Preload("Student").
		First(&fg, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &fg, nil
}

func (r *GradeRepository) UpdateFinalGrade(ctx context.Context, fg *model.FinalGrade) error {
	// Omit associations: fg nạp kèm Student (Preload) — Save sẽ upsert luôn dòng users đó.
	return r.db.WithContext(ctx).Omit(clause.Associations).Save(fg).Error
}

func (r *GradeRepository) GetFinalGradeByStudentAndClass(ctx context.Context, studentID, classID uuid.UUID) (*model.FinalGrade, error) {
	var fg model.FinalGrade
	err := r.db.WithContext(ctx).
		Where("student_id = ? AND class_id = ?", studentID, classID).
		First(&fg).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &fg, nil
}

// activeStudentOfClassSQL: final_grades.student_id đang học lớp (student_classes theo StudentClassActiveCondition).
// "status" không tiền tố trong subquery thuộc student_classes (phạm vi trong cùng thắng), không phải final_grades.
const activeStudentOfClassSQL = "student_id IN (SELECT student_id FROM student_classes WHERE class_id = ? AND " + StudentClassActiveCondition + ")"

// FinalizeFinalGrades chỉ ghi dấu chốt. Không đụng status: trước đây chốt ghi đè status = 'passed' cho MỌI học
// viên, kể cả người "failed"/"incomplete" theo kết quả tính tổng kết. Chỉ đóng dấu dòng của học viên ĐANG học:
// dòng cũ của người đã rời lớp được giữ nguyên (dữ liệu giảng viên đã nhập, không xoá) nhưng không thuộc kết quả chốt.
func (r *GradeRepository) FinalizeFinalGrades(ctx context.Context, classID, finalizedBy uuid.UUID) error {
	return r.db.WithContext(ctx).
		Model(&model.FinalGrade{}).
		Where("class_id = ? AND finalized_at IS NULL", classID).
		Where(activeStudentOfClassSQL, classID).
		Updates(map[string]interface{}{
			"finalized_at": gorm.Expr("NOW()"),
			"finalized_by": finalizedBy,
		}).Error
}

// FinalizeClassGrades đóng sổ điểm lớp: mọi điểm chưa chốt (is_final = false) của học viên ĐANG học lớp thành đã chốt, trả về
// đúng các dòng vừa chuyển (để báo học viên/phụ huynh). Nếu không, điểm chưa chốt từng dòng sẽ bị ẩn khỏi học viên mãi mãi.
func (r *GradeRepository) FinalizeClassGrades(ctx context.Context, classID uuid.UUID) ([]model.Grade, error) {
	var flipped []model.Grade
	err := r.db.WithContext(ctx).Model(&flipped).Clauses(clause.Returning{}).
		Where("class_id = ? AND is_final = FALSE", classID).
		Where(activeStudentOfClassSQL, classID).
		Update("is_final", true).Error
	return flipped, err
}

// ClearFinalGradeRanksOfDepartedStudents bỏ hạng (rank = NULL) trên dòng tổng kết của người không còn học lớp. Hạng là
// số tính ra, không phải dữ liệu giảng viên nhập; để lại hạng cũ thì người đã rời "giữ chỗ" và hai người cùng hạng.
// Các cột khác (điểm, chữ, GPA, ghi chú) giữ nguyên.
func (r *GradeRepository) ClearFinalGradeRanksOfDepartedStudents(ctx context.Context, classID uuid.UUID) error {
	return r.db.WithContext(ctx).
		Model(&model.FinalGrade{}).
		Where("class_id = ? AND rank IS NOT NULL", classID).
		Where("NOT ("+activeStudentOfClassSQL+")", classID).
		Update("rank", nil).Error
}
