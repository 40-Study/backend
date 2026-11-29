package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// AbsenceRequestRepository — đơn xin phép vắng (Discord #6). Dựng trên *gorm.DB bất kỳ (kết nối gốc hoặc transaction)
// để service gói "đổi trạng thái đơn + ghi điểm danh có phép" vào cùng một transaction.
type AbsenceRequestRepository struct {
	db *gorm.DB
}

func NewAbsenceRequestRepository(db *gorm.DB) *AbsenceRequestRepository {
	return &AbsenceRequestRepository{db: db}
}

func (r *AbsenceRequestRepository) Create(ctx context.Context, req *model.AbsenceRequest) error {
	return r.db.WithContext(ctx).Create(req).Error
}

// withDetails nạp người gửi, học viên, buổi và lớp để dựng DTO. Unscoped cho buổi/lớp: đơn cũ của buổi đã xoá mềm vẫn
// hiện được "Buổi N" và tên lớp (cùng lý do GetStudentAttendanceHistory).
func withDetails(db *gorm.DB) *gorm.DB {
	unscoped := func(db *gorm.DB) *gorm.DB { return db.Unscoped() }
	return db.Preload("Parent", unscoped).Preload("Student", unscoped).
		Preload("Session", unscoped).Preload("Session.Class", unscoped)
}

func (r *AbsenceRequestRepository) FindByID(ctx context.Context, id uuid.UUID) (*model.AbsenceRequest, error) {
	var req model.AbsenceRequest
	err := withDetails(r.db.WithContext(ctx)).First(&req, "absence_requests.id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &req, nil
}

// HasRequestWithStatus: con đã có đơn ở trạng thái này cho buổi này chưa.
func (r *AbsenceRequestRepository) HasRequestWithStatus(ctx context.Context, studentID, sessionID uuid.UUID, status string) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.AbsenceRequest{}).
		Where("student_user_id = ? AND session_id = ? AND status = ?", studentID, sessionID, status).Count(&n).Error
	return n > 0, err
}

// AbsenceRequestFilter — bộ lọc danh sách. StudentID hoặc ClassIDs (một trong hai); Status rỗng = mọi trạng thái.
type AbsenceRequestFilter struct {
	StudentID *uuid.UUID
	ClassIDs  []uuid.UUID
	Status    string
}

// List: mới nhất trước (theo lúc gửi), id để trang offset không xáo trộn khi trùng thời điểm.
func (r *AbsenceRequestRepository) List(ctx context.Context, f AbsenceRequestFilter, page, pageSize int) ([]model.AbsenceRequest, int64, error) {
	q := r.db.WithContext(ctx).Model(&model.AbsenceRequest{})
	if f.StudentID != nil {
		q = q.Where("absence_requests.student_user_id = ?", *f.StudentID)
	}
	if f.ClassIDs != nil {
		q = q.Joins("JOIN class_sessions cs ON cs.id = absence_requests.session_id").Where("cs.class_id IN ?", f.ClassIDs)
	}
	if f.Status != "" {
		q = q.Where("absence_requests.status = ?", f.Status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.AbsenceRequest
	err := withDetails(q).Order("absence_requests.created_at DESC, absence_requests.id DESC").
		Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error
	return rows, total, err
}

// TransitionFromPending đổi đơn ĐANG pending sang trạng thái mới (có điều kiện trên status, nên hai người duyệt cùng
// lúc chỉ một người thắng). false = đơn không còn pending.
func (r *AbsenceRequestRepository) TransitionFromPending(ctx context.Context, id uuid.UUID, status string, reviewerID *uuid.UUID, note *string, at time.Time) (bool, error) {
	updates := map[string]interface{}{"status": status, "updated_at": at}
	if reviewerID != nil {
		updates["reviewed_by"], updates["reviewed_at"], updates["review_note"] = *reviewerID, at, note
	}
	res := r.db.WithContext(ctx).Model(&model.AbsenceRequest{}).
		Where("id = ? AND status = ?", id, model.AbsenceRequestPending).Updates(updates)
	return res.RowsAffected == 1, res.Error
}

// UpsertExcusedAttendance ghi điểm danh "có phép" cho con ở buổi: chưa có dòng thì tạo, có rồi (giảng viên đã điểm danh
// trước) thì đổi trạng thái. Ghi chú cũ của giảng viên được giữ; chỉ điền khi còn trống.
func (r *AbsenceRequestRepository) UpsertExcusedAttendance(ctx context.Context, sessionID, studentID, verifiedBy uuid.UUID, note string) error {
	return r.db.WithContext(ctx).Exec(`
INSERT INTO session_attendances (id, session_id, student_id, status, verified_by, note, late_minutes, early_leave_minutes, created_at, updated_at)
VALUES (gen_random_uuid(), ?, ?, ?, ?, ?, 0, 0, now(), now())
ON CONFLICT (session_id, student_id) DO UPDATE
SET status = EXCLUDED.status, verified_by = EXCLUDED.verified_by,
    note = COALESCE(NULLIF(session_attendances.note, ''), EXCLUDED.note), updated_at = now()`,
		sessionID, studentID, string(model.AttendanceExcused), verifiedBy, note).Error
}

// SessionStatusForShare đọc trạng thái buổi và giữ khoá FOR SHARE tới hết transaction của r.db (gọi trong transaction).
// Buổi đã xoá mềm vẫn đọc được: đơn của buổi đó vẫn cần xử lý.
func (r *AbsenceRequestRepository) SessionStatusForShare(ctx context.Context, sessionID uuid.UUID) (string, error) {
	var status string
	err := r.db.WithContext(ctx).Raw("SELECT status FROM class_sessions WHERE id = ? FOR SHARE", sessionID).Scan(&status).Error
	return status, err
}

// ClassTeacherIDs: giảng viên được phân công vào lớp (teacher_classes) — người nhận thông báo đơn mới.
func (r *AbsenceRequestRepository) ClassTeacherIDs(ctx context.Context, classID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Model(&model.TeacherClass{}).Where("class_id = ?", classID).Distinct().Pluck("teacher_id", &ids).Error
	return ids, err
}
