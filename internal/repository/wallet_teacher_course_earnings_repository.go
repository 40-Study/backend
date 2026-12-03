package repository

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
)

// TeacherCourseEarnings: phần giảng viên (sau phí nền tảng) và số đơn đã thanh toán của MỘT khoá.
type TeacherCourseEarnings struct {
	CourseID   uuid.UUID
	Earnings   decimal.Decimal
	OrderCount int64
}

// GetTeacherEarningsByCourse chia GetTeacherEarnings theo khoá, cùng công thức chia phí (teacherEarningsJoins) nên
// tổng các khoá (since = nil) khớp total_earnings ở ví giảng viên. Chỉ tính khoá do chính teacherID sở hữu
// (courses.instructor_id) và đơn `completed`; since != nil thì chỉ tính đơn thanh toán từ thời điểm đó.
// Khoá chưa có đơn nào vắng mặt trong kết quả (= 0).
func (r *WalletRepository) GetTeacherEarningsByCourse(teacherID uuid.UUID, courseIDs []uuid.UUID, since *time.Time) (map[uuid.UUID]TeacherCourseEarnings, error) {
	out := make(map[uuid.UUID]TeacherCourseEarnings, len(courseIDs))
	if len(courseIDs) == 0 {
		return out, nil
	}
	query := r.db.Model(&model.OrderItem{}).
		Joins(teacherEarningsJoins, []uuid.UUID{teacherID}).
		Where("courses.instructor_id = ? AND orders.status = ? AND order_items.course_id IN ?", teacherID, "completed", courseIDs)
	if since != nil {
		query = query.Where("COALESCE(orders.paid_at, orders.created_at) >= ?", *since)
	}
	var rows []TeacherCourseEarnings
	err := query.
		Select("order_items.course_id AS course_id, COALESCE(SUM(" + teacherShareExpr + "), 0) AS earnings, COUNT(DISTINCT orders.id) AS order_count").
		Group("order_items.course_id").
		Scan(&rows).Error
	for _, row := range rows {
		out[row.CourseID] = row
	}
	return out, err
}
