package service

import (
	"math"
	"time"

	"study.com/v1/internal/model"
)

// Giới hạn tín dụng xem video theo thời gian thực của server.
//
// played_ranges do client tự khai, nên một request tay {"played_ranges":[[0,D]]} sẽ chốt 100%
// mà không cần xem. Server không thấy video được phát, nhưng thấy được THỜI GIAN THỰC trôi qua:
// không ai xem được nhiều giây video hơn (thời gian thực × tốc độ phát tối đa). Phần này biến
// thời gian thực thành một "ngân sách giây" mà mỗi lần ghi tiến độ chỉ được tiêu cho các giây
// MỚI (chưa có trong played_ranges đã lưu).
//
// Dùng ngân sách tích luỹ (token bucket) thay vì "thời gian kể từ lần gửi trước × 2": hai tab của
// cùng một người học gửi gần như đồng thời thì tab thứ hai có elapsed ≈ 0 và bị cắt oan, trong
// khi ngân sách tích luỹ vẫn chặn tổng tín dụng theo đồng hồ thật. Gửi dồn sau khi mất mạng thì
// elapsed dài tự nhiên bù lại.
const (
	// maxPlaybackRate: tốc độ phát tối đa của trình phát web (PLAYBACK_RATES, tối đa 2x).
	maxPlaybackRate = 2.0
	// progressCreditClockSlack: nới 10% cho sai số đồng hồ giữa client/server và độ trễ mạng,
	// để một người xem 2x liên tục không bao giờ chạm trần.
	progressCreditClockSlack = 1.1
	// progressCreditPerWallSecond: số giây video được tín dụng cho mỗi giây thời gian thực.
	progressCreditPerWallSecond = maxPlaybackRate * progressCreditClockSlack
	// initialProgressCreditSeconds: ngân sách ban đầu khi server chưa có mốc nào (lần ghi đầu
	// tiên của bài, hoặc bản ghi cũ chưa có mốc). Server không biết người học bắt đầu phát từ
	// lúc nào nên chỉ cấp một khoản đủ cho nhịp heartbeat đầu (10 giây thực × 2x = 20 giây) cộng
	// dư địa; không cấp theo created_at vì bản ghi có thể được tạo từ lâu.
	initialProgressCreditSeconds = 30.0
	// maxProgressCreditSeconds: trần ngân sách tích luỹ (30 phút video), để một tài khoản để
	// yên hàng giờ rồi mới gửi không đổi được thành một lần chốt cả bài dài.
	maxProgressCreditSeconds = 1800.0
)

// AccrueProgressCredit trả ngân sách (giây video) còn lại tại thời điểm now, từ ngân sách lưu
// lúc creditedAt. creditedAt == nil nghĩa là server chưa có mốc nào cho bài này nên chỉ cấp
// khoản ban đầu. Đồng hồ lùi (now < creditedAt, lệch giờ giữa các instance) tính là elapsed = 0.
func AccrueProgressCredit(balance float64, creditedAt *time.Time, now time.Time) float64 {
	if creditedAt == nil {
		return initialProgressCreditSeconds
	}
	if balance < 0 || math.IsNaN(balance) {
		balance = 0
	}
	elapsed := now.Sub(*creditedAt).Seconds()
	if elapsed < 0 {
		elapsed = 0
	}
	return math.Min(maxProgressCreditSeconds, balance+elapsed*progressCreditPerWallSecond)
}

// CreditNewPlayedRanges hợp nhất incoming vào stored nhưng chỉ nhận tối đa `budget` giây MỚI.
//
// Giây mới là phần của incoming chưa nằm trong stored (xem lại đoạn đã tính không tốn ngân
// sách). Phần vượt ngân sách bị cắt từ cuối theo thứ tự thời gian của video: giữ các đoạn đầu,
// cắt đuôi đoạn cuối được nhận; stored luôn được giữ nguyên.
//
// Trả về: khoảng sau merge, tổng giây sau merge, số giây mới đã được tính (đã tiêu ngân sách).
func CreditNewPlayedRanges(stored model.PlayedRanges, incoming []model.PlayedRange, durationSeconds int, budget float64) (model.PlayedRanges, int, int) {
	storedMerged, _ := MergePlayedRanges(stored, nil, durationSeconds)
	incomingMerged, _ := MergePlayedRanges(nil, incoming, durationSeconds)

	remaining := 0
	if budget > 0 {
		remaining = int(math.Floor(budget))
	}
	credited := 0
	accepted := make([]model.PlayedRange, 0, len(incomingMerged))
	for _, piece := range subtractPlayedRanges(incomingMerged, storedMerged) {
		if remaining <= 0 {
			break
		}
		length := int(piece.End - piece.Start)
		if length > remaining {
			piece.End = piece.Start + float64(remaining)
			length = remaining
		}
		accepted = append(accepted, piece)
		remaining -= length
		credited += length
	}

	merged, total := MergePlayedRanges(storedMerged, accepted, durationSeconds)
	return merged, total, credited
}

// subtractPlayedRanges trả các đoạn của `from` chưa được `covered` phủ. Cả hai đã merge và sắp
// xếp (đầu ra của MergePlayedRanges).
func subtractPlayedRanges(from, covered model.PlayedRanges) model.PlayedRanges {
	out := make(model.PlayedRanges, 0, len(from))
	for _, r := range from {
		cursor := r.Start
		for _, c := range covered {
			if c.End <= cursor {
				continue
			}
			if c.Start >= r.End {
				break
			}
			if c.Start > cursor {
				out = append(out, model.PlayedRange{Start: cursor, End: c.Start})
			}
			cursor = c.End
			if cursor >= r.End {
				break
			}
		}
		if cursor < r.End {
			out = append(out, model.PlayedRange{Start: cursor, End: r.End})
		}
	}
	return out
}
