package service

import (
	"context"
	"math"
	"time"

	"github.com/google/uuid"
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
	// tiên của bài, hoặc bản ghi cũ chưa có mốc) VÀ cũng không có phiên học nào làm mốc bắt đầu
	// phát. Đủ cho nhịp heartbeat đầu (10 giây thực × 2x = 20 giây) cộng dư địa; không cấp theo
	// created_at vì bản ghi có thể được tạo từ lâu. Đồng thời là sàn khi đã có mốc phiên học.
	initialProgressCreditSeconds = 30.0
	// minProgressCreditCapSeconds: sàn của trần ngân sách tích luỹ (30 phút video), để một tài
	// khoản để yên hàng giờ rồi mới gửi không đổi được thành một lần chốt cả bài dài. Trần thật
	// là ProgressCreditCap(duration): bài dài hơn thì trần theo độ dài bài, để client chỉ gửi
	// một lần ở cuối (mobile) vẫn chốt được.
	minProgressCreditCapSeconds = 1800.0
	// progressCreditCapDurationFactor: trần = max(sàn, độ dài video × hệ số) — nới 10% như
	// progressCreditClockSlack.
	progressCreditCapDurationFactor = 1.1
	// playbackStartWindow: chỉ coi phiên học mở trong khoảng này trước lúc ghi là mốc bắt đầu
	// phát của lần ghi đầu tiên; phiên cũ hơn không còn phản ánh lần xem đang diễn ra.
	playbackStartWindow = 24 * time.Hour
)

// PlaybackStartSource cho biết người học BẮT ĐẦU xem bài từ lúc nào theo giờ server: lúc tạo
// phiên học (POST /learning-sessions) sớm nhất của (user, lesson) trong [since, until]. Cả web
// (mở bài có video) lẫn mobile (lần phát đầu) đều tạo phiên trước khi gửi tiến độ. nil = không có.
type PlaybackStartSource interface {
	EarliestSessionStart(ctx context.Context, userID, lessonID uuid.UUID, since, until time.Time) (*time.Time, error)
}

// ProgressCreditCap: trần ngân sách (giây video) của một bài dài durationSeconds.
func ProgressCreditCap(durationSeconds int) float64 {
	return math.Max(minProgressCreditCapSeconds, float64(durationSeconds)*progressCreditCapDurationFactor)
}

// AccrueProgressCredit trả ngân sách (giây video) còn lại tại thời điểm now.
//
//   - Đã có mốc ghi (creditedAt): ngân sách lưu lúc creditedAt cộng elapsed × 2.2, chặn ở trần.
//   - Chưa có mốc ghi nhưng có mốc bắt đầu phát (playbackStart, lúc mở phiên học): elapsed tính
//     từ đó × 2.2 (tối thiểu khoản ban đầu), chặn ở trần. Client một-phát (mobile) gửi cả danh
//     sách ở 90% và cuối video nên cần phần ngân sách tương ứng thời gian đã thực sự xem.
//   - Không có gì: chỉ khoản ban đầu.
//
// Đồng hồ lùi (now < mốc, lệch giờ giữa các instance) tính là elapsed = 0.
func AccrueProgressCredit(balance float64, creditedAt, playbackStart *time.Time, now time.Time, durationSeconds int) float64 {
	limit := ProgressCreditCap(durationSeconds)
	if creditedAt == nil {
		if playbackStart == nil {
			return initialProgressCreditSeconds
		}
		return math.Max(initialProgressCreditSeconds, math.Min(limit, elapsedSeconds(*playbackStart, now)*progressCreditPerWallSecond))
	}
	if balance < 0 || math.IsNaN(balance) {
		balance = 0
	}
	return math.Min(limit, balance+elapsedSeconds(*creditedAt, now)*progressCreditPerWallSecond)
}

func elapsedSeconds(from, now time.Time) float64 {
	if e := now.Sub(from).Seconds(); e > 0 {
		return e
	}
	return 0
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
