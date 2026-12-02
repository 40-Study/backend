package seeds

import (
	"math/rand"
	"strings"
)

// demo_scale_review_text.go — câu chữ đánh giá khoá học tiếng Việt, ghép từ mở đầu + chi tiết theo chủ đề + lời kết
// để các bình luận khác nhau nhưng vẫn tự nhiên. {t} = chủ đề bài học, {gv} = "thầy"/"cô".

var scaleReviewOpen = map[int][]string{
	5: {"Khoá học rất đáng tiền.", "Nội dung bám sát thực tế công việc.", "Mình học xong là áp dụng được ngay vào dự án.", "Giảng viên giảng dễ hiểu, đi từ cơ bản đến nâng cao rất mạch lạc.",
		"Một trong những khoá học tốt nhất mình từng học online.", "Bài giảng chia nhỏ hợp lý, học mỗi tối một ít vẫn theo kịp."},
	4: {"Nội dung tốt, dễ theo dõi.", "Khoá học khá ổn, ví dụ gần với thực tế.", "Giảng viên nhiệt tình, giải thích rõ ràng.", "Chất lượng video và bài tập tốt so với mức giá."},
	3: {"Khoá học ổn nhưng chưa thật sự nổi bật.", "Nội dung đủ dùng cho người mới, chưa sâu lắm.", "Một số phần hơi lướt, cần xem thêm tài liệu ngoài."},
	2: {"Nội dung chưa sâu như mô tả khoá học.", "Mình kỳ vọng nhiều hơn ở khoá này.", "Học xong vẫn còn nhiều chỗ chưa hiểu."},
	1: {"Khoá học không phù hợp với trình độ của mình.", "Thiếu tài liệu đi kèm và bài tập thực hành.", "Chưa hài lòng với chất lượng bài giảng."},
}

var scaleReviewDetail = map[int][]string{
	5: {"Phần {t} được giải thích rất kỹ, có ví dụ minh hoạ dễ nhớ.", "Bài tập cuối chương giúp mình nhớ lâu, đặc biệt là phần {t}.", "Đặc biệt thích cách {gv} hướng dẫn phần {t} từng bước một.", "Mục hỏi đáp được {gv} trả lời rất nhanh."},
	4: {"Phần {t} hơi nhanh với người mới nhưng xem lại vài lần là hiểu.", "Mong có thêm bài tập nâng cao cho phần {t}.", "Tài liệu đi kèm đầy đủ, chỉ tiếc thiếu vài ví dụ ở phần {t}."},
	3: {"Phần {t} chưa có nhiều ví dụ thực tế.", "Tốc độ giảng không đều, có chỗ nhanh chỗ chậm."},
	2: {"Phần {t} khá sơ sài, không đủ để tự làm bài tập.", "Video có đoạn âm thanh nhỏ, khó nghe."},
	1: {"Phần {t} giảng quá nhanh, mình không theo kịp.", "Ví dụ đã cũ so với phiên bản công cụ hiện tại."},
}

var scaleReviewClose = map[int][]string{
	5: {"Cảm ơn {gv} và đội ngũ 40Study!", "Sẽ học tiếp các khoá khác của {gv}.", "Recommend cho các bạn mới bắt đầu.", "Rất đáng để đầu tư thời gian.", ""},
	4: {"Sẽ giới thiệu cho bạn bè cùng lớp.", "Nhìn chung hài lòng.", "", ""},
	3: {"Mong khoá học được cập nhật thêm.", "", ""},
	2: {"Hy vọng phiên bản sau cải thiện hơn.", "", ""},
	1: {"Mong nhận được phản hồi từ ban quản trị.", "", ""},
}

// scaleReviewComment ghép một bình luận theo số sao; chủ đề lấy từ bài học của khoá, "thầy/cô" theo giới tính giảng viên.
func scaleReviewComment(r *rand.Rand, stars int, topic string, female bool) string {
	title := "thầy"
	if female {
		title = "cô"
	}
	topic = scaleTopicInline(topic)
	parts := []string{scalePick(r, scaleReviewOpen[stars]), scalePick(r, scaleReviewDetail[stars]), scalePick(r, scaleReviewClose[stars])}
	fill := strings.NewReplacer("{t}", topic, "{gv}", title)
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, fill.Replace(p))
		}
	}
	return strings.Join(out, " ")
}
