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
	return db.Preload("Parent", unscoped).Preload("Requester", unscoped).Preload("Student", unscoped).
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

// UpsertExcusedAttendance ghi điểm danh "có phép" cho học sinh ở buổi: chưa có dòng thì tạo; đã có dòng "absent" (giảng
// viên điểm danh vắng trước) thì đổi thành "excused". Dòng present/late (học sinh vẫn đến) hoặc đã excused thì GIỮ NGUYÊN:
// duyệt đơn không được xoá dấu vết có mặt. Ghi chú cũ của giảng viên được giữ; chỉ điền khi còn trống. Trả true khi
// điểm danh thực sự được tạo/đổi.
func (r *AbsenceRequestRepository) UpsertExcusedAttendance(ctx context.Context, sessionID, studentID, verifiedBy uuid.UUID, note string) (bool, error) {
	res := r.db.WithContext(ctx).Exec(`
INSERT INTO session_attendances (id, session_id, student_id, status, verified_by, note, late_minutes, early_leave_minutes, created_at, updated_at)
VALUES (gen_random_uuid(), ?, ?, ?, ?, ?, 0, 0, now(), now())
ON CONFLICT (session_id, student_id) DO UPDATE
SET status = EXCLUDED.status, verified_by = EXCLUDED.verified_by,
    note = COALESCE(NULLIF(session_attendances.note, ''), EXCLUDED.note), updated_at = now()
WHERE session_attendances.status = ?`,
		sessionID, studentID, string(model.AttendanceExcused), verifiedBy, note, string(model.AttendanceAbsent))
	return res.RowsAffected > 0, res.Error
}

// absenceMarksSQL: id các buổi học sinh có dấu hiệu vắng — điểm danh absent/excused HOẶC đơn pending/approved. Đi từ dòng
// của CHÍNH học sinh (index student_id / student_user_id), UNION khử trùng nên một buổi có cả hai dấu hiệu chỉ là một dòng.
// Hai tham số đều là student id.
const absenceMarksSQL = `SELECT session_id FROM session_attendances WHERE student_id = ? AND status IN ('absent', 'excused')
	UNION SELECT session_id FROM absence_requests WHERE student_user_id = ? AND status IN ('pending', 'approved')`

// ClassSessionAbsence — một buổi chưa huỷ của lớp, theo thứ tự diễn ra, kèm cờ vắng của học sinh.
type ClassSessionAbsence struct {
	ID     uuid.UUID
	Absent bool
}

// ClassSessionAbsences: mọi buổi chưa huỷ, chưa xoá của lớp, xếp theo ngày + giờ bắt đầu (rồi số buổi, id cho ổn định),
// kèm cờ vắng của học sinh.
func (r *AbsenceRequestRepository) ClassSessionAbsences(ctx context.Context, classID, studentID uuid.UUID) ([]ClassSessionAbsence, error) {
	var rows []ClassSessionAbsence
	err := r.db.WithContext(ctx).Raw(`SELECT cs.id, (m.session_id IS NOT NULL) AS absent
FROM class_sessions cs
LEFT JOIN (`+absenceMarksSQL+`) m ON m.session_id = cs.id
WHERE cs.class_id = ? AND cs.deleted_at IS NULL AND cs.status <> 'cancelled'
ORDER BY cs.date, cs.start_time, cs.session_number, cs.id`, studentID, studentID, classID).Scan(&rows).Error
	return rows, err
}

// CountAbsencesInRange: số buổi vắng (khác nhau) của học sinh, mọi lớp, có ngày trong [from, to), tính luôn buổi
// includeSessionID (buổi đang xin) dù chưa có dấu hiệu vắng. Đi từ dòng điểm danh/đơn của học sinh rồi mới nối class_sessions
// (không quét mọi buổi trong tháng). Buổi đã huỷ/xoá không tính. from/to dạng YYYY-MM-DD.
func (r *AbsenceRequestRepository) CountAbsencesInRange(ctx context.Context, studentID uuid.UUID, from, to string, includeSessionID uuid.UUID) (int, error) {
	var n int64
	err := r.db.WithContext(ctx).Raw(`SELECT count(DISTINCT cs.id)
FROM (`+absenceMarksSQL+` UNION SELECT CAST(? AS uuid)) m
JOIN class_sessions cs ON cs.id = m.session_id
WHERE cs.deleted_at IS NULL AND cs.status <> 'cancelled' AND cs.date >= ? AND cs.date < ?`,
		studentID, studentID, includeSessionID, from, to).Scan(&n).Error
	return int(n), err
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
