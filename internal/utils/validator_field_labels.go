package utils

// fieldLabels: nhãn tiếng Việt của các trường JSON hay gặp trong DTO, dùng trong câu lỗi validate hiện cho người dùng
// (web và mobile). Trường chưa có nhãn hiện tên JSON trong ngoặc kép, vẫn đọc được và không lộ tên struct Go. Thêm trường:
// thêm một dòng ở đây.
var fieldLabels = map[string]string{
	"full_name":        "Họ và tên",
	"name":             "Tên",
	"title":            "Tiêu đề",
	"description":      "Mô tả",
	"content":          "Nội dung",
	"email":            "Email",
	"phone":            "Số điện thoại",
	"password":         "Mật khẩu",
	"new_password":     "Mật khẩu mới",
	"confirm_password": "Mật khẩu xác nhận",
	"old_password":     "Mật khẩu hiện tại",
	"user_name":        "Tên đăng nhập",
	"username":         "Tên đăng nhập",
	"otp":              "Mã OTP",
	"code":             "Mã",
	"reason":           "Lý do",
	"note":             "Ghi chú",
	"status":           "Trạng thái",
	"type":             "Loại",
	"role":             "Vai trò",
	"action":           "Thao tác",
	"language":         "Ngôn ngữ",
	"difficulty":       "Độ khó",
	"time_limit":       "Giới hạn thời gian",
	"memory_limit":     "Giới hạn bộ nhớ",
	"pass_percentage":  "Tỉ lệ đạt",
	"test_cases":       "Bộ test",
	"input":            "Dữ liệu vào",
	"expected_output":  "Kết quả mong đợi",
	"start_time":       "Giờ bắt đầu",
	"end_time":         "Giờ kết thúc",
	"start_date":       "Ngày bắt đầu",
	"end_date":         "Ngày kết thúc",
	"date":             "Ngày",
	"due_date":         "Hạn nộp",
	"price":            "Giá",
	"discount_price":   "Giá khuyến mãi",
	"amount":           "Số tiền",
	"quantity":         "Số lượng",
	"max_students":     "Sĩ số tối đa",
	"capacity":         "Sĩ số",
	"score":            "Điểm",
	"max_score":        "Điểm tối đa",
	"weight":           "Trọng số",
	"duration_minutes": "Thời lượng (phút)",
	"voucher_code":     "Mã voucher",
	"payment_method":   "Phương thức thanh toán",
	"bank_name":        "Tên ngân hàng",
	"account_number":   "Số tài khoản",
	"account_name":     "Tên chủ tài khoản",
	"url":              "Đường dẫn",
	"avatar_url":       "Ảnh đại diện",
	"thumbnail_url":    "Ảnh bìa",
	"bio":              "Giới thiệu",
	"answers":          "Câu trả lời",
	"question":         "Câu hỏi",
	"options":          "Lựa chọn",
	"slots":            "Khung giờ",
	"attendances":      "Danh sách điểm danh",
}

// FieldLabel trả nhãn tiếng Việt của trường JSON (bỏ chỉ số mảng "[1]"), hoặc tên trường trong ngoặc kép khi chưa có nhãn.
func FieldLabel(field string) string {
	base := field
	for i, r := range field {
		if r == '[' {
			base = field[:i]
			break
		}
	}
	if label, ok := fieldLabels[base]; ok {
		return label
	}
	return "Trường \"" + field + "\""
}
