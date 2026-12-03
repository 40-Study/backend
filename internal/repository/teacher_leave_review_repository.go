package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// Phía NGƯỜI DUYỆT đơn xin nghỉ của giảng viên (chủ lớp, giảng viên chính, quản trị tổ chức, admin). Tách khỏi các hàm
// "của tôi" ở teacher_leave_request_repository.go vì ở đây truy vấn không lọc theo teacher_id của người gọi.

// FindByID: nil khi đơn không tồn tại. Quyền xem do service kiểm theo lớp của buổi.
func (r *TeacherLeaveRequestRepository) FindByID(ctx context.Context, id uuid.UUID) (*model.TeacherLeaveRequest, error) {
	var req model.TeacherLeaveRequest
	err := leaveDetails(r.db.WithContext(ctx)).First(&req, "teacher_leave_requests.id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &req, nil
}

// TeacherLeaveReviewFilter — bộ lọc danh sách đơn người duyệt thấy.
//   - ClassID != nil: chỉ đơn của lớp đó (service đã kiểm người gọi duyệt được lớp này).
//   - AllClasses: admin hệ thống, mọi lớp chưa xoá.
//   - còn lại: lớp mà ReviewerID là người tạo, giảng viên chủ khoá, giảng viên chính (teacher_classes.role = primary),
//     hoặc lớp thuộc một tổ chức trong ManagedOrgIDs. Cùng luật với quyền duyệt từng đơn ở service.
//
// Đơn của chính người duyệt luôn bị loại: không ai tự duyệt đơn của mình.
type TeacherLeaveReviewFilter struct {
	ReviewerID    uuid.UUID
	ClassID       *uuid.UUID
	AllClasses    bool
	ManagedOrgIDs []uuid.UUID
	Status        string
}

// ListForReview: mới nhất trước, cùng thứ tự với ListForTeacher.
func (r *TeacherLeaveRequestRepository) ListForReview(ctx context.Context, f TeacherLeaveReviewFilter, page, pageSize int) ([]model.TeacherLeaveRequest, int64, error) {
	q := r.db.WithContext(ctx).Model(&model.TeacherLeaveRequest{}).
		Joins("JOIN class_sessions cs ON cs.id = teacher_leave_requests.session_id").
		Joins("JOIN classes c ON c.id = cs.class_id AND c.deleted_at IS NULL").
		Where("teacher_leave_requests.teacher_id <> ?", f.ReviewerID)
	switch {
	case f.ClassID != nil:
		q = q.Where("cs.class_id = ?", *f.ClassID)
	case f.AllClasses:
	default:
		cond := r.db.Where("c.created_by = ?", f.ReviewerID).
			Or("EXISTS (SELECT 1 FROM courses co WHERE co.id = c.course_id AND co.instructor_id = ?)", f.ReviewerID).
			Or("EXISTS (SELECT 1 FROM teacher_classes tc WHERE tc.class_id = c.id AND tc.teacher_id = ? AND tc.role = ?)", f.ReviewerID, TeacherRolePrimary)
		if len(f.ManagedOrgIDs) > 0 {
			cond = cond.Or("c.organization_id IN ?", f.ManagedOrgIDs)
		}
		q = q.Where(cond)
	}
	if f.Status != "" {
		q = q.Where("teacher_leave_requests.status = ?", f.Status)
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

// Transaction chạy fn với một repository gắn vào transaction (duyệt đơn = đổi đơn + gán người dạy thay cho buổi, cùng thắng hoặc cùng thua).
func (r *TeacherLeaveRequestRepository) Transaction(ctx context.Context, fn func(tx *TeacherLeaveRequestRepository) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(&TeacherLeaveRequestRepository{db: tx})
	})
}

// LockSubstitute xếp hàng các lần duyệt giao cho CÙNG một người dạy thay (khoá tư vấn tới hết transaction), để hai đơn của hai
// buổi trùng giờ duyệt đồng thời không cùng lọt qua kiểm trùng lịch. Gọi trong Transaction.
func (r *TeacherLeaveRequestRepository) LockSubstitute(ctx context.Context, teacherID uuid.UUID) error {
	return r.db.WithContext(ctx).Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "leave-substitute|"+teacherID.String()).Error
}

// LockSession đọc buổi (chưa xoá) với FOR UPDATE: huỷ buổi, đổi người dạy thay hay duyệt đơn khác của cùng buổi phải chờ
// transaction này xong. nil = buổi đã bị xoá. Gọi trong Transaction.
func (r *TeacherLeaveRequestRepository) LockSession(ctx context.Context, sessionID uuid.UUID) (*model.ClassSession, error) {
	var sess model.ClassSession
	err := r.db.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).First(&sess, "id = ?", sessionID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sess, nil
}

// SubstituteBusy: teacherID đã có buổi khác (chưa huỷ, của lớp chưa xoá) cùng ngày giao khoảng [start, end) mà họ thực sự
// dạy: buổi họ được giao dạy thay, hoặc buổi của lớp họ được phân công mà không có người khác dạy thay và họ không có
// đơn xin nghỉ đã duyệt cho buổi đó. excludeSessionID = chính buổi đang duyệt (người dạy thay có thể là trợ giảng của lớp).
func (r *TeacherLeaveRequestRepository) SubstituteBusy(ctx context.Context, teacherID, excludeSessionID uuid.UUID, date time.Time, start, end model.TimeOfDay) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Table("class_sessions AS cs").
		Where("cs.deleted_at IS NULL AND EXISTS (SELECT 1 FROM classes c WHERE c.id = cs.class_id AND c.deleted_at IS NULL)").
		Where("cs.id <> ? AND cs.date = ?::date AND cs.status <> ?", excludeSessionID, date.Format("2006-01-02"), model.SessionCancelled).
		Where("cs.start_time < ?::time AND cs.end_time > ?::time", string(end), string(start)).
		Where(`(cs.substitute_teacher_id = ? OR (cs.substitute_teacher_id IS NULL
			AND cs.class_id IN (SELECT tc.class_id FROM teacher_classes tc WHERE tc.teacher_id = ?)
			AND NOT EXISTS (SELECT 1 FROM teacher_leave_requests l WHERE l.session_id = cs.id AND l.teacher_id = ? AND l.status = ?)))`,
			teacherID, teacherID, teacherID, model.TeacherLeaveApproved).
		Count(&count).Error
	return count > 0, err
}

// SetSessionSubstitute ghi người dạy thay của buổi (nil = xoá). Quyền truy cập lớp/điểm danh/phòng live của người dạy thay
// đều suy ra từ cột này (substitute_access_window.go), nên không cần ghi thêm chỗ nào khác.
func (r *TeacherLeaveRequestRepository) SetSessionSubstitute(ctx context.Context, sessionID uuid.UUID, teacherID *uuid.UUID, at time.Time) error {
	return r.db.WithContext(ctx).Model(&model.ClassSession{}).Where("id = ?", sessionID).
		Updates(map[string]interface{}{"substitute_teacher_id": teacherID, "updated_at": at}).Error
}

// ReviewPending đổi đơn ĐANG pending sang approved/rejected (điều kiện trên status nằm trong câu UPDATE, nên hai người duyệt
// cùng lúc, hoặc duyệt và rút đơn cùng lúc, chỉ một bên thắng). setSubstitute = ghi lại người dạy thay cuối cùng (duyệt).
// false = đơn không còn pending.
func (r *TeacherLeaveRequestRepository) ReviewPending(ctx context.Context, id uuid.UUID, status string, reviewerID uuid.UUID, note *string,
	setSubstitute bool, substituteID *uuid.UUID, at time.Time) (bool, error) {
	updates := map[string]interface{}{"status": status, "reviewed_by": reviewerID, "reviewed_at": at, "review_note": note, "updated_at": at}
	if setSubstitute {
		updates["substitute_teacher_id"] = substituteID
	}
	res := r.db.WithContext(ctx).Model(&model.TeacherLeaveRequest{}).
		Where("id = ? AND status = ?", id, model.TeacherLeavePending).Updates(updates)
	return res.RowsAffected == 1, res.Error
}
