package seeds

// demo_scale_assignment_bank.go — ngân hàng bài tập lập trình theo danh mục, dùng cho các lớp của khoá cohort.

type scaleTask struct {
	Title, Desc, Lang, Starter, Solution string
	Tests                                [][2]string // {input, expected}; test cuối là test ẩn
}

var scaleTasks = map[string][]scaleTask{
	"lap-trinh-web": {
		{"Tính tổng giỏ hàng", "Viết hàm cartTotal(items) nhận mảng {price, qty} và trả về tổng tiền. Bỏ qua sản phẩm có qty <= 0.", "javascript",
			"function cartTotal(items) {\n  // TODO\n}\n", "function cartTotal(items) {\n  return items.filter((i) => i.qty > 0).reduce((s, i) => s + i.price * i.qty, 0);\n}\n",
			[][2]string{{`[{"price":100,"qty":2}]`, "200"}, {`[]`, "0"}, {`[{"price":50,"qty":-1},{"price":30,"qty":3}]`, "90"}}},
		{"Lọc khoá học theo từ khoá", "Viết hàm filterCourses(courses, keyword) trả về các khoá có tiêu đề chứa keyword, không phân biệt hoa thường. Keyword rỗng trả về toàn bộ.", "javascript",
			"function filterCourses(courses, keyword) {\n  // TODO\n}\n", "function filterCourses(courses, keyword) {\n  const k = keyword.trim().toLowerCase();\n  return k ? courses.filter((c) => c.title.toLowerCase().includes(k)) : courses;\n}\n",
			[][2]string{{`["React","Next"] re`, `["React"]`}, {`["React"] ""`, `["React"]`}, {`["Git"] GIT`, `["Git"]`}}},
		{"Gom nhóm đơn hàng theo ngày", "Viết hàm groupByDate(orders) trả về object với khoá là ngày (YYYY-MM-DD) và giá trị là số đơn trong ngày đó.", "javascript",
			"function groupByDate(orders) {\n  // TODO\n}\n", "function groupByDate(orders) {\n  return orders.reduce((acc, o) => {\n    const d = o.date.slice(0, 10);\n    acc[d] = (acc[d] || 0) + 1;\n    return acc;\n  }, {});\n}\n",
			[][2]string{{`[{"date":"2026-11-01T08:00"}]`, `{"2026-11-01":1}`}, {`[]`, `{}`}, {`[{"date":"2026-11-02"},{"date":"2026-11-02"}]`, `{"2026-11-02":2}`}}},
	},
	"lap-trinh-mobile": {
		{"Định dạng giá tiền VND", "Viết hàm formatVnd(amount) trả về chuỗi có dấu chấm ngăn cách hàng nghìn và hậu tố ₫, ví dụ 1490000 thành 1.490.000 ₫.", "dart",
			"String formatVnd(int amount) {\n  // TODO\n}\n", "String formatVnd(int amount) {\n  final s = amount.toString().replaceAllMapped(RegExp(r'\\B(?=(\\d{3})+(?!\\d))'), (m) => '.');\n  return '$s ₫';\n}\n",
			[][2]string{{"1490000", "1.490.000 ₫"}, {"0", "0 ₫"}, {"999", "999 ₫"}}},
		{"Đếm sản phẩm trong giỏ", "Viết hàm cartCount(items) nhận danh sách số lượng và trả về tổng số sản phẩm, bỏ qua số lượng âm.", "dart",
			"int cartCount(List<int> qty) {\n  // TODO\n}\n", "int cartCount(List<int> qty) {\n  return qty.where((q) => q > 0).fold(0, (a, b) => a + b);\n}\n",
			[][2]string{{"[1,2,3]", "6"}, {"[]", "0"}, {"[2,-1,4]", "6"}}},
		{"Kiểm tra email hợp lệ", "Viết hàm isValidEmail(text) trả về true nếu chuỗi có dạng ten@tenmien.duoi.", "dart",
			"bool isValidEmail(String text) {\n  // TODO\n}\n", "bool isValidEmail(String text) {\n  return RegExp(r'^[^@\\s]+@[^@\\s]+\\.[^@\\s]+$').hasMatch(text);\n}\n",
			[][2]string{{"a@b.com", "true"}, {"abc", "false"}, {"a@b", "false"}}},
	},
	"khoa-hoc-du-lieu": {
		{"Tính trung bình và độ lệch chuẩn", "Viết hàm describe(nums) trả về tuple (trung bình, độ lệch chuẩn mẫu) làm tròn 2 chữ số.", "python",
			"def describe(nums):\n    # TODO\n    pass\n", "import statistics\n\ndef describe(nums):\n    return round(statistics.mean(nums), 2), round(statistics.stdev(nums), 2)\n",
			[][2]string{{"[1,2,3,4,5]", "(3.0, 1.58)"}, {"[10,10,10]", "(10.0, 0.0)"}, {"[2,4]", "(3.0, 1.41)"}}},
		{"Điền giá trị thiếu bằng trung vị", "Viết hàm fill_median(values) thay các giá trị None bằng trung vị của các giá trị còn lại.", "python",
			"def fill_median(values):\n    # TODO\n    pass\n", "import statistics\n\ndef fill_median(values):\n    m = statistics.median([v for v in values if v is not None])\n    return [m if v is None else v for v in values]\n",
			[][2]string{{"[1,None,3]", "[1,2,3]"}, {"[5,5,None]", "[5,5,5]"}, {"[None,2,4,6]", "[4,2,4,6]"}}},
		{"Đếm tần suất từ", "Viết hàm word_count(text) trả về dict tần suất từ, không phân biệt hoa thường.", "python",
			"def word_count(text):\n    # TODO\n    pass\n", "from collections import Counter\n\ndef word_count(text):\n    return dict(Counter(text.lower().split()))\n",
			[][2]string{{"a A b", "{'a': 2, 'b': 1}"}, {"", "{}"}, {"x x x", "{'x': 3}"}}},
	},
	"devops-cloud": {
		{"Đếm dòng lỗi trong log", "Viết script nhận đường dẫn file log và in số dòng chứa chữ ERROR.", "bash",
			"#!/bin/bash\n# TODO\n", "#!/bin/bash\ngrep -c 'ERROR' \"$1\"\n",
			[][2]string{{"app.log", "3"}, {"empty.log", "0"}, {"mixed.log", "1"}}},
		{"Sao lưu thư mục kèm ngày", "Viết script nhận tên thư mục và tạo file nén backup-YYYY-MM-DD.tar.gz, in ra tên file.", "bash",
			"#!/bin/bash\n# TODO\n", "#!/bin/bash\nf=\"backup-$(date +%F).tar.gz\"\ntar -czf \"$f\" \"$1\" && echo \"$f\"\n",
			[][2]string{{"data", "backup-2026-11-01.tar.gz"}, {"logs", "backup-2026-11-01.tar.gz"}, {"app", "backup-2026-11-01.tar.gz"}}},
		{"Kiểm tra cổng đang lắng nghe", "Viết script nhận số cổng và in LISTEN nếu có tiến trình đang lắng nghe, ngược lại in FREE.", "bash",
			"#!/bin/bash\n# TODO\n", "#!/bin/bash\nif ss -ltn | grep -q \":$1 \"; then echo LISTEN; else echo FREE; fi\n",
			[][2]string{{"80", "LISTEN"}, {"65000", "FREE"}, {"22", "LISTEN"}}},
	},
}

var scaleFeedbackHigh = []string{
	"Code gọn, đặt tên biến rõ ràng và qua hết các test. Làm tốt lắm!",
	"Cách giải hợp lý, có xử lý trường hợp biên. Có thể thêm vài test cho dữ liệu rỗng nhé.",
	"Bài làm chắc tay, đúng yêu cầu. Lần sau thử tách hàm nhỏ hơn để dễ đọc.",
	"Rất tốt, em đã áp dụng đúng nội dung buổi học. Tiếp tục phát huy!",
}

var scaleFeedbackMid = []string{
	"Chưa xử lý trường hợp dữ liệu rỗng nên trượt test ẩn. Đọc kỹ đề và thêm điều kiện kiểm tra nhé.",
	"Ý tưởng đúng nhưng còn sai ở bước cuối. Em chạy thử với ví dụ của đề để tìm chỗ lệch.",
	"Kết quả đúng với test mẫu nhưng chưa đúng với test ẩn. Xem lại điều kiện biên.",
	"Em nên chia nhỏ hàm và đặt tên biến rõ hơn, code hiện tại hơi khó theo dõi.",
}
