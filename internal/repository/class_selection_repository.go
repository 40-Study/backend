package repository

import (
	"context"
	"errors"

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
}

// GetCourseBrief trả nil khi khoá không tồn tại (kể cả đã xoá mềm).
func (r *ClassSelectionRepository) GetCourseBrief(ctx context.Context, courseID uuid.UUID) (*CourseBrief, error) {
	var c CourseBrief
	res := r.db.WithContext(ctx).Model(&model.Course{}).
		Select("id", "title", "status", "instructor_id").Where("id = ?", courseID).Limit(1).Scan(&c)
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

// ListActiveClasses: lớp status=active của khoá chưa kết thúc (end_date rỗng hoặc >= today, "2006-01-02" giờ VN),
// theo start_date (rỗng xếp cuối) rồi tên.
func (r *ClassSelectionRepository) ListActiveClasses(ctx context.Context, courseID uuid.UUID, today string) ([]model.Class, error) {
	var classes []model.Class
	err := r.db.WithContext(ctx).
		Where("course_id = ? AND status = 'active' AND (end_date IS NULL OR end_date >= ?)", courseID, today).
		Order("start_date ASC NULLS LAST, name ASC").
		Find(&classes).Error
	return classes, err
}

// CourseHasActiveClass: khoá có ít nhất một lớp status=active (không loại lớp đã qua end_date, theo quyết định hợp đồng).
func (r *ClassSelectionRepository) CourseHasActiveClass(ctx context.Context, courseID uuid.UUID) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.Class{}).
		Where("course_id = ? AND status = 'active'", courseID).Limit(1).Count(&n).Error
	return n > 0, err
}

// StudentCounts: số dòng student_classes theo lớp — CÙNG phép đếm với EnrollStudentWithLock nên số chỗ hiển thị khớp số chỗ thật.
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
		Select("class_id, COUNT(*) AS n").Where("class_id IN ?", classIDs).Group("class_id").Scan(&rows).Error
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

// ClassTeachers: giảng viên các lớp, tên = full_name hoặc user_name khi chưa có; bỏ user đã xoá mềm.
func (r *ClassSelectionRepository) ClassTeachers(ctx context.Context, classIDs []uuid.UUID) ([]ClassTeacher, error) {
	if len(classIDs) == 0 {
		return nil, nil
	}
	var out []ClassTeacher
	err := r.db.WithContext(ctx).Table("teacher_classes AS tc").
		Select("tc.class_id AS class_id, u.id AS id, COALESCE(NULLIF(u.full_name, ''), u.user_name) AS full_name").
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

// UpcomingSessions: buổi học sắp tới (status scheduled, từ ngày today, "2006-01-02") — buổi sớm nhất mỗi lớp.
func (r *ClassSelectionRepository) UpcomingSessions(ctx context.Context, classIDs []uuid.UUID, today string) ([]model.ClassSession, error) {
	if len(classIDs) == 0 {
		return nil, nil
	}
	var out []model.ClassSession
	err := r.db.WithContext(ctx).Where("class_id IN ? AND status = 'scheduled' AND date >= ?", classIDs, today).
		Order("date ASC, start_time ASC").Find(&out).Error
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
