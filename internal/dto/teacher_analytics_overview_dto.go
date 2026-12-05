package dto

// Mọi mục đều theo khoảng `months` (cùng mốc `from`): học viên mới, điểm danh, bài tập tạo trong khoảng, lượt quiz nộp trong
// khoảng, doanh thu, bài học truy cập trong khoảng.
// TeacherAnalyticsOverviewResponse là bức tranh tổng quan của chính giảng viên đang đăng nhập cho trang Thống kê:
// mọi con số chỉ tính trên lớp/khoá học của họ. Tỉ lệ là 0..1; null khi chưa có mẫu để tính (UI hiện trạng thái rỗng,
// không hiện 0% giả).
type TeacherAnalyticsOverviewResponse struct {
	Months  int                    `json:"months"`
	From    string                 `json:"from"`
	To      string                 `json:"to"`
	Summary TeacherOverviewSummary `json:"summary"`
	// EnrollmentTrend: một phần tử cho MỖI tháng trong khoảng (tháng không có học viên mới vẫn có, new_students = 0).
	EnrollmentTrend     []TeacherOverviewEnrollmentMonth `json:"enrollment_trend"`
	AttendanceByClass   []TeacherOverviewAttendanceClass `json:"attendance_by_class"`
	AssignmentSubmitted []TeacherOverviewAssignment      `json:"assignment_submissions"`
	QuizScores          TeacherOverviewQuizScores        `json:"quiz_scores"`
	RevenueByMonth      []TeacherOverviewRevenueMonth    `json:"revenue_by_month"`
	TopLessons          []TeacherOverviewTopLesson       `json:"top_lessons"`
}

type TeacherOverviewSummary struct {
	TotalStudents      int64    `json:"total_students"`
	ClassCount         int64    `json:"class_count"`
	SessionsCompleted  int64    `json:"sessions_completed"`
	AttendanceRate     *float64 `json:"attendance_rate"`
	SubmissionRate     *float64 `json:"submission_rate"`
	OnTimeRate         *float64 `json:"on_time_rate"`
	QuizAttempts       int64    `json:"quiz_attempts"`
	QuizAveragePercent *float64 `json:"quiz_average_percent"`
	RevenueNet         float64  `json:"revenue_net"`
}

type TeacherOverviewEnrollmentMonth struct {
	Month       string `json:"month"` // YYYY-MM theo giờ Việt Nam
	NewStudents int64  `json:"new_students"`
	Cumulative  int64  `json:"cumulative"`
}

// TeacherOverviewAttendanceClass: đếm bản ghi điểm danh của lớp trong khoảng. Rate = (present+late)/(present+late+absent);
// excused không tính vào mẫu số (vắng có phép).
type TeacherOverviewAttendanceClass struct {
	ClassID   string   `json:"class_id"`
	ClassName string   `json:"class_name"`
	Present   int64    `json:"present"`
	Late      int64    `json:"late"`
	Absent    int64    `json:"absent"`
	Excused   int64    `json:"excused"`
	Rate      *float64 `json:"rate"`
}

// TeacherOverviewAssignment: một bài tập của lớp. Submitted = số học viên đã nộp ít nhất một lần; Late = số học viên mà
// lần nộp ĐẦU TIÊN trễ hạn; OnTime = Submitted − Late; Missing = học viên đang học chưa nộp.
type TeacherOverviewAssignment struct {
	AssignmentID string `json:"assignment_id"`
	Title        string `json:"title"`
	ClassName    string `json:"class_name"`
	Students     int64  `json:"students"`
	Submitted    int64  `json:"submitted"`
	OnTime       int64  `json:"on_time"`
	Late         int64  `json:"late"`
	Missing      int64  `json:"missing"`
}

// TeacherOverviewQuizScores: phân bố lượt làm CHÍNH THỨC đã nộp trong khoảng của quiz do giảng viên sở hữu, theo 5 khoảng điểm 20%.
type TeacherOverviewQuizScores struct {
	Attempts       int64                      `json:"attempts"`
	AveragePercent *float64                   `json:"average_percent"`
	PassRate       *float64                   `json:"pass_rate"`
	Buckets        []TeacherOverviewScoreBand `json:"buckets"`
}

type TeacherOverviewScoreBand struct {
	Label string `json:"label"` // "0-20", "20-40", ... "80-100"
	Count int64  `json:"count"`
}

// TeacherOverviewRevenueMonth: doanh thu khoá học đã thanh toán (đơn completed, không tính đơn đã hoàn tiền) theo cùng
// công thức với ví giảng viên: net = gross − phí nền tảng đã chốt.
type TeacherOverviewRevenueMonth struct {
	Month       string  `json:"month"`
	Gross       float64 `json:"gross"`
	PlatformFee float64 `json:"platform_fee"`
	Net         float64 `json:"net"`
	Orders      int64   `json:"orders"`
}

type TeacherOverviewTopLesson struct {
	LessonID      string  `json:"lesson_id"`
	Title         string  `json:"title"`
	CourseTitle   string  `json:"course_title"`
	Viewers       int64   `json:"viewers"`
	Views         int64   `json:"views"`
	Completed     int64   `json:"completed"`
	AvgWatchedPct float64 `json:"avg_watched_pct"`
}
