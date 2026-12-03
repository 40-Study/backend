package seeds

// demo_scale_assignment_bank.go — ngân hàng bài tập lập trình theo danh mục, dùng cho các lớp của khoá cohort.

type scaleTask struct {
	Title, Desc, Lang, Starter, Solution string
	Tests                                [][2]string // {input, expected}; test cuối là test ẩn
}

var scaleTasks = map[string][]scaleTask{
	"lap-trinh-web": {
		{"Tính tổng giỏ hàng", demoCartTotalDescription, "javascript", demoCartTotalStarter, demoCartTotalSolution,
			[][2]string{{`[{"price":100,"qty":2}]`, "200"}, {`[]`, "0"}, {`[{"price":50,"qty":-1},{"price":30,"qty":3}]`, "90"}}},
		{"Lọc khoá học theo từ khoá", demoFilterCoursesDescription, "javascript", demoFilterCoursesStarter, demoFilterCoursesSolution,
			[][2]string{{`["React","Next"] re`, `["React"]`}, {`["React"] ""`, `["React"]`}, {`["Git"] GIT`, `["Git"]`}}},
		{"Gom nhóm đơn hàng theo ngày", scaleGroupByDateDescription, "javascript", scaleGroupByDateStarter, scaleGroupByDateSolution,
			[][2]string{{`[{"date":"2026-11-01T08:00"}]`, `{"2026-11-01":1}`}, {`[]`, `{}`}, {`[{"date":"2026-11-02"},{"date":"2026-11-02"}]`, `{"2026-11-02":2}`}}},
	},
	// Máy chấm chưa chạy Dart: bài chấm thủ công (manualDartNote), test là ví dụ stdin/stdout cho giảng viên đối chiếu.
	"lap-trinh-mobile": {
		{"Định dạng giá tiền VND", "Viết hàm formatVnd(amount) trả về chuỗi có dấu chấm ngăn cách hàng nghìn và hậu tố ₫, ví dụ 1490000 thành 1.490.000 ₫. " +
			"Chương trình đọc một số nguyên amount (0 ≤ amount ≤ 10^12) từ stdin và in kết quả." + manualDartNote, "dart",
			demoFormatVndStarter, demoFormatVndSolution,
			[][2]string{{"1490000", "1.490.000 ₫"}, {"0", "0 ₫"}, {"999", "999 ₫"}}},
		{"Đếm sản phẩm trong giỏ", "Viết hàm cartCount(qty) nhận danh sách số lượng và trả về tổng số sản phẩm, bỏ qua số lượng âm. " +
			"Đầu vào (stdin): một dòng gồm các số nguyên cách nhau bởi dấu cách. Đầu ra: tổng số sản phẩm." + manualDartNote, "dart",
			scaleCartCountStarter, scaleCartCountSolution,
			[][2]string{{"1 2 3", "6"}, {"-3 -1", "0"}, {"2 -1 4", "6"}}},
		{"Kiểm tra email hợp lệ", "Viết hàm isValidEmail(text) trả về true nếu chuỗi có dạng ten@tenmien.duoi (không chứa khoảng trắng, đúng một @). " +
			"Đầu vào (stdin): một dòng là chuỗi cần kiểm tra. Đầu ra: true hoặc false." + manualDartNote, "dart",
			scaleEmailStarter, scaleEmailSolution,
			[][2]string{{"a@b.com", "true"}, {"abc", "false"}, {"a@b", "false"}}},
	},
	"khoa-hoc-du-lieu": {
		{"Tính trung bình và độ lệch chuẩn", "Đầu vào (stdin): một dòng gồm ít nhất 2 số nguyên cách nhau bởi dấu cách. " +
			"Đầu ra: trung bình và độ lệch chuẩn mẫu (chia n - 1), mỗi số in đúng 2 chữ số thập phân theo f\"{x:.2f}\" của Python " +
			"(test không có giá trị nằm đúng giữa hai số làm tròn), cách nhau một dấu cách. " +
			"Chỉ dùng thư viện chuẩn (vd module statistics).", "python",
			"import statistics\n\nnums = list(map(int, input().split()))\n# TODO: in trung bình và độ lệch chuẩn mẫu, 2 chữ số thập phân\n",
			"import statistics\n\nnums = list(map(int, input().split()))\nprint(f\"{statistics.mean(nums):.2f} {statistics.stdev(nums):.2f}\")\n",
			[][2]string{{"1 2 3 4 5", "3.00 1.58"}, {"10 10 10", "10.00 0.00"}, {"2 4", "3.00 1.41"}}},
		{"Điền giá trị thiếu bằng trung vị", "Đầu vào (stdin): một dòng gồm các số nguyên hoặc NA (giá trị thiếu), cách nhau bởi dấu cách, " +
			"có ít nhất một số. Thay mỗi NA bằng trung vị của các số còn lại rồi in lại dãy, cách nhau một dấu cách. Trung vị là số " +
			"nguyên thì in dạng số nguyên, ngược lại in 1 chữ số thập phân (vd 1.5).", "python",
			"values = input().split()\n# TODO: thay NA bằng trung vị của các số còn lại\n",
			scaleFillMedianSolution,
			[][2]string{{"1 NA 3", "1 2 3"}, {"5 5 NA", "5 5 5"}, {"NA 1 2", "1.5 1 2"}}},
		{"Đếm tần suất từ", "Đầu vào (stdin): một dòng văn bản, các từ cách nhau bởi khoảng trắng. Không phân biệt hoa thường " +
			"(đưa về chữ thường). Đầu ra: mỗi từ một dòng dạng `<từ> <số lần>`, sắp theo số lần giảm dần, bằng nhau thì theo từ " +
			"tăng dần.", "python",
			"import sys\n\nwords = sys.stdin.read().lower().split()\n# TODO: đếm và in theo thứ tự đề yêu cầu\n",
			scaleWordCountSolution,
			[][2]string{{"a A b", "a 2\nb 1"}, {"x x x", "x 3"}, {"Học Python học DATA data python", "data 2\nhọc 2\npython 2"}}},
	},
	// Máy chấm chưa chạy Bash: bài chấm thủ công, mọi dữ liệu đến từ stdin nên kết quả không phụ thuộc máy hay ngày chạy.
	"devops-cloud": {
		{"Đếm dòng lỗi trong log", "Viết script đọc nội dung file log từ stdin (vd cat app.log | ./count.sh) và in số dòng có chứa " +
			"chữ ERROR (phân biệt hoa thường)." + manualBashNote, "bash",
			"#!/bin/bash\n# TODO: đếm số dòng chứa ERROR trong stdin\n", "#!/bin/bash\n# grep -c thoát mã 1 khi không có dòng khớp: || true để không bị tính là lỗi runtime\ngrep -c 'ERROR' || true\n",
			[][2]string{{"INFO start\nERROR db timeout\nWARN slow\nERROR disk full\nERROR retry failed", "3"},
				{"INFO ok\nINFO done", "0"}, {"error lower case\nERROR upper\nwarn", "1"}}},
		{"Sao lưu thư mục kèm ngày", "Viết script đọc tên thư mục và ngày YYYY-MM-DD (một dòng, cách nhau bởi dấu cách) từ stdin rồi " +
			"in lệnh nén sẽ chạy: `tar -czf backup-<thư mục>-<ngày>.tar.gz <thư mục>`. Ngày được truyền vào để kết quả không phụ " +
			"thuộc ngày chạy; trên máy thật lấy bằng $(date +%F)." + manualBashNote, "bash",
			"#!/bin/bash\nread -r dir day\n# TODO: in lệnh tar\n",
			"#!/bin/bash\nread -r dir day\nf=\"backup-${dir}-${day}.tar.gz\"\necho \"tar -czf $f $dir\"\n",
			[][2]string{{"data 2026-11-01", "tar -czf backup-data-2026-11-01.tar.gz data"},
				{"logs 2026-12-04", "tar -czf backup-logs-2026-12-04.tar.gz logs"}, {"app 2027-01-31", "tar -czf backup-app-2027-01-31.tar.gz app"}}},
		{"Kiểm tra cổng đang lắng nghe", "Viết script đọc từ stdin: dòng 1 là số cổng P, các dòng sau là kết quả lệnh `ss -ltn`. " +
			"In LISTEN nếu có dòng trạng thái LISTEN mà cột Local Address:Port kết thúc bằng :P, ngược lại in FREE." + manualBashNote, "bash",
			"#!/bin/bash\nread -r port\n# TODO: đọc phần còn lại của stdin (kết quả ss -ltn) và in LISTEN hoặc FREE\n",
			scalePortCheckSolution,
			[][2]string{
				{"80\nState  Recv-Q Send-Q Local Address:Port Peer Address:Port\nLISTEN 0      511    0.0.0.0:80         0.0.0.0:*\nLISTEN 0      128    0.0.0.0:22         0.0.0.0:*", "LISTEN"},
				{"65000\nState  Recv-Q Send-Q Local Address:Port Peer Address:Port\nLISTEN 0      511    0.0.0.0:80         0.0.0.0:*\nLISTEN 0      128    0.0.0.0:22         0.0.0.0:*", "FREE"},
				{"8080\nState Recv-Q Send-Q Local Address:Port Peer Address:Port\nLISTEN 0 511 127.0.0.1:18080 0.0.0.0:*\nLISTEN 0 4096 [::]:8080 [::]:*", "LISTEN"},
			}},
	},
}

// manualBashNote: Bash không nằm trong CodeLanguageID nên bài chấm thủ công.
const manualBashNote = "\n\nBài chấm thủ công: máy chấm tự động chưa hỗ trợ Bash nên nút Chạy thử không dùng được. " +
	"Giảng viên chạy script của bạn với các test mẫu và chấm điểm."

const scaleGroupByDateDescription = "Viết hàm groupByDate(orders) trả về object với khoá là ngày (YYYY-MM-DD) và giá trị là số đơn " +
	"trong ngày đó. Đầu vào (stdin): một dòng là mảng JSON các đơn, mỗi đơn có trường date bắt đầu bằng YYYY-MM-DD. Đầu ra " +
	"(stdout): object JSON viết liền như JSON.stringify, các ngày theo thứ tự xuất hiện lần đầu."

const scaleGroupByDateStarter = `function groupByDate(orders) {
  // TODO
}

const orders = JSON.parse(require('fs').readFileSync(0, 'utf8'));
console.log(JSON.stringify(groupByDate(orders)));
`

const scaleGroupByDateSolution = `function groupByDate(orders) {
  return orders.reduce((acc, o) => {
    const d = o.date.slice(0, 10);
    acc[d] = (acc[d] || 0) + 1;
    return acc;
  }, {});
}

const orders = JSON.parse(require('fs').readFileSync(0, 'utf8'));
console.log(JSON.stringify(groupByDate(orders)));
`

const scaleCartCountStarter = `import 'dart:io';

int cartCount(List<int> qty) {
  // TODO
  return 0;
}

void main() {
  final qty = stdin.readLineSync()!.trim().split(RegExp(r'\s+')).where((s) => s.isNotEmpty).map(int.parse).toList();
  print(cartCount(qty));
}
`

const scaleCartCountSolution = `import 'dart:io';

int cartCount(List<int> qty) {
  return qty.where((q) => q > 0).fold(0, (a, b) => a + b);
}

void main() {
  final qty = stdin.readLineSync()!.trim().split(RegExp(r'\s+')).where((s) => s.isNotEmpty).map(int.parse).toList();
  print(cartCount(qty));
}
`

const scaleEmailStarter = `import 'dart:io';

bool isValidEmail(String text) {
  // TODO
  return false;
}

void main() {
  print(isValidEmail(stdin.readLineSync()!.trim()));
}
`

const scaleEmailSolution = `import 'dart:io';

bool isValidEmail(String text) {
  return RegExp(r'^[^@\s]+@[^@\s]+\.[^@\s]+$').hasMatch(text);
}

void main() {
  print(isValidEmail(stdin.readLineSync()!.trim()));
}
`

const scaleFillMedianSolution = `import statistics

values = input().split()
m = statistics.median([int(v) for v in values if v != "NA"])
fill = str(int(m)) if m == int(m) else f"{m:.1f}"
print(" ".join(fill if v == "NA" else v for v in values))
`

const scaleWordCountSolution = `import sys
from collections import Counter

counts = Counter(sys.stdin.read().lower().split())
for word, n in sorted(counts.items(), key=lambda kv: (-kv[1], kv[0])):
    print(word, n)
`

const scalePortCheckSolution = `#!/bin/bash
read -r port
if awk -v p=":$port" '$1 == "LISTEN" { n = length($4) - length(p) + 1; if (n > 0 && substr($4, n) == p) found = 1 } END { exit !found }'; then
  echo LISTEN
else
  echo FREE
fi
`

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
