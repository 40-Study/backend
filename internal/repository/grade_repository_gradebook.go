package repository

// grade_repository_gradebook.go: truy vấn cho sổ điểm theo cột (grades.column_id) và khoá sau khi chốt điểm.

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// GetActiveClassStudents: mọi học viên ĐANG học lớp (student_classes active), kể cả người chưa có điểm nào.
// Sổ điểm dựng dòng từ danh sách này rồi mới ghép điểm vào, để lớp mới chưa nhập điểm vẫn có học viên để nhập.
func (r *GradeRepository) GetActiveClassStudents(ctx context.Context, classID uuid.UUID) ([]model.User, error) {
	var users []model.User
	err := r.db.WithContext(ctx).
		Joins("JOIN student_classes sc ON sc.student_id = users.id").
		Where("sc.class_id = ? AND (sc.status = 'active' OR sc.status = '' OR sc.status IS NULL)", classID).
		Order("COALESCE(NULLIF(users.full_name, ''), users.user_name) ASC, users.id ASC").
		Find(&users).Error
	return users, err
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

// MaxScoreInColumn: điểm cao nhất đang có trong cột (nil khi cột chưa có điểm). Chặn hạ max_score của cột xuống
// dưới điểm đã nhập.
func (r *GradeRepository) MaxScoreInColumn(ctx context.Context, columnID uuid.UUID) (*float64, error) {
	var max *float64
	err := r.db.WithContext(ctx).Model(&model.Grade{}).
		Where("column_id = ?", columnID).
		Select("MAX(score)").Scan(&max).Error
	return max, err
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
