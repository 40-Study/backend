package dto

import "time"

// DTO cho chi tiết bài tập (#14), insight (#10) và gợi ý khoá học (#7) của phụ huynh. Contract mobile, snake_case.

// ParentChildSubmissionDto - bài nộp mới nhất của con + điểm của lần chấm mới nhất. Score/MaxScore/Feedback/GradedAt
// là null khi chưa chấm (hoặc phụ huynh bị tắt quyền xem điểm).
type ParentChildSubmissionDto struct {
	Status      string     `json:"status"` // verdict của bài nộp mới nhất: pending, accepted, wrong_answer, ...
	SubmittedAt time.Time  `json:"submitted_at"`
	Score       *float64   `json:"score"`
	MaxScore    *float64   `json:"max_score"`
	Feedback    *string    `json:"feedback"`
	GradedAt    *time.Time `json:"graded_at"`
}

// ParentChildAssignmentAttachmentDto - tệp đính kèm của bài tập. Model bài tập hiện CHƯA có đính kèm (route
// bài tập của học viên cũng không trả), nên mảng luôn rỗng; giữ kiểu để mobile không phải đổi khi có.
type ParentChildAssignmentAttachmentDto struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// ParentChildAssignmentDetailDto - GET /parent/children/:id/assignments/:assignmentId. KHÔNG có test case, code mẫu
// hay code của con: phụ huynh chỉ cần đề, hạn và kết quả.
type ParentChildAssignmentDetailDto struct {
	ID          string                               `json:"id"`
	Title       string                               `json:"title"`
	Description string                               `json:"description"`
	DueDate     *time.Time                           `json:"due_date"`
	Attachments []ParentChildAssignmentAttachmentDto `json:"attachments"`
	ClassID     string                               `json:"class_id"`
	ClassName   string                               `json:"class_name"`
	TeacherName string                               `json:"teacher_name"`
	// Status: cùng giá trị với dòng ở danh sách /assignments (not_started, in_progress, completed, overdue).
	Status     string                    `json:"status"`
	Submission *ParentChildSubmissionDto `json:"submission"`
}

// InsightRangeDto - khoảng thời gian [from, to) theo giờ Việt Nam.
type InsightRangeDto struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// InsightTrendMetricDto - chỉ số có so sánh kỳ trước. Value/Previous null = kỳ đó không có dữ liệu.
type InsightTrendMetricDto struct {
	Value    *float64 `json:"value"`
	Previous *float64 `json:"previous"`
	Trend    string   `json:"trend"` // up, down, flat
	Formula  string   `json:"formula"`
}

// InsightCountMetricDto - chỉ số đếm trong kỳ.
type InsightCountMetricDto struct {
	Value   int    `json:"value"`
	Formula string `json:"formula"`
}

type InsightMetricsDto struct {
	AverageScore   InsightTrendMetricDto `json:"average_score"`
	SubmittedCount InsightCountMetricDto `json:"submitted_count"`
	OverdueCount   InsightCountMetricDto `json:"overdue_count"`
	AttendanceRate InsightTrendMetricDto `json:"attendance_rate"`
}

// InsightSeriesPointDto - một mốc của chuỗi (ngày nếu period=week, tuần nếu period=month).
type InsightSeriesPointDto struct {
	BucketStart    time.Time `json:"bucket_start"`
	AverageScore   *float64  `json:"average_score"`
	SubmittedCount int       `json:"submitted_count"`
}

// ParentChildInsightsDto - GET /parent/children/:id/insights.
type ParentChildInsightsDto struct {
	Period        string                  `json:"period"`
	Range         InsightRangeDto         `json:"range"`
	PreviousRange InsightRangeDto         `json:"previous_range"`
	Metrics       InsightMetricsDto       `json:"metrics"`
	Series        []InsightSeriesPointDto `json:"series"`
	Notes         []string                `json:"notes"`
}

// RecommendedCourseDto - cùng DTO khoá học của danh sách công khai GET /courses, thêm lý do gợi ý.
type RecommendedCourseDto struct {
	CourseResponseDTO
	Reason string `json:"reason"`
}

// RecommendedCoursesResponseDto - GET /parent/children/:id/recommended-courses.
type RecommendedCoursesResponseDto struct {
	Items []RecommendedCourseDto `json:"items"`
}
