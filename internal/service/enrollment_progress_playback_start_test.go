package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

// Mốc bắt đầu phát (phiên học) cho lần ghi played_ranges đầu tiên: client một-phát (mobile chỉ gửi
// ranges ở 90% và cuối video) phải chốt được bài sau khi xem thật, còn request tay không có phiên
// thật vẫn không chốt được. Mobile tạo phiên bằng POST /api/learning-sessions ở lần phát đầu
// (LearningSessionTracker.start), web tạo khi mở bài có video (useEngagementTracker.startSession).

// fakePlaybackStarts mô phỏng learning_sessions: chỉ giữ giờ tạo phiên của một (user, lesson).
type fakePlaybackStarts struct {
	created []time.Time
	err     error
	calls   int
}

func (f *fakePlaybackStarts) EarliestSessionStart(_ context.Context, _, _ uuid.UUID, since, until time.Time) (*time.Time, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	var best *time.Time
	for i := range f.created {
		c := f.created[i]
		if c.Before(since) || c.After(until) {
			continue
		}
		if best == nil || c.Before(*best) {
			best = &c
		}
	}
	return best, nil
}

// startSession: người học bấm phát, client tạo phiên ngay tại đồng hồ server hiện tại.
func (h *wallClockHarness) startSession(src *fakePlaybackStarts) {
	src.created = append(src.created, h.now)
}

func newPlaybackStartHarness(t *testing.T, videoSeconds int) (*wallClockHarness, *fakePlaybackStarts) {
	t.Helper()
	h := newWallClockHarnessWithDuration(t, videoSeconds)
	src := &fakePlaybackStarts{}
	h.svc.SetPlaybackStartSource(src)
	return h, src
}

// Mobile: phát 18 phút ở 1x, gửi MỘT lần ở 90%, rồi gửi lại ở cuối video.
func TestPlaybackStart_MobileMotLanO90PhanTramChotBai(t *testing.T) {
	h, src := newPlaybackStartHarness(t, 1200)
	h.startSession(src)

	h.advance(1080 * time.Second)
	res := h.send(r(0, 1080))
	if res.Status != "completed" || h.watched() != 1080 {
		t.Fatalf("gửi một lần ở 90%% sau 18 phút xem thật: status=%q watched=%d, muốn completed/1080", res.Status, h.watched())
	}

	h.advance(120 * time.Second)
	res = h.send(r(0, 1200))
	if h.watched() != 1200 || res.Status != "completed" {
		t.Fatalf("gửi ở cuối video: status=%q watched=%d, muốn 1200", res.Status, h.watched())
	}
}

// Mobile, video 60 phút: một lần gửi ở cuối video phải vừa trần (trần theo độ dài video, không còn 1800).
func TestPlaybackStart_MobileVideo60PhutGuiMotLanCuoiVideo(t *testing.T) {
	h, src := newPlaybackStartHarness(t, 3600)
	h.startSession(src)

	h.advance(62 * time.Minute)
	res := h.send(r(0, 3600))
	if res.Status != "completed" || h.watched() != 3600 {
		t.Fatalf("video 60 phút gửi một lần ở cuối: status=%q watched=%d, muốn completed/3600", res.Status, h.watched())
	}
}

// Mobile xem 2x video 60 phút: 30 phút thực = 60 phút video, vẫn nằm trong 2.2 giây video mỗi giây thực.
func TestPlaybackStart_MobileXem2xMotLanCuoiVideo(t *testing.T) {
	h, src := newPlaybackStartHarness(t, 3600)
	h.startSession(src)

	h.advance(30 * time.Minute)
	res := h.send(r(0, 3600))
	if res.Status != "completed" || h.watched() != 3600 {
		t.Fatalf("2x gửi một lần: status=%q watched=%d, muốn completed/3600", res.Status, h.watched())
	}
}

// Web: heartbeat đầu tiên lỗi, lần gửi lại mang 60 giây video (2x trong 30 giây thực) — không được mất phần vượt 30 giây.
func TestPlaybackStart_WebHeartbeatDauLoiGuiDonKhongMatTienDo(t *testing.T) {
	h, src := newPlaybackStartHarness(t, 1200)
	h.startSession(src)

	h.advance(30 * time.Second)
	h.send(r(0, 60))
	if got := h.watched(); got != 60 {
		t.Fatalf("gửi lại sau heartbeat lỗi: watched=%d, muốn 60", got)
	}
	// Nhịp kế vẫn tiếp tục bình thường.
	h.advance(10 * time.Second)
	h.send(r(60, 80))
	if got := h.watched(); got != 80 {
		t.Fatalf("nhịp kế: watched=%d, muốn 80", got)
	}
}

// Web offline lâu: backlog 40 phút video (xem 2x trong 20 phút thực) trên video 60 phút vượt 1800 nhưng vẫn nằm trong thời gian thực.
func TestPlaybackStart_BacklogDaiHon1800GiayVanDuocNhan(t *testing.T) {
	h, src := newPlaybackStartHarness(t, 3600)
	h.startSession(src)

	h.advance(20 * time.Minute)
	h.send(r(0, 2400))
	if got := h.watched(); got != 2400 {
		t.Fatalf("backlog 2400s sau 20 phút thực: watched=%d, muốn 2400", got)
	}
}

// Không có phiên nào: request tay chỉ được khoản ban đầu, như trước.
func TestPlaybackStart_RequestTayKhongCoPhienKhongChotBai(t *testing.T) {
	h, _ := newPlaybackStartHarness(t, 1200)

	h.advance(time.Hour) // chờ bao lâu cũng không có mốc bắt đầu
	res := h.send(r(0, 1200))
	if res.Status == "completed" || res.NextLessonUnlocked || h.watched() > int(initialProgressCreditSeconds) {
		t.Fatalf("không có phiên: status=%q watched=%d, tối đa %v", res.Status, h.watched(), initialProgressCreditSeconds)
	}
}

// Tạo phiên rồi gửi tay ngay: bị chặn theo thời gian kể từ lúc mở phiên × 2.2 (tối thiểu khoản ban đầu).
func TestPlaybackStart_TaoPhienRoiGuiTayNgayBiChanTheoThoiGian(t *testing.T) {
	h, src := newPlaybackStartHarness(t, 1200)
	h.startSession(src)

	h.advance(5 * time.Second)
	res := h.send(r(0, 1200))
	if res.Status == "completed" || res.NextLessonUnlocked || h.watched() > int(initialProgressCreditSeconds) {
		t.Fatalf("phiên vừa mở 5 giây: status=%q watched=%d, tối đa %v", res.Status, h.watched(), initialProgressCreditSeconds)
	}

	// Gửi lại sau 60 giây nữa: thêm tối đa 60 × 2.2 giây video, không hơn.
	h.advance(60 * time.Second)
	res = h.send(r(0, 1200))
	limit := int(initialProgressCreditSeconds) + int(60*progressCreditPerWallSecond) + 1
	if res.Status == "completed" || h.watched() > limit {
		t.Fatalf("sau 65 giây từ lúc mở phiên: status=%q watched=%d, tối đa %d", res.Status, h.watched(), limit)
	}
}

// Nhiều phiên: lấy phiên sớm nhất; phiên cũ hơn 24 giờ không còn là mốc của lần xem này.
func TestPlaybackStart_ChonPhienSomNhatTrongCuaSoVaBoPhienQuaCu(t *testing.T) {
	h, src := newPlaybackStartHarness(t, 3600)
	src.created = append(src.created, h.now.Add(-48*time.Hour)) // quá cũ
	h.advance(10 * time.Minute)
	h.startSession(src) // phiên mở lại sau 10 phút

	h.advance(10 * time.Minute)
	h.send(r(0, 1320)) // phiên quá cũ bị bỏ, mốc là phiên cách 10 phút: 600 giây thực × 2.2 = 1320
	if got := h.watched(); got != 1320 {
		t.Fatalf("mốc là phiên cách 10 phút: watched=%d, muốn 1320", got)
	}

	h2, src2 := newPlaybackStartHarness(t, 3600)
	h2.startSession(src2)
	h2.advance(10 * time.Minute)
	h2.startSession(src2) // phiên sau không được kéo mốc ra muộn hơn
	h2.advance(10 * time.Minute)
	h2.send(r(0, 2640)) // 1200 giây thực kể từ phiên đầu × 2.2 = 2640
	if got := h2.watched(); got != 2640 {
		t.Fatalf("mốc là phiên SỚM nhất: watched=%d, muốn 2640", got)
	}
}

// Bản ghi đã có mốc ghi: mốc ghi là gốc, phiên cũ không cấp thêm ngân sách.
func TestPlaybackStart_DaCoMocGhiThiBoQuaPhien(t *testing.T) {
	h, src := newPlaybackStartHarness(t, 1200)
	h.startSession(src)
	h.advance(10 * time.Second)
	h.send(r(0, 10)) // lần ghi đầu: có mốc phiên
	calls := src.calls

	h.advance(10 * time.Second)
	h.send(r(10, 1200))
	if src.calls != calls {
		t.Fatalf("đã có progress_credited_at mà vẫn truy vấn phiên (%d -> %d lần)", calls, src.calls)
	}
	if got := h.watched(); got > 10+int(initialProgressCreditSeconds)+int(10*progressCreditPerWallSecond)+1 {
		t.Fatalf("watched=%d vượt ngân sách tính từ mốc ghi", got)
	}
}

// Lỗi đọc phiên không được nuốt: trả lỗi để client gửi lại thay vì ghi một phần tiến độ sai.
func TestPlaybackStart_LoiDocPhienTraLoi(t *testing.T) {
	h, src := newPlaybackStartHarness(t, 1200)
	src.err = errors.New("db down")
	_, err := h.svc.UpdateLessonProgress(context.Background(), h.userID, h.lessonID,
		dto.UpdateLessonProgressDTO{PlayedRanges: []dto.PlayedRangeDTO{{Start: 0, End: 10}}}, false)
	if err == nil {
		t.Fatal("muốn lỗi khi đọc phiên thất bại")
	}
}
