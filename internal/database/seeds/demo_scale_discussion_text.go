package seeds

import (
	"strings"
	"unicode"
)

// demo_scale_discussion_text.go — mẫu bài viết diễn đàn, câu hỏi theo bài học và câu trả lời bằng tiếng Việt.
// Chỗ giữ: {t} chủ đề bài học, {c} tên khoá, {p} dự án cuối khoá, {gv} "thầy"/"cô".

type scaleForumTemplate struct{ Cat, Title, Content string }

var scaleForumTemplates = []scaleForumTemplate{
	{"programming", "Khi nào nên dùng {t} trong dự án thực tế?", "Mình đang học khoá \"{c}\" và thấy phần {t} có nhiều cách làm. Mọi người đã áp dụng vào dự án thực tế chưa, có kinh nghiệm gì chia sẻ giúp mình với?"},
	{"programming", "Sai lầm hay gặp khi mới học {t}", "Sau vài tuần học phần {t} trong khoá \"{c}\", mình tổng hợp mấy lỗi hay gặp: đọc lỗi không kỹ, copy ví dụ mà không hiểu, bỏ qua bài tập. Bạn nào có thêm thì bổ sung nhé."},
	{"learning-tips", "Chia sẻ cách mình học khoá \"{c}\" mỗi tối 1 tiếng", "Mình đi làm cả ngày nên chỉ học được buổi tối. Cách mình dùng: xem một bài, tự gõ lại ví dụ, ghi 3 ý chính vào sổ rồi mới sang bài sau. Sau 4 tuần mình đã xong gần hết khoá."},
	{"learning-tips", "Lộ trình tự học trong 6 tháng cho người mới", "Mình mới chuyển ngành và đang xây lộ trình học. Mọi người nghĩ nên học nền tảng trước rồi mới vào dự án hay vừa học vừa làm dự án luôn?"},
	{"project", "Showcase: {p} sau khoá \"{c}\"", "Mình vừa hoàn thành dự án \"{p}\" theo hướng dẫn của khoá và thêm vài tính năng riêng. Mọi người xem và góp ý giúp mình về cấu trúc code nhé."},
	{"project", "Tìm bạn cùng làm dự án \"{p}\"", "Nhóm mình đang tìm thêm một bạn cùng làm \"{p}\" cho đồ án môn học. Họp online tối thứ 3 và thứ 6, ai quan tâm nhắn mình nhé."},
	{"qna", "Hỏi nhanh: tài liệu nào nên đọc thêm cho phần {t}?", "Mình đã xem hết bài giảng về {t} nhưng muốn hiểu sâu hơn. Mọi người có tài liệu hay sách nào gợi ý không ạ?"},
	{"programming", "Review giúp mình cách tổ chức thư mục khi làm {t}", "Mình đang làm bài tập phần {t} và chưa biết nên tổ chức code/thư mục thế nào cho gọn. Mọi người thường chia theo tính năng hay theo loại file? Mình đang theo khoá \"{c}\"."},
	{"programming", "Tổng hợp ghi chú phần {t} (chia sẻ cho ai cần)", "Mình tóm tắt lại những gì học được ở phần {t} của khoá \"{c}\": khái niệm chính, ví dụ hay gặp và các lỗi mình từng mắc. Hy vọng giúp được bạn nào mới học."},
	{"learning-tips", "Làm sao giữ động lực khi học online một mình?", "Mình học khoá \"{c}\" được vài tuần thì bắt đầu lười, hay trì hoãn. Mọi người có mẹo gì để duy trì thói quen học mỗi ngày không?"},
	{"learning-tips", "Nên ghi chú hay xem lại video nhiều lần?", "Mình thấy xem lại video nhiều lần tốn thời gian mà không nhớ lâu. Các bạn đã học xong \"{c}\" thì có phương pháp ghi chú nào hiệu quả không?"},
	{"qna", "Đồ án cuối khoá có cần làm đúng như hướng dẫn không?", "Mình muốn làm khác một chút so với dự án \"{p}\" trong khoá \"{c}\". Có được không ạ, hay nên làm đúng yêu cầu để được chấm điểm?"},
	{"project", "Mình vừa deploy xong \"{p}\", mời mọi người dùng thử", "Sau khoá \"{c}\" mình đã đưa dự án \"{p}\" lên môi trường thật. Có vài chỗ mình vẫn chưa hài lòng, rất mong nhận góp ý từ mọi người."},
	{"design", "Góp ý giúp mình giao diện của dự án \"{p}\"", "Mình đang làm giao diện cho \"{p}\" và còn phân vân về màu sắc và khoảng cách giữa các thành phần. Mọi người xem và nhận xét giúp mình nhé."},
}

var scaleLessonQuestionTemplates = []string{
	"Em chưa hiểu phần {t} trong bài này, em làm theo video nhưng kết quả bị khác. Em nên kiểm tra chỗ nào ạ?",
	"Cho em hỏi {t} khác gì so với cách làm ở bài trước ạ? Khi nào nên chọn cách nào?",
	"Em gặp lỗi khi thực hành phần {t}, đã thử tìm trên mạng nhưng vẫn chưa được. Em gửi mô tả lỗi bên dưới, mong {gv} xem giúp.",
	"Em làm xong bài tập phần {t} nhưng kết quả chưa như kỳ vọng. {gv} có thể gợi ý cách kiểm tra từng bước giúp em được không ạ?",
	"Em xem video hai lần mà vẫn chưa rõ ý chính của phần {t}. {gv} có thể giải thích thêm bằng một ví dụ khác không ạ?",
	"Phần {t} có áp dụng được cho dự án cuối khoá không ạ? Em đang phân vân cách tổ chức.",
}

var scaleInstructorReplies = []string{
	"Câu hỏi hay! Phần {t} dễ nhầm ở bước cấu hình. Em xem lại ví dụ trong bài và thử chạy từng bước, nếu vẫn lỗi thì gửi {gv} thông báo lỗi đầy đủ nhé.",
	"Em làm đúng hướng rồi. Gợi ý thêm: tách phần xử lý ra hàm riêng và viết vài test cho các trường hợp biên, code sẽ dễ bảo trì hơn nhiều.",
	"{t} chỉ nên dùng khi bài toán thực sự cần, nếu không sẽ làm code phức tạp hơn mức cần thiết. Em đối chiếu với ví dụ trong dự án cuối khoá nhé.",
	"Em đọc thêm tài liệu chính thức phần này, sau đó làm lại bài tập cuối chương. Có gì chưa rõ cứ hỏi tiếp trong mục này.",
	"Đây là chỗ nhiều bạn vướng. Em thử in ra giá trị trung gian ở từng bước để thấy dữ liệu thay đổi thế nào, sẽ dễ tìm lỗi hơn.",
	"Cách em làm chạy được, nhưng chưa tối ưu. Em xem lại phần {t} trong bài, có một cách ngắn gọn hơn được giới thiệu ở cuối video.",
	"Tốt lắm, em đã nắm ý chính. Để chắc hơn, em áp dụng thử vào dự án cuối khoá và gửi lên đây {gv} xem giúp.",
	"{gv} đã bổ sung thêm tài liệu cho phần này ở mục bài đọc. Em xem rồi cho {gv} biết còn chỗ nào chưa rõ nhé.",
}

var scaleStudentReplies = []string{
	"Mình cũng gặp đúng vấn đề này, bạn thử xem lại phần {t} trong bài giảng nhé.",
	"Cảm ơn bạn đã chia sẻ, mình sẽ thử áp dụng vào bài tập tuần này.",
	"Mình làm theo hướng dẫn trong khoá và chạy ổn, bạn kiểm tra lại phiên bản công cụ xem.",
	"Bạn có thể đọc thêm tài liệu chính thức, phần này giải thích khá rõ.",
	"Hay quá, cho mình xin repo tham khảo với!",
	"Mình đồng ý, học đều mỗi ngày một ít hiệu quả hơn học dồn cuối tuần.",
	"Mình mới làm xong bài tập này, nếu cần mình gửi lời giải tham khảo nhé.",
	"Phần {t} mình cũng vướng lúc đầu, xem lại bài giảng đoạn giữa là ra.",
	"Chia sẻ hữu ích quá, mình lưu lại để áp dụng cho dự án cuối khoá.",
	"Bạn thử bật log hoặc in giá trị ra từng bước xem lỗi nằm ở đâu.",
	"Mình dùng cách khác nhưng cũng ra kết quả giống vậy, bạn có thể tham khảo thêm.",
	"Cảm ơn bạn, câu trả lời này giải quyết đúng chỗ mình đang bí.",
	"Lớp mình cũng đang thảo luận đúng chủ đề này, hay quá.",
	"Mình đã gặp lỗi tương tự, nguyên nhân là do quên cập nhật phụ thuộc.",
}

func scaleFill(s, topic, course, project, gv string) string {
	return strings.NewReplacer("{t}", scaleTopicInline(topic), "{c}", course, "{p}", project, "{gv}", gv).Replace(s)
}

// scaleProperFirstWords: từ đầu chủ đề là tên riêng/công nghệ, giữ nguyên chữ hoa khi chèn giữa câu.
var scaleProperFirstWords = map[string]bool{"Python": true, "React": true, "Node": true, "Docker": true, "Kubernetes": true, "Figma": true, "Unity": true, "Flutter": true,
	"Swift": true, "Kotlin": true, "SQL": true, "Git": true, "Terraform": true, "Pandas": true, "Power": true, "Tailwind": true, "TypeScript": true, "JavaScript": true,
	"Express": true, "Laravel": true, "Firebase": true, "AWS": true, "Helm": true, "Prometheus": true, "Jest": true, "Transformer": true, "Linux": true, "Dart": true,
	"Expo": true, "Next": true, "Prisma": true, "Lighthouse": true, "HTML": true, "CSS": true, "OWASP": true, "XSS": true, "JSX": true, "Core": true, "Zustand": true,
	"TanStack": true, "Redux": true, "CNN": true, "RNN": true, "SwiftUI": true, "Jetpack": true, "Room": true, "Retrofit": true, "Hello": true, "Pydantic": true,
	"RDS": true, "EC2": true, "S3": true, "IAM": true, "VPC": true, "CloudWatch": true, "DAX": true, "Matplotlib": true, "NumPy": true, "Series": true}

// scaleTopicInline đưa chủ đề về dạng chèn giữa câu: bỏ tiền tố "Bài đọc: ", hạ chữ cái đầu trừ tên riêng/viết tắt/có dấu chấm.
func scaleTopicInline(topic string) string {
	topic = strings.TrimPrefix(topic, "Bài đọc: ")
	first := topic
	if i := strings.IndexByte(topic, ' '); i > 0 {
		first = topic[:i]
	}
	if scaleProperFirstWords[first] || strings.ContainsAny(first, ".+&") || first == strings.ToUpper(first) {
		return topic
	}
	for i, r := range first {
		if i > 0 && unicode.IsUpper(r) {
			return topic
		}
	}
	rs := []rune(topic)
	rs[0] = unicode.ToLower(rs[0])
	return string(rs)
}
