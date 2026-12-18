package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// TeacherLeaveRequestRepository — đơn xin nghỉ của giảng viên. Mọi truy vấn lọc theo teacher_id: giảng viên chỉ thấy đơn của mình.
type TeacherLeaveRequestRepository struct {
	db *gorm.DB
}

func NewTeacherLeaveRequestRepository(db *gorm.DB) *TeacherLeaveRequestRepository {
	return &TeacherLeaveRequestRepository{db: db}
}

func (r *TeacherLeaveRequestRepository) Create(ctx context.Context, req *model.TeacherLeaveRequest) error {
	return r.db.WithContext(ctx).Create(req).Error
}

// leaveDetails nạp người xin nghỉ, buổi, lớp và người dạy thay để dựng DTO. Unscoped cho người/buổi/lớp: đơn cũ của buổi đã
// xoá mềm vẫn hiện được.
func leaveDetails(db *gorm.DB) *gorm.DB {
	unscoped := func(db *gorm.DB) *gorm.DB { return db.Unscoped() }
	return db.Preload("Teacher", unscoped).Preload("Session", unscoped).Preload("Session.Class", unscoped).Preload("Substitute")
}

// FindByIDForTeacher: nil khi đơn không tồn tại hoặc không phải của giảng viên này.
func (r *TeacherLeaveRequestRepository) FindByIDForTeacher(ctx context.Context, id, teacherID uuid.UUID) (*model.TeacherLeaveRequest, error) {
	var req model.TeacherLeaveRequest
	err := leaveDetails(r.db.WithContext(ctx)).First(&req, "teacher_leave_requests.id = ? AND teacher_leave_requests.teacher_id = ?", id, teacherID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &req, nil
}

// ListForTeacher: mới nhất trước (theo lúc gửi), id để trang offset không xáo trộn khi trùng thời điểm. status rỗng = mọi trạng thái.
func (r *TeacherLeaveRequestRepository) ListForTeacher(ctx context.Context, teacherID uuid.UUID, status string, page, pageSize int) ([]model.TeacherLeaveRequest, int64, error) {
	q := r.db.WithContext(ctx).Model(&model.TeacherLeaveRequest{}).Where("teacher_leave_requests.teacher_id = ?", teacherID)
	if status != "" {
		q = q.Where("teacher_leave_requests.status = ?", status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.TeacherLeaveRequest
	err := leaveDetails(q).Order("teacher_leave_requests.created_at DESC, teacher_leave_requests.id DESC").
		Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error
	return rows, total, err
}

// CancelPending rút đơn ĐANG pending của giảng viên (điều kiện nằm trong câu UPDATE, nên rút và duyệt cùng lúc chỉ một bên thắng).
// false = đơn không còn pending.
func (r *TeacherLeaveRequestRepository) CancelPending(ctx context.Context, id, teacherID uuid.UUID, at time.Time) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.TeacherLeaveRequest{}).
		Where("id = ? AND teacher_id = ? AND status = ?", id, teacherID, model.TeacherLeavePending).
		Updates(map[string]interface{}{"status": model.TeacherLeaveCancelled, "updated_at": at})
	return res.RowsAffected == 1, res.Error
}

// MakeupDates: ngày buổi bù (còn hiệu lực) của từng buổi đã huỷ, key là id buổi đã huỷ. Buổi huỷ không có bài để bù thì không có mục.
func (r *TeacherLeaveRequestRepository) MakeupDates(ctx context.Context, cancelledSessionIDs []uuid.UUID) (map[uuid.UUID]time.Time, error) {
	var rows []model.ClassSession
	err := r.db.WithContext(ctx).Select("makeup_for_session_id", "date").
		Where("makeup_for_session_id IN ? AND status <> ?", cancelledSessionIDs, model.SessionCancelled).
		Order("date DESC").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]time.Time, len(rows))
	for i := range rows {
		if rows[i].MakeupForSessionID != nil {
			out[*rows[i].MakeupForSessionID] = rows[i].Date // sắp giảm dần: ngày sớm nhất ghi sau cùng
		}
	}
	return out, nil
}
