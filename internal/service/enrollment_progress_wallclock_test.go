package service

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Test cho giới hạn tín dụng theo thời gian thực (played_ranges_credit.go): một request tay
// {"played_ranges":[[0,D]]} không được chốt hoàn thành, còn người xem thật (2x, mất mạng rồi gửi
// dồn, beacon đóng tab, hai tab) không được mất tiến độ hợp lệ.

const wallClockVideoSeconds = 1200

type wallClockHarness struct {
	t        *testing.T
	svc      *EnrollmentService
	repo     *fakeEnrollmentRepoWatched
	now      time.Time
	userID   uuid.UUID
	lessonID uuid.UUID
}

func newWallClockHarness(t *testing.T) *wallClockHarness {
	t.Helper()
	return newWallClockHarnessWithDuration(t, wallClockVideoSeconds)
}

func newWallClockHarnessWithDuration(t *testing.T, videoSeconds int) *wallClockHarness {
	t.Helper()
	enrollment := newEnrollmentWithID(uuid.New())
	repo := &fakeEnrollmentRepoWatched{enrollment: &enrollment, courseID: uuid.New()}
	lessonRepo := &fakeLessonRepoWatched{
		contents: []model.LessonContent{{Type: "video", Duration: videoSeconds}},
	}
	h := &wallClockHarness{
		t:        t,
		svc:      NewEnrollmentService(repo, &fakeCourseRepoWatched{}, lessonRepo, nil),
		repo:     repo,
		now:      time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC),
		userID:   uuid.New(),
		lessonID: uuid.New(),
	}
	h.svc.clock = func() time.Time { return h.now }
	return h
}

// advance cho đồng hồ server chạy tới.
func (h *wallClockHarness) advance(d time.Duration) { h.now = h.now.Add(d) }

// send gửi một request tiến độ, chuyển bản ghi vừa INSERT thành bản ghi "đã có" cho lần sau.
func (h *wallClockHarness) send(ranges ...model.PlayedRange) *dto.LessonProgressStateDTO {
	h.t.Helper()
	req := dto.UpdateLessonProgressDTO{}
	for _, rg := range ranges {
		req.PlayedRanges = append(req.PlayedRanges, dto.PlayedRangeDTO{Start: rg.Start, End: rg.End})
	}
	if len(ranges) > 0 {
		pos := int(ranges[len(ranges)-1].End)
		req.PositionSeconds = &pos
	}
	res, err := h.svc.UpdateLessonProgress(context.Background(), h.userID, h.lessonID, req, false)
	if err != nil {
		h.t.Fatalf("UpdateLessonProgress: %v", err)
	}
	if h.repo.lessonProgress == nil {
		h.repo.lessonProgress = h.repo.upserted
	}
	return res
}

func (h *wallClockHarness) watched() int { return h.repo.lessonProgress.VideoWatchedSecs }

// Đường tấn công chính: một request tay phủ cả video trên bài chưa xem gì.
func TestWallClock_RequestTayMotLanKhongChotHoanThanh(t *testing.T) {
	h := newWallClockHarness(t)
	res := h.send(r(0, wallClockVideoSeconds))

	if res.Status == "completed" || res.NextLessonUnlocked {
		t.Fatalf("request tay không xem gì mà đã completed: %+v", res)
	}
	if got := h.watched(); got > int(initialProgressCreditSeconds) {
		t.Fatalf("watched_seconds = %d, tối đa %v (ngân sách ban đầu)", got, initialProgressCreditSeconds)
	}
	if res.WatchedPct >= 5 {
		t.Fatalf("watched_pct = %v, phải rất thấp", res.WatchedPct)
	}
}

// Bắn liên tiếp nhiều request tay trong cùng một khoảnh khắc cũng không vượt ngân sách tổng.
func TestWallClock_NhieuRequestTayCungLucKhongCongDon(t *testing.T) {
	h := newWallClockHarness(t)
	h.send(r(0, wallClockVideoSeconds))
	for i := 0; i < 20; i++ {
		h.send(r(0, wallClockVideoSeconds))
	}
	if got := h.watched(); got > int(initialProgressCreditSeconds) {
		t.Fatalf("21 request cùng lúc: watched_seconds = %d, tối đa %v", got, initialProgressCreditSeconds)
	}
	if h.repo.lessonProgress.Status == "completed" {
		t.Fatal("completed sau các request tay cùng lúc")
	}
}

// Đợi một lúc rồi gửi tay: chỉ được phần tương ứng thời gian thực đã trôi qua (tối đa 2x).
func TestWallClock_DoiRoiGuiTayChiDuocTheoThoiGianThuc(t *testing.T) {
	h := newWallClockHarness(t)
	h.send(r(0, 5))
	h.advance(100 * time.Second)
	res := h.send(r(0, wallClockVideoSeconds))

	// 5 đã có + ngân sách còn lại (25) + 100s × 2 × 1.1 = 220 => <= 250 + dư làm tròn.
	if got := h.watched(); got > 5+25+221 {
		t.Fatalf("watched_seconds = %d, vượt thời gian thực cho phép", got)
	}
	if res.Status == "completed" {
		t.Fatal("completed sau 100s thực trên video 1200s")
	}
}

// Người xem thật ở 2x: mỗi 10s thực gửi 20s video, mọi nhịp phải được nhận đủ.
func TestWallClock_PhatToc2xDuocNhanDu(t *testing.T) {
	h := newWallClockHarness(t)
	pos := 0.0
	for i := 0; i < 30; i++ {
		h.advance(10 * time.Second)
		h.send(r(pos, pos+20))
		pos += 20
	}
	if got := h.watched(); got != 600 {
		t.Fatalf("2x trong 300s thực: watched_seconds = %d, muốn 600", got)
	}
}

// Mất mạng rồi gửi dồn: elapsed dài phải bù cho khoảng đã xem trong lúc mất mạng.
func TestWallClock_MatMangRoiGuiDon(t *testing.T) {
	h := newWallClockHarness(t)
	h.advance(10 * time.Second)
	h.send(r(0, 10))
	// 5 phút xem tiếp ở 1x nhưng không gửi được, rồi client gửi dồn một lần.
	h.advance(300 * time.Second)
	h.send(r(10, 310))
	if got := h.watched(); got != 310 {
		t.Fatalf("gửi dồn sau 300s: watched_seconds = %d, muốn 310", got)
	}
}

// Beacon khi đóng tab: nhịp cuối vài giây sau heartbeat gần nhất vẫn được nhận.
func TestWallClock_BeaconDongTab(t *testing.T) {
	h := newWallClockHarness(t)
	pos := 0.0
	for i := 0; i < 5; i++ {
		h.advance(10 * time.Second)
		h.send(r(pos, pos+20)) // 2x
		pos += 20
	}
	// 3s thực sau heartbeat cuối, tab đóng: beacon mang 6s video ở 2x.
	h.advance(3 * time.Second)
	h.send(r(pos, pos+6))
	if got := h.watched(); got != 106 {
		t.Fatalf("watched_seconds = %d, muốn 106 (5 heartbeat 2x + beacon 6s)", got)
	}
}

// Beacon rỗng (tab không phát gì) không làm mất ngân sách của heartbeat sau.
func TestWallClock_BeaconRongKhongLamMatNganSach(t *testing.T) {
	h := newWallClockHarness(t)
	pos := 0.0
	for i := 0; i < 3; i++ {
		h.advance(10 * time.Second)
		h.send(r(pos, pos+20))
		pos += 20
	}
	h.advance(4 * time.Second)
	h.send(r(pos, pos+1)) // tab thứ hai chỉ báo vị trí, gần như không phát
	pos++
	h.advance(6 * time.Second)
	h.send(r(pos, pos+20))
	if got := h.watched(); got != 81 {
		t.Fatalf("watched_seconds = %d, muốn 81", got)
	}
}

// Một người, hai tab cùng phát (hai vị trí khác nhau, mỗi tab 1x), gửi sát nhau: không mất gì.
func TestWallClock_HaiTabCungMotNguoiKhongMatTienDo(t *testing.T) {
	h := newWallClockHarness(t)
	posA, posB := 0.0, 600.0
	for i := 0; i < 20; i++ {
		h.advance(10 * time.Second)
		h.send(r(posA, posA+10))
		h.advance(100 * time.Millisecond) // tab B gửi ngay sau tab A
		h.send(r(posB, posB+10))
		posA += 10
		posB += 10
	}
	if got := h.watched(); got != 400 {
		t.Fatalf("hai tab 1x trong 200s thực: watched_seconds = %d, muốn 400", got)
	}
}

// Hai tab gửi TRÙNG đoạn (cùng xem một chỗ): không cộng đôi, không tốn ngân sách lần hai.
func TestWallClock_HaiTabGuiTrungDoanKhongCongDoi(t *testing.T) {
	h := newWallClockHarness(t)
	h.advance(10 * time.Second)
	h.send(r(0, 10))
	h.send(r(0, 10))
	if got := h.watched(); got != 10 {
		t.Fatalf("watched_seconds = %d, muốn 10", got)
	}
}

// Nhưng tổng tín dụng của nhiều tab vẫn bị chặn theo đồng hồ thật (hai tab cùng phát 2x).
func TestWallClock_NhieuTabVanBiChanTheoDongHoThat(t *testing.T) {
	h := newWallClockHarness(t)
	rounds := 30
	posA, posB := 0.0, 600.0
	for i := 0; i < rounds; i++ {
		h.advance(10 * time.Second)
		h.send(r(posA, posA+20))
		h.send(r(posB, posB+20))
		posA += 20
		posB += 20
	}
	// 4x tổng cộng (800 trong 300s thực... mỗi vòng 40s video / 10s thực) phải bị chặn <= 2.2x.
	wall := rounds * 10
	limit := int(initialProgressCreditSeconds) + int(float64(wall)*progressCreditPerWallSecond) + 1
	if got := h.watched(); got > limit || got < wall*2 {
		t.Fatalf("watched_seconds = %d, muốn trong [%d,%d]", got, wall*2, limit)
	}
}

// Xem lại đoạn đã tính (tua lùi) không tốn ngân sách và không làm giảm tiến độ.
func TestWallClock_XemLaiDoanDaTinhKhongTonNganSach(t *testing.T) {
	h := newWallClockHarness(t)
	pos := 0.0
	for i := 0; i < 10; i++ {
		h.advance(10 * time.Second)
		h.send(r(pos, pos+10))
		pos += 10
	}
	balanceBefore := h.repo.lessonProgress.ProgressCreditSeconds
	// Tua về đầu xem lại 60s: ranges gửi lên là đoạn đã có.
	h.advance(60 * time.Second)
	h.send(r(0, 60))
	if got := h.watched(); got != 100 {
		t.Fatalf("xem lại: watched_seconds = %d, muốn 100", got)
	}
	if after := h.repo.lessonProgress.ProgressCreditSeconds; after < balanceBefore {
		t.Fatalf("xem lại đoạn đã tính làm giảm ngân sách: %v -> %v", balanceBefore, after)
	}
	// Xem tiếp phần mới sau khi xem lại vẫn nhận đủ.
	h.advance(10 * time.Second)
	h.send(r(100, 110))
	if got := h.watched(); got != 110 {
		t.Fatalf("watched_seconds = %d, muốn 110", got)
	}
}

// Bản ghi cũ (chưa có mốc) cũng chỉ nhận khoản ban đầu cho request tay đầu tiên.
func TestWallClock_BanGhiCuChuaCoMocKhongDuocPhatNganSachLon(t *testing.T) {
	h := newWallClockHarness(t)
	h.repo.lessonProgress = &model.LessonProgress{
		EnrollmentID: h.repo.enrollment.ID,
		Status:       "in_progress",
		PlayedRanges: model.PlayedRanges{r(0, 10)},
		// ProgressCreditedAt == nil: bản ghi tạo trước khi có cột.
	}
	h.repo.lessonProgress.CreatedAt = h.now.Add(-30 * 24 * time.Hour)
	h.send(r(0, wallClockVideoSeconds))
	if got := h.watched(); got > 10+int(initialProgressCreditSeconds) {
		t.Fatalf("bản ghi cũ: watched_seconds = %d, tối đa %d", got, 10+int(initialProgressCreditSeconds))
	}
}
