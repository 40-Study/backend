package repository

// grade_repository_gradebook.go: truy vấn cho sổ điểm theo cột (grades.column_id), khoá lớp khi ghi điểm và khoá
// sau khi chốt điểm.

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// IsDuplicateKey: lỗi vi phạm unique (gorm.ErrDuplicatedKey khi TranslateError bật, hoặc SQLSTATE 23505 thô).
// Bảng grades chỉ có unique trên khoá chính (uuid sinh mới) và uq_grades_student_column.
func IsDuplicateKey(err error) bool {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// WithClassLock chạy fn trong MỘT transaction sau khi khoá dòng lớp (SELECT ... FOR NO KEY UPDATE). Mọi thao tác
// ghi điểm/cột/tổng kết và chốt điểm của cùng lớp vì thế chạy tuần tự, nên kiểm "đã chốt" và kiểm trùng điểm bên
// trong fn không bị chen ngang. NO KEY UPDATE thay vì UPDATE: vẫn loại trừ lẫn nhau giữa các thao tác điểm, nhưng
// không chặn bảng khác chèn dòng có khoá ngoại tới lớp (FOR KEY SHARE). fn nhận repository gắn với transaction.
func (r *GradeRepository) WithClassLock(ctx context.Context, classID uuid.UUID, fn func(tx GradeRepositoryInterface) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked []uuid.UUID
		if err := tx.Raw("SELECT id FROM classes WHERE id = ? FOR NO KEY UPDATE", classID).Scan(&locked).Error; err != nil {
			return err
		}
		if len(locked) == 0 {
			return gorm.ErrRecordNotFound
		}
		return fn(&GradeRepository{db: tx})
	})
}

// GetActiveClassStudents: mọi học viên ĐANG học lớp, kể cả người chưa có điểm nào. Sổ điểm dựng dòng từ danh sách
// này rồi mới ghép điểm vào, để lớp mới chưa nhập điểm vẫn có học viên để nhập.
func (r *GradeRepository) GetActiveClassStudents(ctx context.Context, classID uuid.UUID) ([]model.User, error) {
	var users []model.User
	err := r.db.WithContext(ctx).
		Where("users.id IN (SELECT student_id FROM student_classes WHERE class_id = ? AND "+StudentClassActiveCondition+")", classID).
		Order("COALESCE(NULLIF(users.full_name, ''), users.user_name) ASC, users.id ASC").
		Find(&users).Error
	return users, err
}

// GetMembershipStatuses: trạng thái student_classes (active/dropped/completed…) của các học viên trong lớp. Học viên
// không có dòng nào không xuất hiện trong map.
func (r *GradeRepository) GetMembershipStatuses(ctx context.Context, classID uuid.UUID, studentIDs []uuid.UUID) (map[uuid.UUID]string, error) {
	out := make(map[uuid.UUID]string, len(studentIDs))
	if len(studentIDs) == 0 {
		return out, nil
	}
	var rows []model.StudentClass
	if err := r.db.WithContext(ctx).Select("student_id, status").
		Where("class_id = ? AND student_id IN ?", classID, studentIDs).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, sc := range rows {
		out[sc.StudentID] = sc.Status
	}
	return out, nil
}

// FindLiveGradeColumnsByNameAndType: cột còn sống của lớp có đúng tên + loại. Dùng để nối điểm của client cũ
// (chỉ gửi title + grade_type) vào cột; nhiều hơn một kết quả là mơ hồ.
func (r *GradeRepository) FindLiveGradeColumnsByNameAndType(ctx context.Context, classID uuid.UUID, name string, gradeType model.GradeType) ([]model.GradeColumn, error) {
	var cols []model.GradeColumn
	err := r.db.WithContext(ctx).
		Where("class_id = ? AND name = ? AND grade_type = ?", classID, name, gradeType).
		Find(&cols).Error
	return cols, err
}

// GradeExistsForStudentInColumn: học viên đã có điểm (còn sống) ở cột này chưa; excludeGradeID bỏ qua chính
// dòng đang sửa.
func (r *GradeRepository) GradeExistsForStudentInColumn(ctx context.Context, studentID, columnID uuid.UUID, excludeGradeID *uuid.UUID) (bool, error) {
	q := r.db.WithContext(ctx).Model(&model.Grade{}).Where("student_id = ? AND column_id = ?", studentID, columnID)
	if excludeGradeID != nil {
		q = q.Where("id <> ?", *excludeGradeID)
	}
	var n int64
	err := q.Count(&n).Error
	return n > 0, err
}

// CountGradesInColumn: số điểm còn sống gắn cột.
func (r *GradeRepository) CountGradesInColumn(ctx context.Context, columnID uuid.UUID) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.Grade{}).Where("column_id = ?", columnID).Count(&n).Error
	return n, err
}

// MaxScoreInColumn: điểm cao nhất đang có trong cột (nil khi cột chưa có điểm). Chặn hạ max_score của cột xuống
// dưới điểm đã nhập.
func (r *GradeRepository) MaxScoreInColumn(ctx context.Context, columnID uuid.UUID) (*float64, error) {
	var max *float64
	err := r.db.WithContext(ctx).Model(&model.Grade{}).
		Where("column_id = ?", columnID).
		Select("MAX(score)").Scan(&max).Error
	return max, err
}

// UpsertGradesByColumn ghi một lô điểm bằng MỘT câu INSERT (nguyên tử). Dòng gắn cột mà học viên đã có điểm ở cột
// đó thì CẬP NHẬT điểm đang có (ON CONFLICT trên uq_grades_student_column) thay vì tạo dòng thứ hai: lưu lại cả
// bảng điểm là ghi đè. feedback rỗng không xoá feedback cũ.
func (r *GradeRepository) UpsertGradesByColumn(ctx context.Context, grades []model.Grade) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:     []clause.Column{{Name: "student_id"}, {Name: "column_id"}},
		TargetWhere: clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "column_id IS NOT NULL AND deleted_at IS NULL"}}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"score":      gorm.Expr("EXCLUDED.score"),
			"max_score":  gorm.Expr("EXCLUDED.max_score"),
			"weight":     gorm.Expr("EXCLUDED.weight"),
			"title":      gorm.Expr("EXCLUDED.title"),
			"grade_type": gorm.Expr("EXCLUDED.grade_type"),
			"feedback":   gorm.Expr("COALESCE(EXCLUDED.feedback, grades.feedback)"),
			"graded_by":  gorm.Expr("EXCLUDED.graded_by"),
			"graded_at":  gorm.Expr("EXCLUDED.graded_at"),
			"updated_at": gorm.Expr("NOW()"),
		}),
	}).Create(&grades).Error
}

// GetGradeByStudentAndColumn: điểm còn sống của học viên ở cột (nil khi chưa có).
func (r *GradeRepository) GetGradeByStudentAndColumn(ctx context.Context, studentID, columnID uuid.UUID) (*model.Grade, error) {
	var g model.Grade
	err := r.db.WithContext(ctx).Preload("Student").Preload("Grader").
		First(&g, "student_id = ? AND column_id = ?", studentID, columnID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &g, nil
}

// UpdateGradeColumnAndLinkedGrades lưu cột rồi đồng bộ title/grade_type/max_score/weight của mọi điểm gắn cột
// trong CÙNG transaction. Client cũ vẫn nối điểm theo title + grade_type nên đổi tên cột không làm điểm "mất".
func (r *GradeRepository) UpdateGradeColumnAndLinkedGrades(ctx context.Context, col *model.GradeColumn) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(col).Error; err != nil {
			return err
		}
		return tx.Model(&model.Grade{}).
			Where("column_id = ?", col.ID).
			Updates(map[string]interface{}{
				"title":      col.Name,
				"grade_type": col.GradeType,
				"max_score":  col.MaxScore,
				"weight":     col.Weight,
			}).Error
	})
}

// IsClassGradesFinalized: lớp đã chốt điểm tổng kết (có dòng final_grades đã finalized_at). Từ đó điểm và cột
// bị khoá. Hiện không có đường mở khoá.
func (r *GradeRepository) IsClassGradesFinalized(ctx context.Context, classID uuid.UUID) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.FinalGrade{}).
		Where("class_id = ? AND finalized_at IS NOT NULL", classID).
		Count(&n).Error
	return n > 0, err
}
