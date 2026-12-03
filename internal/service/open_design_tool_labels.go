package service

import "regexp"

// Tên hiển thị của từng bước công cụ trong dòng thời gian "AI đang làm gì" của AI Studio. Giáo viên không bao giờ
// thấy tên kỹ thuật của công cụ: công cụ chưa có nhãn hiện câu chung.
var designToolTitles = map[string]string{
	"extract_document_chunks":    "Đọc tài liệu đính kèm",
	"get_course_outline":         "Xem khung khoá học",
	"get_lesson_brief":           "Đọc nội dung bài giảng",
	"list_live_sessions":         "Xem các buổi live đã dạy",
	"get_live_session_material":  "Đọc nội dung buổi live",
	"get_teaching_insights":      "Xem tình hình lớp",
	"get_course_stats":           "Xem số học sinh và doanh thu khoá học",
	"run_slide_python":           "Dựng hình minh hoạ cho slide",
	"generate_slides_artifact":   "Soạn slide",
	"generate_quiz_artifact":     "Soạn câu hỏi trắc nghiệm",
	"generate_outline_artifact":  "Soạn dàn ý bài học",
	"generate_reading_artifact":  "Soạn bài đọc",
	"generate_exercise_artifact": "Soạn bài tập lập trình",
	"verify_exercise_tests":      "Chạy thử bài tập với lời giải tham chiếu",
	"validate_artifact_schema":   "Kiểm tra bản nháp",
	"patch_artifact":             "Chỉnh sửa bản nháp",
	"get_my_schedule":            "Xem lịch dạy",
	"get_my_classes":             "Xem các lớp đang dạy",
	"get_class_insights":         "Xem tình hình lớp học",
	"get_class_students":         "Xem học sinh trong lớp",
	"get_teacher_assignments":    "Xem bài tập và bài cần chấm",
	"get_class_sessions":         "Xem các buổi học của lớp",
	"get_absence_requests":       "Xem đơn xin nghỉ",
	"get_my_wallet":              "Xem ví và phí sàn",
	"get_my_contests":            "Xem cuộc thi của bạn",
	"get_teacher_analytics":      "Xem thống kê buổi học và bài tập",
	"todo_write":                 "Lập kế hoạch",
	"ask_user":                   "Hỏi lại giáo viên",
	"read_skill":                 "Đọc hướng dẫn soạn",
	"fetch_artifact":             "Xem lại kết quả trước đó",
}

const designToolFallbackTitle = "Đang xử lý"

func designToolTitle(tool string) string {
	if title, ok := designToolTitles[tool]; ok {
		return title
	}
	return designToolFallbackTitle
}

// Mã nội bộ của engine ("max_correction_turns", "summarize,trim"...): chữ thường không dấu nối bằng gạch dưới hoặc dấu phẩy.
var designInternalToken = regexp.MustCompile(`^[a-z0-9]+([_,][a-z0-9]+)+$`)

// designThinkingText: tiêu đề và chi tiết của một bước suy nghĩ hiện cho giáo viên. Bước engine buộc kết thúc sớm
// (hết lượt sửa, hết thời gian) hiện "Đang hoàn thiện câu trả lời"; chi tiết là mã nội bộ thì bỏ.
func designThinkingText(phase, title, detail string) (string, string) {
	if phase == "forced_finish" {
		return "Đang hoàn thiện câu trả lời", ""
	}
	if title == "" || designInternalToken.MatchString(title) {
		title = designToolFallbackTitle
	}
	if designInternalToken.MatchString(detail) {
		detail = ""
	}
	return title, detail
}
