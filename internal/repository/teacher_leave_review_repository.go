package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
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
//   - ClassIDs != nil: chỉ đơn của các lớp này. Service truyền vào tập lớp đã lọc theo ĐÚNG luật quyền duyệt từng đơn
//     (leaveDecider, gồm cả khoá phí sàn), nên danh sách không hiện đơn mà GET/duyệt sẽ trả 404/403.
//   - AllClasses: mọi lớp chưa xoá (admin hệ thống, hoặc người có ORG_LEAVE_APPROVE khi lọc theo tổ chức).
//   - OrganizationID: chỉ lớp thuộc tổ chức này (service đã kiểm người gọi có quyền ở đó).
//   - TeacherID: chỉ đơn của giảng viên này. DateFrom/DateTo (YYYY-MM-DD, đã kiểm): ngày của buổi, gồm hai đầu.
//
// Đơn của chính người duyệt luôn bị loại: không ai tự duyệt đơn của mình.
type TeacherLeaveReviewFilter struct {
	ReviewerID     uuid.UUID
	ClassIDs       []uuid.UUID
	AllClasses     bool
	OrganizationID *uuid.UUID
	TeacherID      *uuid.UUID
	Status         string
	DateFrom       string
	DateTo         string
}

// leaveReviewBase: đơn (không phải của người duyệt) nối buổi và lớp chưa xoá, lọc theo trạng thái.
func (r *TeacherLeaveRequestRepository) leaveReviewBase(ctx context.Context, reviewerID uuid.UUID, status string) *gorm.DB {
	q := r.db.WithContext(ctx).Model(&model.TeacherLeaveRequest{}).
		Joins("JOIN class_sessions cs ON cs.id = teacher_leave_requests.session_id").
		Joins("JOIN classes c ON c.id = cs.class_id AND c.deleted_at IS NULL").
		Where("teacher_leave_requests.teacher_id <> ?", reviewerID)
	if status != "" {
		q = q.Where("teacher_leave_requests.status = ?", status)
	}
	return q
}

// ReviewCandidateClassIDs: các lớp có đơn (theo status) mà reviewerID CÓ THỂ duyệt theo vai trên lớp: người tạo lớp, giảng
// viên chủ khoá, giảng viên chính (teacher_classes.role = primary), hoặc lớp thuộc tổ chức trong managedOrgIDs. Đây là phần
// SQL của leaveDecider; service lọc tiếp phần không viết được bằng SQL (khoá phí sàn) trước khi liệt kê.
func (r *TeacherLeaveRequestRepository) ReviewCandidateClassIDs(ctx context.Context, reviewerID uuid.UUID, managedOrgIDs []uuid.UUID, status string) ([]uuid.UUID, error) {
	cond := r.db.Where("c.created_by = ?", reviewerID).
		Or("EXISTS (SELECT 1 FROM courses co WHERE co.id = c.course_id AND co.instructor_id = ?)", reviewerID).
		Or("EXISTS (SELECT 1 FROM teacher_classes tc WHERE tc.class_id = c.id AND tc.teacher_id = ? AND tc.role = ?)", reviewerID, TeacherRolePrimary)
	if len(managedOrgIDs) > 0 {
		cond = cond.Or("c.organization_id IN ?", managedOrgIDs)
	}
	var ids []uuid.UUID
	err := r.leaveReviewBase(ctx, reviewerID, status).Where(cond).Distinct().Pluck("cs.class_id", &ids).Error
	return ids, err
}

// ListForReview: mới nhất trước, cùng thứ tự với ListForTeacher. ClassIDs rỗng (không nil) = không có lớp nào.
func (r *TeacherLeaveRequestRepository) ListForReview(ctx context.Context, f TeacherLeaveReviewFilter, page, pageSize int) ([]model.TeacherLeaveRequest, int64, error) {
	q := r.leaveReviewBase(ctx, f.ReviewerID, f.Status)
	if !f.AllClasses {
		if len(f.ClassIDs) == 0 {
			return []model.TeacherLeaveRequest{}, 0, nil
		}
		q = q.Where("cs.class_id IN ?", f.ClassIDs)
	}
	if f.OrganizationID != nil {
		q = q.Where("c.organization_id = ?", *f.OrganizationID)
	}
	if f.TeacherID != nil {
		q = q.Where("teacher_leave_requests.teacher_id = ?", *f.TeacherID)
	}
	if f.DateFrom != "" {
		q = q.Where("cs.date >= ?::date", f.DateFrom)
	}
	if f.DateTo != "" {
		q = q.Where("cs.date <= ?::date", f.DateTo)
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
//
// Phạm vi chấp nhận (04/12/2026): ngoài luồng duyệt này, trong mã chỉ seed demo ghi class_sessions.substitute_teacher_id, nên
// khoá này phủ mọi lần GÁN người dạy thay. Các thao tác làm người đó "bận" theo đường khác (tạo/đổi giờ buổi của lớp họ dạy,
// gán họ vào lớp) không lấy khoá này: trùng giờ do hai thao tác đó chạy đúng cùng lúc với một lần duyệt có thể lọt. Rủi ro thấp
// (chỉ là trùng lịch, không cấp quyền sai) và các luồng đó vốn không kiểm trùng lịch giảng viên khi ghi, nên không kéo khoá sang đó.
// Luồng mới nào ghi substitute_teacher_id phải lấy cùng khoá này.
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

// ClassStatusForShare đọc trạng thái lớp (chưa xoá) và giữ khoá FOR SHARE tới hết transaction: lưu trữ/xoá lớp chạy đồng thời
// phải chờ lần duyệt xong. found=false = lớp đã xoá. Gọi trong Transaction.
func (r *TeacherLeaveRequestRepository) ClassStatusForShare(ctx context.Context, classID uuid.UUID) (status string, found bool, err error) {
	var rows []string
	err = r.db.WithContext(ctx).Raw("SELECT status FROM classes WHERE id = ? AND deleted_at IS NULL FOR SHARE", classID).Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return "", false, err
	}
	return rows[0], true, nil
}

// SubstituteEligibleForShare kiểm lại người dạy thay trong transaction duyệt và giữ khoá FOR SHARE trên đúng các dòng làm họ
// hợp lệ, nên thu hồi vai TEACHER hay rời tổ chức chạy đồng thời phải chờ lần duyệt xong (không có cửa sổ "kiểm xong rồi mới
// bị thu hồi"). Cùng điều kiện với TeacherRepository.Exists và ClassRepository.ActiveOrgMemberExists. orgID nil = lớp cá nhân.
func (r *TeacherLeaveRequestRepository) SubstituteEligibleForShare(ctx context.Context, teacherID uuid.UUID, orgID *uuid.UUID) (isTeacher, isMember bool, err error) {
	var n []int
	err = r.db.WithContext(ctx).Raw(`SELECT 1 FROM user_system_roles usr
		JOIN system_roles sr ON sr.id = usr.system_role_id
		JOIN users u ON u.id = usr.user_id AND u.deleted_at IS NULL
		WHERE usr.user_id = ? AND sr.name = 'TEACHER' AND usr.status = ?
		LIMIT 1 FOR SHARE OF usr`, teacherID, model.UserSystemRoleStatusActive).Scan(&n).Error
	if err != nil || len(n) == 0 {
		return false, false, err
	}
	if orgID == nil {
		return true, true, nil
	}
	n = nil
	err = r.db.WithContext(ctx).Raw(`SELECT 1 FROM user_organization_roles uor
		JOIN organizations o ON o.id = uor.organization_id AND o.deleted_at IS NULL
		WHERE uor.user_id = ? AND uor.organization_id = ? AND uor.status = ?
		LIMIT 1 FOR SHARE OF uor`, teacherID, *orgID, model.UserOrgRoleStatusActive).Scan(&n).Error
	return true, len(n) > 0, err
}

// SubstituteBusy: teacherID đã có buổi khác (chưa huỷ, của lớp chưa xoá) cùng ngày giao khoảng [start, end) mà họ thực sự
// dạy: buổi họ được giao dạy thay, hoặc buổi của lớp họ được phân công mà không có người khác dạy thay và họ không có
// đơn xin nghỉ đã duyệt cho buổi đó. excludeSessionID = chính buổi đang duyệt (người dạy thay có thể là trợ giảng của lớp).
func (r *TeacherLeaveRequestRepository) SubstituteBusy(ctx context.Context, teacherID, excludeSessionID uuid.UUID, date time.Time, start, end model.TimeOfDay) (bool, error) {
	busy, err := r.SubstituteBusyMany(ctx, []uuid.UUID{teacherID}, excludeSessionID, date, start, end)
	return busy[teacherID], err
}

// SubstituteBusyMany: SubstituteBusy cho nhiều người trong MỘT truy vấn (ô chọn người dạy thay). Trả tập người bận.
func (r *TeacherLeaveRequestRepository) SubstituteBusyMany(ctx context.Context, teacherIDs []uuid.UUID, excludeSessionID uuid.UUID, date time.Time, start, end model.TimeOfDay) (map[uuid.UUID]bool, error) {
	out := make(map[uuid.UUID]bool, len(teacherIDs))
	if len(teacherIDs) == 0 {
		return out, nil
	}
	// Buổi khác cùng ngày, giao giờ, chưa huỷ, của lớp chưa xoá.
	const overlap = `cs.deleted_at IS NULL AND EXISTS (SELECT 1 FROM classes c WHERE c.id = cs.class_id AND c.deleted_at IS NULL)
		AND cs.id <> @exclude AND cs.date = CAST(@day AS date) AND cs.status <> @cancelled
		AND cs.start_time < CAST(@end AS time) AND cs.end_time > CAST(@start AS time)`
	var busy []uuid.UUID
	err := r.db.WithContext(ctx).Raw(`
		SELECT cs.substitute_teacher_id FROM class_sessions cs
		WHERE `+overlap+` AND cs.substitute_teacher_id IN @ids
		UNION
		SELECT tc.teacher_id FROM class_sessions cs JOIN teacher_classes tc ON tc.class_id = cs.class_id
		WHERE `+overlap+` AND cs.substitute_teacher_id IS NULL AND tc.teacher_id IN @ids
			AND NOT EXISTS (SELECT 1 FROM teacher_leave_requests l WHERE l.session_id = cs.id AND l.teacher_id = tc.teacher_id AND l.status = @approved)`,
		map[string]interface{}{
			"exclude": excludeSessionID, "day": date.Format("2006-01-02"), "cancelled": model.SessionCancelled,
			"start": string(start), "end": string(end), "ids": teacherIDs, "approved": model.TeacherLeaveApproved,
		}).Scan(&busy).Error
	for _, id := range busy {
		out[id] = true
	}
	return out, err
}

// PersonalSubstituteCandidates: ô chọn người dạy thay cho lớp CÁ NHÂN. Không mở ra mọi giảng viên trên nền tảng: chỉ giảng viên
// (system role TEACHER active, tài khoản đang hoạt động) đã gắn với lớp (teacher_classes), giảng viên chủ khoá của lớp, hoặc
// đang là thành viên active của một tổ chức (còn sống) mà actorID cũng là thành viên active. Sắp theo tên, tối đa limit.
func (r *TeacherLeaveRequestRepository) PersonalSubstituteCandidates(ctx context.Context, classID, actorID uuid.UUID, keyword string, limit int) ([]model.User, error) {
	q := r.db.WithContext(ctx).Model(&model.User{}).
		Where("users.is_active = ? AND users.deleted_at IS NULL", true).
		Where(`EXISTS (SELECT 1 FROM user_system_roles usr JOIN system_roles sr ON sr.id = usr.system_role_id
			WHERE usr.user_id = users.id AND sr.name = 'TEACHER' AND usr.status = ?)`, model.UserSystemRoleStatusActive).
		Where(`users.id IN (SELECT tc.teacher_id FROM teacher_classes tc WHERE tc.class_id = ?)
			OR users.id IN (SELECT co.instructor_id FROM classes c JOIN courses co ON co.id = c.course_id WHERE c.id = ?)
			OR users.id IN (SELECT mine.user_id FROM user_organization_roles mine
				JOIN user_organization_roles me ON me.organization_id = mine.organization_id AND me.user_id = ? AND me.status = ?
				JOIN organizations o ON o.id = mine.organization_id AND o.deleted_at IS NULL
				WHERE mine.status = ?)`,
			classID, classID, actorID, model.UserOrgRoleStatusActive, model.UserOrgRoleStatusActive)
	q = utils.ApplyKeywordSearch(q, keyword, "users.user_name", "users.full_name")
	var users []model.User
	err := q.Order("users.full_name ASC, users.user_name ASC").Limit(limit).Find(&users).Error
	return users, err
}

// SetSessionSubstitute ghi người dạy thay của buổi (nil = xoá). Quyền truy cập lớp/điểm danh/phòng live của người dạy thay
// đều suy ra từ cột này (substitute_access_window.go), nên không cần ghi thêm chỗ nào khác.
func (r *TeacherLeaveRequestRepository) SetSessionSubstitute(ctx context.Context, sessionID uuid.UUID, teacherID *uuid.UUID, at time.Time) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.ClassSession{}).Where("id = ?", sessionID).
			Updates(map[string]interface{}{"substitute_teacher_id": teacherID, "updated_at": at}).Error; err != nil {
			return err
		}
		// Buổi chưa dạy xong mà đã có người dạy được ghi thì bỏ ghi, để người dạy thay mới (hoặc người chính khi xoá dạy thay) được tính.
		return clearUnendedSessionTaughtBy(tx, sessionID)
	})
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

// ReopenApproved đưa đơn vừa duyệt về pending (xoá dấu vết duyệt, trả người dạy thay về giá trị người xin nghỉ đề xuất). Chỉ dùng khi
// bước huỷ buổi đi kèm việc duyệt thất bại, để đơn không kẹt ở "đã duyệt" trong khi buổi vẫn không có người dạy. false = đơn đã đổi trạng thái.
func (r *TeacherLeaveRequestRepository) ReopenApproved(ctx context.Context, id, reviewerID uuid.UUID, proposed *uuid.UUID, at time.Time) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.TeacherLeaveRequest{}).
		Where("id = ? AND status = ? AND reviewed_by = ?", id, model.TeacherLeaveApproved, reviewerID).
		Updates(map[string]interface{}{"status": model.TeacherLeavePending, "reviewed_by": nil, "reviewed_at": nil, "review_note": nil,
			"substitute_teacher_id": proposed, "updated_at": at})
	return res.RowsAffected == 1, res.Error
}

// ClassStudentAndParentIDs: học viên đang học (student_classes.status = active) của lớp và phụ huynh đang liên kết
// (parent_student_relations.status = active) với các học viên đó, bỏ tài khoản đã xoá mềm. Dùng để báo buổi học đổi người dạy.
func (r *TeacherLeaveRequestRepository) ClassStudentAndParentIDs(ctx context.Context, classID uuid.UUID) (students, parents []uuid.UUID, err error) {
	if err = r.db.WithContext(ctx).Raw(`SELECT DISTINCT u.id FROM student_classes sc JOIN users u ON u.id = sc.student_id AND u.deleted_at IS NULL
		WHERE sc.class_id = ? AND sc.status = 'active'`, classID).Scan(&students).Error; err != nil {
		return nil, nil, err
	}
	err = r.db.WithContext(ctx).Raw(`SELECT DISTINCT p.id FROM student_classes sc
		JOIN parent_student_relations psr ON psr.student_user_id = sc.student_id AND psr.status = ?
		JOIN users p ON p.id = psr.parent_user_id AND p.deleted_at IS NULL
		WHERE sc.class_id = ? AND sc.status = 'active'`, model.ParentStudentStatusActive, classID).Scan(&parents).Error
	return students, parents, err
}
