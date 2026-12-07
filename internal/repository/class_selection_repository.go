package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// ErrClassFull: lớp đã đủ MaxStudents (EnrollStudentWithLock). Giữ nguyên chuỗi cũ "class is full".
var ErrClassFull = errors.New("class is full")

// ClassSelectionRepository: truy vấn cho tính năng chọn lớp khi mua khoá (lớp mở, xếp lớp sau thanh toán, dedupe thông báo).
type ClassSelectionRepository struct {
	db *gorm.DB
}

func NewClassSelectionRepository(db *gorm.DB) *ClassSelectionRepository {
	return &ClassSelectionRepository{db: db}
}

// CourseBrief: phần của khoá học mà luồng chọn lớp cần.
type CourseBrief struct {
	ID           uuid.UUID
	Title        string
	Status       string
	InstructorID uuid.UUID
	DeliveryMode string
}

// GetCourseBrief trả nil khi khoá không tồn tại (kể cả đã xoá mềm).
func (r *ClassSelectionRepository) GetCourseBrief(ctx context.Context, courseID uuid.UUID) (*CourseBrief, error) {
	var c CourseBrief
	res := r.db.WithContext(ctx).Model(&model.Course{}).
		Select("id", "title", "status", "instructor_id", "delivery_mode").Where("id = ?", courseID).Limit(1).Scan(&c)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, nil
	}
	return &c, nil
}

// GetClass trả nil khi lớp không tồn tại (kể cả đã xoá mềm).
func (r *ClassSelectionRepository) GetClass(ctx context.Context, classID uuid.UUID) (*model.Class, error) {
	var class model.Class
	if err := r.db.WithContext(ctx).Where("id = ?", classID).First(&class).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &class, nil
}

// ListActiveClasses: lớp status=active của khoá chưa kết thúc (end_date rỗng hoặc >= today, "2006-01-02" giờ VN; lớp không có
// end_date mà buổi cuối đã qua cũng coi là kết thúc, xem classEndedBySessionsSQL), theo start_date (rỗng xếp cuối) rồi tên.
func (r *ClassSelectionRepository) ListActiveClasses(ctx context.Context, courseID uuid.UUID, today string) ([]model.Class, error) {
	var classes []model.Class
	err := r.db.WithContext(ctx).
		Where("course_id = ? AND status = 'active' AND (end_date IS NULL OR end_date >= ?) AND NOT "+classEndedBySessionsSQL,
			courseID, today, today, today).
		Order("start_date ASC NULLS LAST, name ASC").
		Find(&classes).Error
	return classes, err
}

// CourseHasActiveClass: khoá có ít nhất một lớp status=active CHƯA kết thúc (cùng điều kiện với ListActiveClasses, today
// "2006-01-02" giờ VN), tức là có lớp để xếp. Lớp đã qua end_date không tính: không còn chỗ nào để giáo viên xếp vào.
func (r *ClassSelectionRepository) CourseHasActiveClass(ctx context.Context, courseID uuid.UUID, today string) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.Class{}).
		Where("course_id = ? AND status = 'active' AND (end_date IS NULL OR end_date >= ?) AND NOT "+classEndedBySessionsSQL,
			courseID, today, today, today).
		Limit(1).Count(&n).Error
	return n > 0, err
}

// StudentCounts: số dòng student_classes ĐANG GIỮ CHỖ (StudentClassSeatCondition) theo lớp — CÙNG phép đếm với EnrollStudentWithLock nên
// số chỗ hiển thị khớp số chỗ thật.
func (r *ClassSelectionRepository) StudentCounts(ctx context.Context, classIDs []uuid.UUID) (map[uuid.UUID]int, error) {
	out := map[uuid.UUID]int{}
	if len(classIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		ClassID uuid.UUID
		N       int
	}
	err := r.db.WithContext(ctx).Model(&model.StudentClass{}).
		Select("class_id, COUNT(*) AS n").Where("class_id IN ? AND "+StudentClassSeatCondition, classIDs).Group("class_id").Scan(&rows).Error
	for _, row := range rows {
		out[row.ClassID] = row.N
	}
	return out, err
}

// ClassTeacher: giảng viên của một lớp (chỉ id + tên hiển thị).
type ClassTeacher struct {
	ClassID  uuid.UUID
	ID       uuid.UUID
	FullName string
}

// teacherFallbackName: tên hiển thị công khai khi giảng viên chưa có full_name. KHÔNG dùng user_name (là tên đăng nhập).
const teacherFallbackName = "Giáo viên"

// ClassTeachers: giảng viên các lớp, tên = full_name hoặc "Giáo viên" khi chưa có (không lộ user_name); bỏ user đã xoá mềm.
func (r *ClassSelectionRepository) ClassTeachers(ctx context.Context, classIDs []uuid.UUID) ([]ClassTeacher, error) {
	if len(classIDs) == 0 {
		return nil, nil
	}
	var out []ClassTeacher
	err := r.db.WithContext(ctx).Table("teacher_classes AS tc").
		Select("tc.class_id AS class_id, u.id AS id, COALESCE(NULLIF(u.full_name, ''), ?) AS full_name", teacherFallbackName).
		Joins("JOIN users u ON u.id = tc.teacher_id AND u.deleted_at IS NULL").
		Where("tc.class_id IN ?", classIDs).Order("tc.assigned_at ASC, u.id ASC").Scan(&out).Error
	return out, err
}

// ActiveSchedules: lịch học định kỳ đang hoạt động (is_active) của các lớp.
func (r *ClassSelectionRepository) ActiveSchedules(ctx context.Context, classIDs []uuid.UUID) ([]model.ClassSchedule, error) {
	if len(classIDs) == 0 {
		return nil, nil
	}
	var out []model.ClassSchedule
	err := r.db.WithContext(ctx).Where("class_id IN ? AND is_active = true", classIDs).
		Order("day_of_week ASC, start_time ASC").Find(&out).Error
	return out, err
}

// NextSessions: với mỗi lớp trong classIDs, buổi học chưa huỷ có giờ bắt đầu sớm nhất còn ở tương lai (today "2006-01-02" và
// nowHM "15:04", giờ VN; buổi hôm nay chỉ tính khi start_time >= nowHM). MỘT truy vấn có chặn: DISTINCT ON (class_id), không tải
// mọi buổi tương lai của mọi lớp, không giới hạn số ngày tới.
func (r *ClassSelectionRepository) NextSessions(ctx context.Context, classIDs []uuid.UUID, today, nowHM string) (map[uuid.UUID]model.ClassSession, error) {
	out := map[uuid.UUID]model.ClassSession{}
	if len(classIDs) == 0 {
		return out, nil
	}
	var rows []model.ClassSession
	err := r.db.WithContext(ctx).Raw(`
		SELECT DISTINCT ON (class_id) *
		FROM class_sessions
		WHERE class_id IN ? AND deleted_at IS NULL AND status <> 'cancelled'
		  AND (date > ?::date OR (date = ?::date AND start_time >= ?::time))
		ORDER BY class_id, date ASC, start_time ASC`, classIDs, today, today, nowHM).Scan(&rows).Error
	for _, se := range rows {
		out[se.ClassID] = se
	}
	return out, err
}

// SessionSlots: mọi buổi thật chưa xoá (kể cả đã huỷ) từ today trở đi của từng lớp, chỉ các cột định danh ô lịch (ngày, giờ,
// schedule_id). Dùng để biết ô lịch lặp nào đã có buổi thật (hoặc đã bị huỷ) và không suy thêm.
func (r *ClassSelectionRepository) SessionSlots(ctx context.Context, classIDs []uuid.UUID, today string) (map[uuid.UUID][]model.ClassSession, error) {
	out := map[uuid.UUID][]model.ClassSession{}
	if len(classIDs) == 0 {
		return out, nil
	}
	var rows []model.ClassSession
	err := r.db.WithContext(ctx).Select("class_id", "schedule_id", "date", "start_time").
		Where("class_id IN ? AND date >= ?::date", classIDs, today).Find(&rows).Error
	for _, se := range rows {
		out[se.ClassID] = append(out[se.ClassID], se)
	}
	return out, err
}

// OrganizationNames: tên các tổ chức chưa xoá, theo id.
func (r *ClassSelectionRepository) OrganizationNames(ctx context.Context, orgIDs []uuid.UUID) (map[uuid.UUID]string, error) {
	out := map[uuid.UUID]string{}
	if len(orgIDs) == 0 {
		return out, nil
	}
	var rows []model.Organization
	err := r.db.WithContext(ctx).Select("id", "name").Where("id IN ?", orgIDs).Find(&rows).Error
	for _, o := range rows {
		out[o.ID] = o.Name
	}
	return out, err
}

// MemberClassIDs: trong classIDs, những lớp userID đang là thành viên (cùng điều kiện "active" với StudentClassExists).
func (r *ClassSelectionRepository) MemberClassIDs(ctx context.Context, userID uuid.UUID, classIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := map[uuid.UUID]bool{}
	if len(classIDs) == 0 {
		return out, nil
	}
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Model(&model.StudentClass{}).
		Where("student_id = ? AND class_id IN ? AND "+StudentClassActiveCondition, userID, classIDs).
		Pluck("class_id", &ids).Error
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}

// ClassTeacherIDs: id giảng viên của lớp.
func (r *ClassSelectionRepository) ClassTeacherIDs(ctx context.Context, classID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Model(&model.TeacherClass{}).Where("class_id = ?", classID).Pluck("teacher_id", &ids).Error
	return ids, err
}

// UserDisplayName: full_name hoặc user_name; rỗng khi không tìm thấy.
func (r *ClassSelectionRepository) UserDisplayName(ctx context.Context, userID uuid.UUID) (string, error) {
	var name string
	err := r.db.WithContext(ctx).Table("users").
		Select("COALESCE(NULLIF(full_name, ''), user_name)").Where("id = ?", userID).Limit(1).Scan(&name).Error
	return name, err
}

// SetCartItemClass đổi lớp đã chọn của một mục giỏ (nil = bỏ chọn); trả false khi mục không tồn tại.
func (r *ClassSelectionRepository) SetCartItemClass(ctx context.Context, userID, courseID uuid.UUID, classID *uuid.UUID) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.CartItem{}).
		Where("user_id = ? AND course_id = ?", userID, courseID).Update("class_id", classID)
	return res.RowsAffected > 0, res.Error
}

// SetOrderItemClass ghi lại lớp cho mục đơn (dùng khi tái sử dụng đơn pending đang mở với lựa chọn lớp mới). Nhận tx của caller.
func (r *ClassSelectionRepository) SetOrderItemClass(tx *gorm.DB, orderID, courseID uuid.UUID, classID *uuid.UUID) error {
	return tx.Model(&model.OrderItem{}).Where("order_id = ? AND course_id = ?", orderID, courseID).
		Update("class_id", classID).Error
}

// NoticeExists: user đã có thông báo (kind, orderID) chưa — khoá chống gửi lặp khi fulfillment chạy lại. orderID rỗng = không dedupe.
func (r *ClassSelectionRepository) NoticeExists(ctx context.Context, userID, orderID uuid.UUID, kind string, courseID uuid.UUID) (bool, error) {
	if orderID == uuid.Nil {
		return false, nil
	}
	var n int64
	err := r.db.WithContext(ctx).Model(&model.Notification{}).
		Where("user_id = ? AND notification_type = 'course_update' AND data->>'kind' = ? AND data->>'order_id' = ? AND data->>'course_id' = ?",
			userID, kind, orderID.String(), courseID.String()).
		Limit(1).Count(&n).Error
	return n > 0, err
}

// MemberClassesInCourse: các lớp của khoá courseID mà userID đang là thành viên (cùng điều kiện "active" với
// StudentClassExists), mới tham gia trước; bỏ lớp đã xoá mềm. Dùng cho "lớp của tôi trong khoá" và chống xếp vào lớp thứ hai.
func (r *ClassSelectionRepository) MemberClassesInCourse(ctx context.Context, userID, courseID uuid.UUID) ([]model.Class, error) {
	return memberClassesInCourse(r.db.WithContext(ctx), userID, courseID)
}

// MarkOrderItemsClassAssigned đánh dấu bước xếp lớp của các mục đơn đã XONG (idempotent: giữ mốc đầu tiên).
func (r *ClassSelectionRepository) MarkOrderItemsClassAssigned(ctx context.Context, itemIDs []uuid.UUID, at time.Time) error {
	if len(itemIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Model(&model.OrderItem{}).
		Where("id IN ? AND class_assigned_at IS NULL", itemIDs).Update("class_assigned_at", at).Error
}

// PendingClassItem: mục đơn đã hoàn tất có chọn lớp mà bước xếp lớp chưa xong, kèm chủ đơn.
type PendingClassItem struct {
	Item   model.OrderItem
	UserID uuid.UUID
}

// PendingClassItems: mục đơn (class_id có, class_assigned_at NULL) của đơn ĐÃ HOÀN TẤT, hoàn tất trước `cutoff` (chừa thời gian
// cho lượt xếp lớp đang chạy ngay sau commit, tránh hai lượt chạy chồng). orderID != Nil thì chỉ đơn đó, ngược lại tối đa
// `limit` mục cũ nhất. Mốc hoàn tất = paid_at, không có thì created_at.
func (r *ClassSelectionRepository) PendingClassItems(ctx context.Context, orderID uuid.UUID, cutoff time.Time, limit int) ([]PendingClassItem, error) {
	q := r.db.WithContext(ctx).Table("order_items AS oi").
		Joins("JOIN orders o ON o.id = oi.order_id").
		Where("o.status = 'completed' AND oi.class_id IS NOT NULL AND oi.class_assigned_at IS NULL AND COALESCE(o.paid_at, o.created_at) <= ?", cutoff)
	if orderID != uuid.Nil {
		q = q.Where("oi.order_id = ?", orderID)
	}
	var rows []struct {
		model.OrderItem
		OrderUserID uuid.UUID
	}
	err := q.Select("oi.*, o.user_id AS order_user_id").Order("COALESCE(o.paid_at, o.created_at) ASC, oi.id ASC").Limit(limit).Scan(&rows).Error
	out := make([]PendingClassItem, len(rows))
	for i, row := range rows {
		out[i] = PendingClassItem{Item: row.OrderItem, UserID: row.OrderUserID}
	}
	return out, err
}
