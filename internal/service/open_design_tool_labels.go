package service

// Tên hiển thị của từng bước công cụ trong dòng thời gian "AI đang làm gì" của AI Studio. Giáo viên không bao giờ
// thấy tên kỹ thuật của công cụ: công cụ chưa có nhãn hiện câu chung.
var designToolTitles = map[string]string{
	"extract_document_chunks":    "Đọc tài liệu đính kèm",
	"get_course_outline":         "Xem khung khoá học",
	"get_lesson_brief":           "Đọc nội dung bài giảng",
	"list_live_sessions":         "Xem các buổi live đã dạy",
	"get_live_session_material":  "Đọc nội dung buổi live",
	"get_teaching_insights":      "Xem tình hình lớp",
	"run_slide_python":           "Dựng hình minh hoạ cho slide",
	"generate_slides_artifact":   "Soạn slide",
	"generate_quiz_artifact":     "Soạn câu hỏi trắc nghiệm",
	"generate_outline_artifact":  "Soạn dàn ý bài học",
	"generate_reading_artifact":  "Soạn bài đọc",
	"generate_exercise_artifact": "Soạn bài tập lập trình",
	"validate_artifact_schema":   "Kiểm tra bản nháp",
	"patch_artifact":             "Chỉnh sửa bản nháp",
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
