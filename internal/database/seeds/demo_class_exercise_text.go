package seeds

// demo_class_exercise_text.go — đề, code mẫu và lời giải tham khảo của các bài tập lớp demo. Bài chấm tự động đọc stdin và in
// ra stdout đúng định dạng trong đề (máy chấm Judge0: Node.js 12, Python 3.8, không cài pandas). Lời giải tham khảo phải qua
// mọi test của bài; nó cũng là code của bài nộp demo.

// manualDartNote: bài Dart không chạy được trên máy chấm (CodeLanguageID không có dart), giảng viên chấm thủ công.
const manualDartNote = "\n\nBài chấm thủ công: máy chấm tự động chưa hỗ trợ Dart nên nút Chạy thử không dùng được. " +
	"Giảng viên chạy bài của bạn và chấm điểm, nhận xét trực tiếp."

// --- Lớp ReactJS (javascript) ---

// demoCartTotal* và demoFilterCourses* dùng chung cho lớp demo và ngân hàng bài của seed quy mô lớn.
const demoCartTotalDescription = "Viết hàm cartTotal(items) nhận mảng {price, qty} và trả về tổng tiền. Bỏ qua sản phẩm có " +
	"qty <= 0.\n\nĐầu vào (stdin): một dòng là mảng JSON các sản phẩm, vd [{\"price\":100,\"qty\":2}]. Đầu ra (stdout): tổng " +
	"tiền (số nguyên)."

const demoCartTotalStarter = `function cartTotal(items) {
  // TODO
}

const items = JSON.parse(require('fs').readFileSync(0, 'utf8'));
console.log(cartTotal(items));
`

const demoCartTotalSolution = `function cartTotal(items) {
  return items.filter((i) => i.qty > 0).reduce((sum, i) => sum + i.price * i.qty, 0);
}

const items = JSON.parse(require('fs').readFileSync(0, 'utf8'));
console.log(cartTotal(items));
`

const demoFilterCoursesDescription = "Viết hàm filterCourses(courses, keyword) trả về các khoá có tên chứa keyword (không phân " +
	"biệt hoa thường). Keyword rỗng trả về toàn bộ danh sách.\n\nĐầu vào (stdin): một dòng gồm mảng JSON tên các khoá học, một " +
	"dấu cách, rồi keyword (không chứa dấu cách; \"\" nghĩa là keyword rỗng), vd [\"React\",\"Next\"] re. Đầu ra (stdout): mảng " +
	"JSON tên các khoá phù hợp, giữ thứ tự ban đầu, viết liền như JSON.stringify."

const demoFilterCoursesStarter = `function filterCourses(courses, keyword) {
  // TODO
}

const line = require('fs').readFileSync(0, 'utf8').trim();
const sp = line.lastIndexOf(' ');
const courses = JSON.parse(line.slice(0, sp));
const raw = line.slice(sp + 1);
console.log(JSON.stringify(filterCourses(courses, raw === '""' ? '' : raw)));
`

const demoFilterCoursesSolution = `function filterCourses(courses, keyword) {
  const k = keyword.trim().toLowerCase();
  return k ? courses.filter((c) => c.toLowerCase().includes(k)) : courses;
}

const line = require('fs').readFileSync(0, 'utf8').trim();
const sp = line.lastIndexOf(' ');
const courses = JSON.parse(line.slice(0, sp));
const raw = line.slice(sp + 1);
console.log(JSON.stringify(filterCourses(courses, raw === '""' ? '' : raw)));
`

const demoDebounceDescription = "Mô phỏng hook useDebounce(value, delay): ô tìm kiếm khoá học chỉ gửi từ khoá khi người dùng " +
	"ngừng gõ đủ delay ms.\n\n" +
	"Đầu vào (stdin): dòng 1 gồm N và D (1 ≤ N ≤ 1000, 0 ≤ D ≤ 10^6). N dòng tiếp theo có dạng `<t> <giá trị>`: thời điểm gõ t " +
	"(ms, không giảm) và giá trị mới của ô nhập (không rỗng, có thể chứa dấu cách).\n\n" +
	"Một giá trị được \"chốt\" khi không còn lần gõ nào sau nó, hoặc lần gõ kế tiếp xảy ra sau ít nhất D ms (t_kế - t ≥ D). " +
	"Giá trị chốt trùng với giá trị chốt ngay trước đó thì bỏ qua (React không render lại khi state không đổi).\n\n" +
	"Đầu ra (stdout): các giá trị được chốt theo thứ tự, mỗi giá trị một dòng.\n\n" +
	"Ví dụ: D = 300, gõ r (0 ms), re (100 ms), react (200 ms) thì chỉ chốt react."

const demoDebounceStarter = `const lines = require('fs').readFileSync(0, 'utf8').split('\n').map((l) => l.replace(/\r$/, ''));
const [n, d] = lines[0].trim().split(/\s+/).map(Number);
// TODO: đọc n dòng "<t> <giá trị>" và in các giá trị được chốt, mỗi giá trị một dòng
`

const demoDebounceSolution = `const lines = require('fs').readFileSync(0, 'utf8').split('\n').map((l) => l.replace(/\r$/, ''));
const [n, d] = lines[0].trim().split(/\s+/).map(Number);
const events = [];
for (let i = 1; i <= n; i++) {
  const sp = lines[i].indexOf(' ');
  events.push({ t: Number(lines[i].slice(0, sp)), value: lines[i].slice(sp + 1) });
}
const out = [];
let last = null;
events.forEach((e, i) => {
  const next = events[i + 1];
  if (next && next.t - e.t < d) return; // gõ tiếp trước khi hết delay: clearTimeout
  if (e.value !== last) out.push(e.value);
  last = e.value;
});
console.log(out.join('\n'));
`

const demoCoursesPageDescription = "Dự án: xây trang /courses bằng Next.js App Router, lấy danh sách khoá học từ API, có ô tìm " +
	"kiếm dùng useDebounce và phân trang. Giao diện được giảng viên nhận xét trong buổi live; phần chấm tự động kiểm tra logic " +
	"tìm kiếm + phân trang của trang dưới dạng chương trình đọc stdin.\n\n" +
	"Đầu vào (stdin): dòng 1 gồm P và S: trang cần xem (P ≥ 1) và số khoá mỗi trang (S ≥ 1). Dòng 2 là từ khoá tìm kiếm " +
	"(dòng trống nghĩa là không lọc). Dòng 3 là N (0 ≤ N ≤ 1000), N dòng tiếp theo là tên các khoá học.\n\n" +
	"Giữ các khoá có tên chứa từ khoá (bỏ khoảng trắng hai đầu từ khoá, không phân biệt hoa thường), đúng thứ tự ban đầu. " +
	"Gọi M là số khoá còn lại, tổng số trang T = ceil(M / S), tối thiểu là 1.\n\n" +
	"Đầu ra (stdout): dòng đầu `Trang P/T`, sau đó tên các khoá thuộc trang P, mỗi tên một dòng. Nếu trang P không có khoá " +
	"nào thì in `Không có khoá học` thay cho danh sách."

const demoCoursesPageStarter = `const lines = require('fs').readFileSync(0, 'utf8').split('\n').map((l) => l.replace(/\r$/, ''));
const [page, size] = lines[0].trim().split(/\s+/).map(Number);
const keyword = (lines[1] || '').trim();
const n = Number(lines[2]);
const courses = lines.slice(3, 3 + n);
// TODO: lọc theo keyword, phân trang và in "Trang P/T" kèm danh sách
`

const demoCoursesPageSolution = `const lines = require('fs').readFileSync(0, 'utf8').split('\n').map((l) => l.replace(/\r$/, ''));
const [page, size] = lines[0].trim().split(/\s+/).map(Number);
const keyword = (lines[1] || '').trim().toLowerCase();
const n = Number(lines[2]);
const courses = lines.slice(3, 3 + n);
const matched = keyword ? courses.filter((c) => c.toLowerCase().includes(keyword)) : courses;
const totalPages = Math.max(1, Math.ceil(matched.length / size));
const items = matched.slice((page - 1) * size, page * size);
console.log('Trang ' + page + '/' + totalPages);
console.log(items.length ? items.join('\n') : 'Không có khoá học');
`

const demoSignupDescription = "Làm form đăng ký học thử với React Hook Form: kiểm tra email, số điện thoại Việt Nam và hiển " +
	"thị lỗi ngay dưới ô nhập. Phần chấm tự động kiểm tra hàm kiểm tra dữ liệu của form.\n\n" +
	"Đầu vào (stdin): dòng 1 là N, N dòng tiếp theo có dạng `email=<giá trị>` hoặc `phone=<giá trị>`.\n\n" +
	"Quy tắc: email hợp lệ có dạng `<tên>@<tên miền>`, không chứa khoảng trắng, chỉ một ký tự @, tên không rỗng, tên miền gồm " +
	"ít nhất hai phần không rỗng ngăn cách bởi dấu chấm (vd 40study.vn). Số điện thoại hợp lệ gồm 10 chữ số bắt đầu bằng " +
	"03, 05, 07, 08 hoặc 09; được viết +84 thay cho số 0 đầu.\n\n" +
	"Đầu ra (stdout): mỗi dòng đầu vào in một dòng: `OK` nếu hợp lệ, ngược lại `Email không hợp lệ` hoặc " +
	"`Số điện thoại không hợp lệ`."

const demoSignupStarter = `const lines = require('fs').readFileSync(0, 'utf8').split('\n').map((l) => l.replace(/\r$/, ''));
const n = Number(lines[0]);
for (let i = 1; i <= n; i++) {
  const eq = lines[i].indexOf('=');
  const field = lines[i].slice(0, eq);
  const value = lines[i].slice(eq + 1);
  // TODO: in OK hoặc thông báo lỗi của field
}
`

const demoSignupSolution = `const lines = require('fs').readFileSync(0, 'utf8').split('\n').map((l) => l.replace(/\r$/, ''));
const n = Number(lines[0]);
const EMAIL = /^[^@\s]+@[^@\s.]+(\.[^@\s.]+)+$/;
const PHONE = /^(0|\+84)[35789]\d{8}$/;
const out = [];
for (let i = 1; i <= n; i++) {
  const eq = lines[i].indexOf('=');
  const field = lines[i].slice(0, eq);
  const value = lines[i].slice(eq + 1);
  if (field === 'email') out.push(EMAIL.test(value) ? 'OK' : 'Email không hợp lệ');
  else out.push(PHONE.test(value) ? 'OK' : 'Số điện thoại không hợp lệ');
}
console.log(out.join('\n'));
`

// --- Lớp Flutter (dart, chấm thủ công) ---

const demoFormatVndDescription = "Viết hàm formatVnd(int amount) trả về chuỗi có dấu chấm phân cách hàng nghìn và hậu tố ' ₫', ví dụ 1500000 -> '1.500.000 ₫'. " +
	"Chương trình đọc một số nguyên amount (0 ≤ amount ≤ 10^12) từ stdin và in kết quả của formatVnd." + manualDartNote

const demoCourseListScreenDescription = "Dựng màn hình ListView hiển thị khoá học (ảnh, tên, giá) từ dữ liệu JSON mẫu, bấm vào mở trang chi tiết.\n\n" +
	"Tiêu chí chấm: JSON mẫu 3 khoá hiển thị đủ 3 dòng, mỗi dòng có ảnh, tên và giá định dạng VNĐ; danh sách rỗng hiển thị " +
	"trạng thái trống thay vì màn hình trắng; bấm vào một khoá mở trang chi tiết đúng khoá đó." + manualDartNote

const demoCartProviderDescription = "Thêm tính năng giỏ hàng: thêm/xoá khoá học, hiển thị tổng tiền trên AppBar, dùng ChangeNotifierProvider.\n\n" +
	"Tiêu chí chấm: thêm 1 khoá thì AppBar báo 1 khoá; thêm rồi xoá cùng khoá thì giỏ trống; thêm 2 khoá thì tổng tiền " +
	"bằng tổng giá 2 khoá; giao diện cập nhật ngay nhờ notifyListeners." + manualDartNote

const demoFormatVndStarter = `import 'dart:io';

String formatVnd(int amount) {
  // TODO
  return '';
}

void main() {
  final amount = int.parse(stdin.readLineSync()!.trim());
  print(formatVnd(amount));
}
`

const demoFormatVndSolution = `import 'dart:io';

String formatVnd(int amount) {
  final s = amount.toString().replaceAllMapped(RegExp(r'\B(?=(\d{3})+(?!\d))'), (m) => '.');
  return '$s ₫';
}

void main() {
  final amount = int.parse(stdin.readLineSync()!.trim());
  print(formatVnd(amount));
}
`

// --- Lớp Python Data (python, chỉ thư viện chuẩn) ---

const demoClassAvgDescription = "Tính điểm trung bình mỗi lớp, bỏ qua điểm thiếu (NaN).\n\n" +
	"Đầu vào (stdin): mỗi dòng có dạng `<lớp>: <điểm>, <điểm>, ...`; điểm là số thực hoặc NaN.\n\n" +
	"Đầu ra (stdout): mỗi lớp còn ít nhất một điểm in một dòng `<lớp> <trung bình>`, trung bình in đúng 2 chữ số thập phân " +
	"theo định dạng f\"{x:.2f}\" của Python (test không có giá trị nằm đúng giữa hai số làm tròn), các lớp sắp theo tên tăng dần (giống groupby của pandas). Lớp chỉ có NaN thì bỏ qua; không còn lớp nào thì in " +
	"`EMPTY`.\n\nChỉ dùng thư viện chuẩn của Python (máy chấm không cài pandas)."

const demoClassAvgStarter = `import sys

for line in sys.stdin.read().splitlines():
    if not line.strip():
        continue
    lop, diem = line.split(":", 1)
    # TODO: bỏ NaN, cộng dồn điểm theo lớp
# TODO: in "<lớp> <trung bình>" theo tên lớp tăng dần (hoặc EMPTY)
`

const demoClassAvgSolution = `import sys

scores = {}
for line in sys.stdin.read().splitlines():
    if not line.strip():
        continue
    lop, diem = line.split(":", 1)
    values = [float(x) for x in diem.split(",") if x.strip() and x.strip().lower() != "nan"]
    scores.setdefault(lop.strip(), []).extend(values)
classes = sorted(lop for lop, v in scores.items() if v)
if not classes:
    print("EMPTY")
for lop in classes:
    print(f"{lop} {sum(scores[lop]) / len(scores[lop]):.2f}")
`

const demoTop5Description = "Dữ liệu doanh thu (nội dung file doanh_thu.csv) được đưa vào stdin. Dòng đầu là tiêu đề " +
	"`thang,san_pham,doanh_thu`; mỗi dòng sau là một giao dịch gồm tháng (1-12), tên sản phẩm (không chứa dấu phẩy) và doanh " +
	"thu (số nguyên, đồng).\n\n" +
	"Tìm tối đa 5 sản phẩm có tổng doanh thu cao nhất trong quý 3 (tháng 7, 8, 9). Sắp xếp theo tổng doanh thu giảm dần; bằng " +
	"nhau thì theo tên sản phẩm tăng dần (thứ tự so sánh chuỗi mặc định của Python).\n\n" +
	"Đầu ra (stdout): mỗi sản phẩm một dòng dạng `san_pham,tong_doanh_thu`. Không có giao dịch nào trong quý 3 thì in `EMPTY`.\n\n" +
	"Chỉ dùng thư viện chuẩn (ví dụ module csv): máy chấm không cài pandas. Phần vẽ biểu đồ cột ngang làm thêm trên máy của " +
	"bạn, không chấm tự động."

const demoTop5Starter = `import sys
import csv

rows = list(csv.reader(sys.stdin.read().splitlines()))
header, data = rows[0], rows[1:]
# TODO: cộng doanh thu quý 3 theo sản phẩm, in tối đa 5 dòng "san_pham,tong_doanh_thu" (hoặc EMPTY)
`

const demoTop5Solution = `import sys
import csv

totals = {}
rows = csv.reader(sys.stdin.read().splitlines())
next(rows, None)
for row in rows:
    if len(row) < 3:
        continue
    thang, san_pham, doanh_thu = int(row[0]), row[1].strip(), int(row[2])
    if 7 <= thang <= 9:
        totals[san_pham] = totals.get(san_pham, 0) + doanh_thu
top = sorted(totals.items(), key=lambda kv: (-kv[1], kv[0]))[:5]
if not top:
    print("EMPTY")
for name, total in top:
    print(f"{name},{total}")
`

const demoMonthlyReportDescription = "Dự án: báo cáo doanh thu 12 tháng. Phần chấm tự động là bước làm sạch và tổng hợp dữ " +
	"liệu; biểu đồ và nhận xét trình bày trong buổi live, không chấm tự động.\n\n" +
	"Đầu vào (stdin): dòng đầu là tiêu đề `thang,khu_vuc,doanh_thu`, mỗi dòng sau là một giao dịch gồm tháng (1-12), khu vực " +
	"(không chứa dấu phẩy) và doanh thu (số nguyên). Làm sạch trước khi tổng hợp: bỏ khoảng trắng hai đầu mỗi ô, bỏ dòng có " +
	"doanh_thu để trống, bỏ dòng trùng hoàn toàn với một dòng hợp lệ đã gặp trước đó.\n\n" +
	"Đầu ra (stdout): 12 dòng `thang,tong` cho tháng 1 đến 12 (tháng không có giao dịch in 0); tiếp theo mỗi khu vực một dòng " +
	"`khu_vuc,tong`, sắp xếp theo tên khu vực tăng dần; dòng cuối `cao_nhat,<tháng có tổng lớn nhất>` (bằng nhau lấy tháng " +
	"nhỏ hơn).\n\nChỉ dùng thư viện chuẩn của Python (máy chấm không cài pandas)."

const demoMonthlyReportStarter = `import sys
import csv

rows = list(csv.reader(sys.stdin.read().splitlines()))
# TODO: làm sạch dữ liệu, tổng hợp theo tháng và khu vực, in báo cáo
`

const demoMonthlyReportSolution = `import sys
import csv

seen = set()
by_month = [0] * 13
by_region = {}
rows = csv.reader(sys.stdin.read().splitlines())
next(rows, None)
for row in rows:
    row = tuple(c.strip() for c in row)
    if len(row) < 3 or row[2] == "" or row in seen:
        continue
    seen.add(row)
    thang, khu_vuc, doanh_thu = int(row[0]), row[1], int(row[2])
    by_month[thang] += doanh_thu
    by_region[khu_vuc] = by_region.get(khu_vuc, 0) + doanh_thu
for m in range(1, 13):
    print(f"{m},{by_month[m]}")
for name in sorted(by_region):
    print(f"{name},{by_region[name]}")
best = max(range(1, 13), key=lambda m: (by_month[m], -m))
print(f"cao_nhat,{best}")
`
