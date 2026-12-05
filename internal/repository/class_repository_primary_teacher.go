package repository

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// Vai trong teacher_classes.role (SSOT cho mọi nơi so sánh vai giảng viên của lớp).
const (
	TeacherRolePrimary   = "primary"
	TeacherRoleAssistant = "assistant"
)

func (r *ClassRepository) GetTeacherRole(ctx context.Context, classID, teacherID uuid.UUID) (string, error) {
	var roles []string
	err := r.db.WithContext(ctx).Model(&model.TeacherClass{}).
		Where("class_id = ? AND teacher_id = ?", classID, teacherID).Limit(1).Pluck("role", &roles).Error
	if err != nil || len(roles) == 0 {
		return "", err
	}
	return roles[0], nil
}

func (r *ClassRepository) GetPrimaryTeacherID(ctx context.Context, classID uuid.UUID) (*uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Model(&model.TeacherClass{}).
		Where("class_id = ? AND role = ?", classID, TeacherRolePrimary).Order("assigned_at ASC, id ASC").Limit(1).Pluck("teacher_id", &ids).Error
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	return &ids[0], nil
}

// ErrTeacherNotInClass: giảng viên không (còn) thuộc lớp khi đổi vai.
var ErrTeacherNotInClass = errors.New("teacher is not assigned to this class")

// CountOtherPrimaryTeachers: số giảng viên chính của lớp không kể teacherID.
func (r *ClassRepository) CountOtherPrimaryTeachers(ctx context.Context, classID, teacherID uuid.UUID) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.TeacherClass{}).
		Where("class_id = ? AND role = ? AND teacher_id <> ?", classID, TeacherRolePrimary, teacherID).Count(&n).Error
	return n, err
}

// SetTeacherRole đổi vai một giảng viên của lớp (không hoán vai). false = giảng viên không thuộc lớp.
func (r *ClassRepository) SetTeacherRole(ctx context.Context, classID, teacherID uuid.UUID, role string) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.TeacherClass{}).
		Where("class_id = ? AND teacher_id = ?", classID, teacherID).Update("role", role)
	return res.RowsAffected == 1, res.Error
}

// SwapPrimaryTeacher: các lần đổi của cùng một lớp xếp hàng bằng khoá tư vấn theo lớp (đến hết transaction), nên không có hai
// transaction cùng giữ khoá dòng một lúc. Trước đây chỉ có SELECT ... FOR UPDATE không ORDER BY: hai transaction khoá các
// dòng theo thứ tự quét khác nhau (dòng vừa UPDATE đổi vị trí vật lý) nên chờ nhau vòng tròn và Postgres báo deadlock 40P01.
// Sau khi vào hàng, vẫn khoá dòng theo id để các thao tác dòng đơn lẻ khác (gỡ/đổi vai) không đảo thứ tự. Hạ người chính cũ
// TRƯỚC rồi mới nâng người mới (unique index một giảng viên chính được kiểm sau từng câu lệnh).
func (r *ClassRepository) SwapPrimaryTeacher(ctx context.Context, classID, teacherID uuid.UUID) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "class-primary-teacher|"+classID.String()).Error; err != nil {
			return err
		}
		var rows []model.TeacherClass
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("class_id = ?", classID).Order("id").Find(&rows).Error; err != nil {
			return err
		}
		// Người được nâng phải còn trong lớp: nếu đã bị gỡ giữa chừng, bỏ cả transaction thay vì hạ người chính cũ rồi không ai lên thay.
		found := false
		for _, row := range rows {
			if row.TeacherID == teacherID {
				found = true
				break
			}
		}
		if !found {
			return ErrTeacherNotInClass
		}
		// Buổi đã dạy ghi nhận người chính cũ trước khi hạ vai, để bảng công không chuyển công sang người chính mới.
		if err := stampPastSessionsTaughtBy(tx, classID); err != nil {
			return err
		}
		if err := tx.Model(&model.TeacherClass{}).
			Where("class_id = ? AND role = ? AND teacher_id <> ?", classID, TeacherRolePrimary, teacherID).
			Update("role", TeacherRoleAssistant).Error; err != nil {
			return err
		}
		return tx.Model(&model.TeacherClass{}).
			Where("class_id = ? AND teacher_id = ?", classID, teacherID).
			Update("role", TeacherRolePrimary).Error
	})
}
