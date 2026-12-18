package repository

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// PrimaryTeachersForShare: giảng viên chính của lớp, giữ khoá FOR SHARE trên các dòng đó tới hết transaction nên đổi vai/gỡ giảng viên
// chạy đồng thời phải chờ lần duyệt xong. Quyết định "người xin nghỉ có phải giảng viên chính duy nhất" dựa trên kết quả này. Gọi trong Transaction.
func (r *TeacherLeaveRequestRepository) PrimaryTeachersForShare(ctx context.Context, classID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Raw("SELECT teacher_id FROM teacher_classes WHERE class_id = ? AND role = ? FOR SHARE",
		classID, TeacherRolePrimary).Scan(&ids).Error
	return ids, err
}

// PrimaryTeachersByClass: giảng viên chính của từng lớp trong classIDs (một truy vấn), cho danh sách đơn. Không khoá.
func (r *TeacherLeaveRequestRepository) PrimaryTeachersByClass(ctx context.Context, classIDs []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error) {
	out := map[uuid.UUID][]uuid.UUID{}
	if len(classIDs) == 0 {
		return out, nil
	}
	var rows []model.TeacherClass
	err := r.db.WithContext(ctx).Select("class_id", "teacher_id").
		Where("class_id IN ? AND role = ?", classIDs, TeacherRolePrimary).Find(&rows).Error
	for _, row := range rows {
		out[row.ClassID] = append(out[row.ClassID], row.TeacherID)
	}
	return out, err
}
