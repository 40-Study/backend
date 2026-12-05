package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// TeacherAnalyticsOverviewRepository gom số liệu tổng quan CỦA MỘT giảng viên cho trang Thống kê. Phạm vi "của giảng
// viên" dùng đúng định nghĩa của quản lý bài tập (assignment_manage_repository): lớp được gán trong teacher_classes
// hoặc lớp của khoá học mình là chủ; khoá học/quiz là khoá mình là instructor_id / created_by. Không có tham số nào
// cho phép đọc dữ liệu của giảng viên khác. Tháng cắt theo giờ Việt Nam.
type TeacherAnalyticsOverviewRepository struct{ db *gorm.DB }

func NewTeacherAnalyticsOverviewRepository(db *gorm.DB) *TeacherAnalyticsOverviewRepository {
	return &TeacherAnalyticsOverviewRepository{db: db}
}

const teacherOverviewTZ = "Asia/Ho_Chi_Minh"

// teacherOverviewClassesCTE: lớp chưa xoá thuộc phạm vi giảng viên (@uid).
const teacherOverviewClassesCTE = `my_classes AS (
	SELECT DISTINCT c.id, c.name FROM classes c
	LEFT JOIN courses co ON co.id = c.course_id AND co.deleted_at IS NULL
	WHERE c.deleted_at IS NULL
	  AND (co.instructor_id = @uid
	       OR EXISTS (SELECT 1 FROM teacher_classes tc WHERE tc.class_id = c.id AND tc.teacher_id = @uid))
)`

type TeacherOverviewMonthCount struct {
	Month string
	Count int64
}

// ClassCount: số lớp trong phạm vi.
func (r *TeacherAnalyticsOverviewRepository) ClassCount(ctx context.Context, teacherID uuid.UUID) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Raw(`WITH `+teacherOverviewClassesCTE+` SELECT COUNT(*) FROM my_classes`,
		map[string]interface{}{"uid": teacherID}).Scan(&n).Error
	return n, err
}

// studentFirstSeenCTE: mỗi học viên một dòng, first_at = lần đầu vào lớp hoặc ghi danh khoá của giảng viên.
const studentFirstSeenCTE = `first_seen AS (
	SELECT student_id, MIN(at) AS first_at FROM (
		SELECT sc.student_id, sc.enrolled_at AS at FROM student_classes sc
		JOIN my_classes mc ON mc.id = sc.class_id WHERE sc.status = 'active'
		UNION ALL
		SELECT e.user_id, e.enrolled_at FROM enrollments e
		JOIN courses co ON co.id = e.course_id
		WHERE co.instructor_id = @uid AND co.deleted_at IS NULL AND e.deleted_at IS NULL
	) x WHERE at IS NOT NULL GROUP BY student_id
)`

// NewStudentsByMonth: số học viên lần đầu xuất hiện theo từng tháng kể từ `from`, và số đã có trước `from`.
func (r *TeacherAnalyticsOverviewRepository) NewStudentsByMonth(ctx context.Context, teacherID uuid.UUID, from time.Time) (before int64, rows []TeacherOverviewMonthCount, err error) {
	args := map[string]interface{}{"uid": teacherID, "from": from, "tz": teacherOverviewTZ}
	with := `WITH ` + teacherOverviewClassesCTE + `, ` + studentFirstSeenCTE
	if err = r.db.WithContext(ctx).Raw(with+` SELECT COUNT(*) FROM first_seen WHERE first_at < @from`, args).Scan(&before).Error; err != nil {
		return
	}
	err = r.db.WithContext(ctx).Raw(with+`
		SELECT to_char(date_trunc('month', first_at AT TIME ZONE @tz), 'YYYY-MM') AS month, COUNT(*) AS count
		FROM first_seen WHERE first_at >= @from GROUP BY 1 ORDER BY 1`, args).Scan(&rows).Error
	return
}

type TeacherOverviewAttendanceRow struct {
	ClassID   uuid.UUID
	ClassName string
	Present   int64
	Late      int64
	Absent    int64
	Excused   int64
}

const attendanceFilterSQL = `
	COUNT(*) FILTER (WHERE sa.status = 'present') AS present,
	COUNT(*) FILTER (WHERE sa.status = 'late') AS late,
	COUNT(*) FILTER (WHERE sa.status = 'absent') AS absent,
	COUNT(*) FILTER (WHERE sa.status = 'excused') AS excused
	FROM session_attendances sa
	JOIN class_sessions cs ON cs.id = sa.session_id AND cs.deleted_at IS NULL
	JOIN my_classes mc ON mc.id = cs.class_id
	WHERE cs.date >= @from_date AND cs.date <= @to_date`

// AttendanceByClass: điểm danh theo lớp trong khoảng ngày, lớp nhiều bản ghi nhất trước, tối đa `limit` lớp.
func (r *TeacherAnalyticsOverviewRepository) AttendanceByClass(ctx context.Context, teacherID uuid.UUID, fromDate, toDate string, limit int) ([]TeacherOverviewAttendanceRow, error) {
	var rows []TeacherOverviewAttendanceRow
	err := r.db.WithContext(ctx).Raw(`WITH `+teacherOverviewClassesCTE+`
		SELECT mc.id AS class_id, mc.name AS class_name,`+attendanceFilterSQL+`
		GROUP BY mc.id, mc.name HAVING COUNT(*) > 0
		ORDER BY COUNT(*) DESC, mc.name LIMIT @limit`,
		map[string]interface{}{"uid": teacherID, "from_date": fromDate, "to_date": toDate, "limit": limit}).Scan(&rows).Error
	return rows, err
}

// AttendanceTotals: tổng điểm danh của mọi lớp trong khoảng (không giới hạn top).
func (r *TeacherAnalyticsOverviewRepository) AttendanceTotals(ctx context.Context, teacherID uuid.UUID, fromDate, toDate string) (TeacherOverviewAttendanceRow, error) {
	var row TeacherOverviewAttendanceRow
	err := r.db.WithContext(ctx).Raw(`WITH `+teacherOverviewClassesCTE+`
		SELECT `+attendanceFilterSQL,
		map[string]interface{}{"uid": teacherID, "from_date": fromDate, "to_date": toDate}).Scan(&row).Error
	return row, err
}

// CompletedSessions: số buổi đã hoàn thành của lớp giảng viên trong khoảng ngày.
func (r *TeacherAnalyticsOverviewRepository) CompletedSessions(ctx context.Context, teacherID uuid.UUID, fromDate, toDate string) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Raw(`WITH `+teacherOverviewClassesCTE+`
		SELECT COUNT(*) FROM class_sessions cs JOIN my_classes mc ON mc.id = cs.class_id
		WHERE cs.deleted_at IS NULL AND cs.status = 'completed' AND cs.date >= @from_date AND cs.date <= @to_date`,
		map[string]interface{}{"uid": teacherID, "from_date": fromDate, "to_date": toDate}).Scan(&n).Error
	return n, err
}

type TeacherOverviewAssignmentRow struct {
	AssignmentID uuid.UUID
	Title        string
	ClassName    string
	Students     int64
	Submitted    int64
	Late         int64
}

// firstSubmissionSQL: lần nộp đầu tiên của từng học viên cho từng bài (is_late của lần đó quyết định đúng/trễ hạn).
// assignmentRowSelect chỉ đếm học viên đang học lớp, để số đã nộp không vượt sĩ số.
const firstSubmissionSQL = `first_sub AS (
	SELECT DISTINCT ON (s.assignment_id, s.user_id) s.assignment_id, s.user_id, s.is_late
	FROM submissions s WHERE s.deleted_at IS NULL AND s.assignment_id IN (SELECT id FROM scoped)
	ORDER BY s.assignment_id, s.user_id, s.created_at
)`

const assignmentRowSelect = `
	SELECT sc.id AS assignment_id, sc.title, sc.class_name,
		(SELECT COUNT(*) FROM student_classes st WHERE st.class_id = sc.class_id AND st.status = 'active') AS students,
		COUNT(fs.user_id) AS submitted,
		COUNT(fs.user_id) FILTER (WHERE fs.is_late) AS late
	FROM scoped sc LEFT JOIN first_sub fs ON fs.assignment_id = sc.id
		AND EXISTS (SELECT 1 FROM student_classes st2 WHERE st2.class_id = sc.class_id AND st2.student_id = fs.user_id AND st2.status = 'active')`

// RecentAssignments: `limit` bài tập (đã xuất bản, tạo từ `from`) mới nhất của lớp giảng viên kèm số nộp/trễ.
func (r *TeacherAnalyticsOverviewRepository) RecentAssignments(ctx context.Context, teacherID uuid.UUID, from time.Time, limit int) ([]TeacherOverviewAssignmentRow, error) {
	var rows []TeacherOverviewAssignmentRow
	err := r.db.WithContext(ctx).Raw(`WITH `+teacherOverviewClassesCTE+`,
		scoped AS (
			SELECT a.id, a.title, a.class_id, a.created_at, mc.name AS class_name FROM assignments a
			JOIN my_classes mc ON mc.id = a.class_id
			WHERE a.deleted_at IS NULL AND a.is_published AND a.created_at >= @from ORDER BY a.created_at DESC LIMIT @limit
		), `+firstSubmissionSQL+assignmentRowSelect+`
		GROUP BY sc.id, sc.title, sc.class_id, sc.class_name, sc.created_at ORDER BY sc.created_at DESC`,
		map[string]interface{}{"uid": teacherID, "from": from, "limit": limit}).Scan(&rows).Error
	return rows, err
}

// AssignmentTotals: cộng dồn mọi bài đã xuất bản (tạo từ `from`) của lớp giảng viên (mẫu số của tỉ lệ nộp/đúng hạn trên thẻ tổng quan).
func (r *TeacherAnalyticsOverviewRepository) AssignmentTotals(ctx context.Context, teacherID uuid.UUID, from time.Time) (TeacherOverviewAssignmentRow, error) {
	var row TeacherOverviewAssignmentRow
	err := r.db.WithContext(ctx).Raw(`WITH `+teacherOverviewClassesCTE+`,
		scoped AS (
			SELECT a.id, a.title, a.class_id, mc.name AS class_name FROM assignments a
			JOIN my_classes mc ON mc.id = a.class_id WHERE a.deleted_at IS NULL AND a.is_published AND a.created_at >= @from
		), `+firstSubmissionSQL+`,
		per AS (`+assignmentRowSelect+` GROUP BY sc.id, sc.title, sc.class_id, sc.class_name)
		SELECT COALESCE(SUM(students), 0) AS students, COALESCE(SUM(submitted), 0) AS submitted, COALESCE(SUM(late), 0) AS late FROM per`,
		map[string]interface{}{"uid": teacherID, "from": from}).Scan(&row).Error
	return row, err
}

type TeacherOverviewQuizRow struct {
	Bucket int
	Count  int64
	Passed int64
	Sum    float64
}

// QuizScoreBuckets: lượt làm chính thức (mode official, không tính luyện tập và thi đấu) đã nộp từ `from` của quiz giảng
// viên sở hữu (người tạo hoặc chủ khoá), gom theo khoảng điểm 20% (bucket 0..4; 100% vào bucket 4).
func (r *TeacherAnalyticsOverviewRepository) QuizScoreBuckets(ctx context.Context, teacherID uuid.UUID, from time.Time) ([]TeacherOverviewQuizRow, error) {
	var rows []TeacherOverviewQuizRow
	err := r.db.WithContext(ctx).Raw(`
		SELECT LEAST(FLOOR(qa.percentage / 20), 4)::int AS bucket, COUNT(*) AS count,
			COUNT(*) FILTER (WHERE qa.is_passed) AS passed, COALESCE(SUM(qa.percentage), 0) AS sum
		FROM quiz_attempts qa
		JOIN quizzes q ON q.id = qa.quiz_id AND q.deleted_at IS NULL
		LEFT JOIN lessons l ON l.id = q.lesson_id
		LEFT JOIN sections sec ON sec.id = l.section_id
		LEFT JOIN courses co ON co.id = COALESCE(q.course_id, sec.course_id) AND co.deleted_at IS NULL
		WHERE (q.created_by = @uid OR co.instructor_id = @uid)
		  AND qa.completed_at >= @from AND qa.mode = 'official' AND qa.percentage IS NOT NULL
		GROUP BY 1 ORDER BY 1`, map[string]interface{}{"uid": teacherID, "from": from}).Scan(&rows).Error
	return rows, err
}

type TeacherOverviewRevenueRow struct {
	Month  string
	Gross  float64
	Fee    float64
	Orders int64
}

// RevenueByMonth: doanh thu đơn completed của khoá mình theo tháng thanh toán kể từ `from`; cùng teacherItemFeeShareSQL
// với ví giảng viên nên tổng khớp total_earnings (đơn hoàn tiền không tính).
func (r *TeacherAnalyticsOverviewRepository) RevenueByMonth(ctx context.Context, teacherID uuid.UUID, from time.Time) ([]TeacherOverviewRevenueRow, error) {
	var rows []TeacherOverviewRevenueRow
	// Thứ tự `?` theo vị trí trong SQL: subquery phí (trong JOIN) trước, rồi WHERE.
	err := r.db.WithContext(ctx).Raw(`
		SELECT to_char(date_trunc('month', COALESCE(orders.paid_at, orders.created_at) AT TIME ZONE '`+teacherOverviewTZ+`'), 'YYYY-MM') AS month,
			COALESCE(SUM(order_items.final_price), 0) AS gross, COALESCE(SUM(item_fee.fee_share), 0) AS fee,
			COUNT(DISTINCT orders.id) AS orders
		FROM order_items `+teacherEarningsJoins+`
		WHERE courses.instructor_id = ? AND orders.status = 'completed' AND COALESCE(orders.paid_at, orders.created_at) >= ?
		GROUP BY 1 ORDER BY 1`, []uuid.UUID{teacherID}, teacherID, from).Scan(&rows).Error
	return rows, err
}

type TeacherOverviewLessonRow struct {
	LessonID      uuid.UUID
	Title         string
	CourseTitle   string
	Viewers       int64
	Views         int64
	Completed     int64
	AvgWatchedPct float64
}

// TopLessons: bài học của khoá mình có nhiều học viên mở nhất kể từ `from` (theo lần truy cập gần nhất).
func (r *TeacherAnalyticsOverviewRepository) TopLessons(ctx context.Context, teacherID uuid.UUID, from time.Time, limit int) ([]TeacherOverviewLessonRow, error) {
	var rows []TeacherOverviewLessonRow
	err := r.db.WithContext(ctx).Raw(`
		SELECT l.id AS lesson_id, l.title, co.title AS course_title,
			COUNT(DISTINCT lp.user_id) AS viewers, COALESCE(SUM(GREATEST(lp.views_count, 1)), 0) AS views,
			COUNT(*) FILTER (WHERE lp.status = 'completed') AS completed,
			COALESCE(ROUND(AVG(lp.watched_pct), 0), 0) AS avg_watched_pct
		FROM lesson_progress lp
		JOIN lessons l ON l.id = lp.lesson_id
		JOIN sections sec ON sec.id = l.section_id AND sec.deleted_at IS NULL
		JOIN courses co ON co.id = sec.course_id AND co.deleted_at IS NULL
		WHERE co.instructor_id = @uid AND lp.deleted_at IS NULL AND lp.last_accessed_at >= @from
		GROUP BY l.id, l.title, co.title
		ORDER BY viewers DESC, views DESC, l.title LIMIT @limit`,
		map[string]interface{}{"uid": teacherID, "from": from, "limit": limit}).Scan(&rows).Error
	return rows, err
}
