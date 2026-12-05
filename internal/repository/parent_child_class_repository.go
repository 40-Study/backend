package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

// ParentChildReadRepository: truy vấn CHỈ ĐỌC cho các route phụ huynh xem lớp học / bài tập / insight / gợi ý khoá
// của con. Mọi hàm nhận childID và tự giới hạn phạm vi theo con, để service không thể vô tình đọc dữ liệu học sinh
// khác chỉ vì quên một điều kiện.
type ParentChildReadRepository struct {
	db *gorm.DB
}

func NewParentChildReadRepository(db *gorm.DB) *ParentChildReadRepository {
	return &ParentChildReadRepository{db: db}
}

// childClassMemberStatuses: con "đang hoặc đã học" lớp. Bỏ `dropped` (con đã rời lớp, phụ huynh không cần thấy nữa).
var childClassMemberStatuses = []string{"active", "completed"}

func (r *ParentChildReadRepository) childClassesQuery(ctx context.Context, childID uuid.UUID) *gorm.DB {
	return r.db.WithContext(ctx).Model(&model.Class{}).
		Joins("JOIN student_classes sc ON sc.class_id = classes.id").
		Where("sc.student_id = ? AND sc.status IN ?", childID, childClassMemberStatuses)
}

// ListChildClasses: một trang lớp của con, lớp vào gần nhất trước. Lớp đã xoá mềm tự bị loại (GORM DeletedAt).
func (r *ParentChildReadRepository) ListChildClasses(ctx context.Context, childID uuid.UUID, page, pageSize int) ([]model.Class, int64, error) {
	var total int64
	if err := r.childClassesQuery(ctx, childID).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var classes []model.Class
	err := utils.ApplyPagination(r.childClassesQuery(ctx, childID), page, pageSize).
		Select("classes.*").
		Order("sc.enrolled_at DESC, classes.id").
		Find(&classes).Error
	return classes, total, err
}

// FindChildClass trả lớp nếu con là thành viên (active/completed) của lớp; nil nếu không (service trả 404).
func (r *ParentChildReadRepository) FindChildClass(ctx context.Context, childID, classID uuid.UUID) (*model.Class, error) {
	var class model.Class
	err := r.childClassesQuery(ctx, childID).Select("classes.*").Where("classes.id = ?", classID).First(&class).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &class, nil
}

// PrimaryTeachers: giảng viên chính của từng lớp. Lớp có nhiều giảng viên thì ưu tiên role `primary`, rồi người được
// gán sớm nhất — để tên hiển thị ổn định giữa các lần gọi.
func (r *ParentChildReadRepository) PrimaryTeachers(ctx context.Context, classIDs []uuid.UUID) (map[uuid.UUID]model.User, error) {
	out := make(map[uuid.UUID]model.User, len(classIDs))
	if len(classIDs) == 0 {
		return out, nil
	}
	var rows []model.TeacherClass
	err := r.db.WithContext(ctx).Preload("Teacher").
		Where("class_id IN ?", classIDs).
		Order("class_id, (role = 'primary') DESC, assigned_at, id").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if _, seen := out[row.ClassID]; !seen && row.Teacher.ID != uuid.Nil {
			out[row.ClassID] = row.Teacher
		}
	}
	return out, nil
}

// ActiveSchedules: lịch lặp tuần đang hiệu lực vào ngày `today` (đã bắt đầu, chưa hết hạn, chưa tắt).
func (r *ParentChildReadRepository) ActiveSchedules(ctx context.Context, classIDs []uuid.UUID, today time.Time) ([]model.ClassSchedule, error) {
	if len(classIDs) == 0 {
		return nil, nil
	}
	day := today.Format("2006-01-02")
	var schedules []model.ClassSchedule
	err := r.db.WithContext(ctx).
		Where("class_id IN ? AND is_active = ?", classIDs, true).
		Where("effective_from <= ? AND (effective_until IS NULL OR effective_until >= ?)", day, day).
		Order("class_id, day_of_week, start_time").
		Find(&schedules).Error
	return schedules, err
}

// ChildClassSession: buổi học + trạng thái điểm danh của con (rỗng nếu chưa điểm danh).
type ChildClassSession struct {
	ID               uuid.UUID
	SessionNumber    int
	Topic            *string
	Date             time.Time
	StartTime        model.TimeOfDay
	EndTime          model.TimeOfDay
	Status           string
	AttendanceStatus *string
}

// ListClassSessionsForChild: mọi buổi của lớp theo thời gian, LEFT JOIN điểm danh CỦA CON (không phải học sinh khác).
func (r *ParentChildReadRepository) ListClassSessionsForChild(ctx context.Context, childID, classID uuid.UUID) ([]ChildClassSession, error) {
	var rows []ChildClassSession
	err := r.db.WithContext(ctx).Model(&model.ClassSession{}).
		Select(`class_sessions.id, class_sessions.session_number, class_sessions.topic, class_sessions.date,
			class_sessions.start_time, class_sessions.end_time, class_sessions.status, sa.status AS attendance_status`).
		Joins("LEFT JOIN session_attendances sa ON sa.session_id = class_sessions.id AND sa.student_id = ?", childID).
		Where("class_sessions.class_id = ?", classID).
		Order("class_sessions.date, class_sessions.start_time, class_sessions.session_number").
		Scan(&rows).Error
	return rows, err
}

// ListChildGradesInClass: điểm ĐÃ CHỐT của con trong lớp, mới chấm trước.
func (r *ParentChildReadRepository) ListChildGradesInClass(ctx context.Context, childID, classID uuid.UUID) ([]model.Grade, error) {
	var grades []model.Grade
	err := r.db.WithContext(ctx).
		Where("student_id = ? AND class_id = ? AND is_final = TRUE", childID, classID).
		Order("graded_at DESC, id").
		Find(&grades).Error
	return grades, err
}

// CountChildAttendanceInClass: số bản ghi điểm danh của con theo trạng thái, chỉ trong các buổi của lớp này.
func (r *ParentChildReadRepository) CountChildAttendanceInClass(ctx context.Context, childID, classID uuid.UUID) (map[model.AttendanceStatus]int, error) {
	var rows []struct {
		Status model.AttendanceStatus
		N      int
	}
	err := r.db.WithContext(ctx).Table("session_attendances sa").
		Select("sa.status, COUNT(*) AS n").
		Joins("JOIN class_sessions cs ON cs.id = sa.session_id AND cs.deleted_at IS NULL").
		Where("sa.student_id = ? AND cs.class_id = ?", childID, classID).
		Group("sa.status").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[model.AttendanceStatus]int, len(rows))
	for _, row := range rows {
		out[row.Status] = row.N
	}
	return out, nil
}

// LatestChildGradeForAssignment: lần chấm ĐÃ CHỐT mới nhất của con cho bài tập (nil = chưa chấm).
func (r *ParentChildReadRepository) LatestChildGradeForAssignment(ctx context.Context, childID, assignmentID uuid.UUID) (*model.Grade, error) {
	var grade model.Grade
	err := r.db.WithContext(ctx).
		Where("student_id = ? AND assignment_id = ? AND is_final = TRUE", childID, assignmentID).
		Order("graded_at DESC, created_at DESC").
		First(&grade).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &grade, nil
}
