package service

// Các hàm thuần quyết định ai nhận nhắc lúc nào theo reminder_settings (không cần DB). Trước đây Sweep bỏ qua
// cài đặt và luôn nhắc T−15; các test này khoá lại quy tắc: chưa lưu = mặc định 15 phút, tắt = không nhắc gì,
// đã lưu = đúng các mốc đã chọn.

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/lib/pq"
	"study.com/v1/internal/model"
)

func TestEffectiveReminderPref_ChuaLuuDungMacDinh15Phut(t *testing.T) {
	pref := effectiveReminderPref(nil)
	if !pref.enabled || len(pref.offsets) != 1 || !pref.offsets[15] {
		t.Fatalf("chưa lưu phải bật + nhắc trước 15 phút, nhận %+v", pref)
	}
}

func TestEffectiveReminderPref_DaTatThiKhongNhac(t *testing.T) {
	pref := effectiveReminderPref(&model.ReminderSetting{IsEnabled: false, RemindBeforeMinutes: pq.Int32Array{15, 60}})
	if pref.enabled || len(pref.offsets) != 0 {
		t.Fatalf("đã tắt phải không nhắc, nhận %+v", pref)
	}
	if got := wantedReminderPhases(pref, []int{0, 15, 60}); got != nil {
		t.Errorf("đã tắt mà vẫn nhận mốc %v (kể cả mốc bắt đầu cũng không được nhận)", got)
	}
}

func TestEffectiveReminderPref_BoMocKhongHopLe(t *testing.T) {
	pref := effectiveReminderPref(&model.ReminderSetting{IsEnabled: true, RemindBeforeMinutes: pq.Int32Array{0, -5, 60, 60, 1440, reminderMaxOffsetMinutes + 1}})
	want := map[int]bool{60: true, 1440: true}
	if !pref.enabled || !reflect.DeepEqual(pref.offsets, want) {
		t.Fatalf("offsets = %v, muốn %v", pref.offsets, want)
	}
}

func TestEffectiveReminderPref_BatMaKhongCoMocHopLeThiDungMacDinh(t *testing.T) {
	for _, minutes := range []pq.Int32Array{nil, {}, {0, -5}, {reminderMaxOffsetMinutes + 1}} {
		pref := effectiveReminderPref(&model.ReminderSetting{IsEnabled: true, RemindBeforeMinutes: minutes})
		if !pref.enabled || len(pref.offsets) != 1 || !pref.offsets[15] {
			t.Errorf("bật + %v phải nhắc mặc định 15 phút, nhận %+v", minutes, pref)
		}
	}
}

// Tập mốc đang cấu hình được giữ trong bộ nhớ reminderOffsetsTTL thay vì đọc reminder_settings mỗi 30 giây; hết hạn
// (hoặc đồng hồ lùi) thì đọc lại; đọc lỗi thì báo lỗi và không ghi đè bản đệm.
func TestCachedReminderOffsets_GiuTrongTTLRoiNapLai(t *testing.T) {
	if reminderOffsetsTTL > reminderGrace-30*time.Second {
		t.Fatalf("TTL %v phải <= ân hạn − 1 nhịp quét để mốc mới lưu không bị lỡ", reminderOffsetsTTL)
	}
	loads := 0
	var failNext bool
	svc := &LessonReminderService{}
	svc.loadOffsets = func(context.Context) ([]int, error) {
		if failNext {
			return nil, errors.New("db down")
		}
		loads++
		return []int{15, loads * 100}, nil
	}
	ctx := context.Background()
	t0 := time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC)
	get := func(at time.Time) []int {
		t.Helper()
		got, err := svc.cachedReminderOffsets(ctx, at)
		if err != nil {
			t.Fatalf("cachedReminderOffsets(%v): %v", at, err)
		}
		return got
	}
	if got := get(t0); !reflect.DeepEqual(got, []int{15, 100}) || loads != 1 {
		t.Fatalf("lần đầu phải đọc DB: %v loads=%d", got, loads)
	}
	if got := get(t0.Add(30 * time.Second)); !reflect.DeepEqual(got, []int{15, 100}) || loads != 1 {
		t.Fatalf("trong TTL phải dùng bản đệm: %v loads=%d", got, loads)
	}
	if got := get(t0.Add(reminderOffsetsTTL)); !reflect.DeepEqual(got, []int{15, 200}) || loads != 2 {
		t.Fatalf("hết TTL phải đọc lại: %v loads=%d", got, loads)
	}
	if get(t0); loads != 3 {
		t.Fatalf("đồng hồ lùi phải đọc lại, loads=%d", loads)
	}
	failNext = true
	if _, err := svc.cachedReminderOffsets(ctx, t0.Add(time.Hour)); err == nil {
		t.Fatal("đọc DB lỗi phải trả lỗi")
	}
	failNext = false
	if got := get(t0.Add(30 * time.Second)); !reflect.DeepEqual(got, []int{15, 300}) || loads != 3 {
		t.Fatalf("lỗi không được ghi đè bản đệm cũ: %v loads=%d", got, loads)
	}
}

func TestWantedReminderPhases_ChiNhanMocDaChon(t *testing.T) {
	pref := effectiveReminderPref(&model.ReminderSetting{IsEnabled: true, RemindBeforeMinutes: pq.Int32Array{60}})
	if got := wantedReminderPhases(pref, []int{15}); got != nil {
		t.Errorf("chọn 60 phút mà vẫn nhận mốc 15: %v", got)
	}
	if got := wantedReminderPhases(pref, []int{15, 60}); !reflect.DeepEqual(got, []int{60}) {
		t.Errorf("mốc nhận = %v, muốn [60]", got)
	}
	if got := wantedReminderPhases(pref, []int{0}); !reflect.DeepEqual(got, []int{0}) {
		t.Errorf("loại đang bật phải nhận nhắc lúc bắt đầu, nhận %v", got)
	}
	if got := wantedReminderPhases(effectiveReminderPref(nil), []int{15, 60}); !reflect.DeepEqual(got, []int{15}) {
		t.Errorf("người chưa lưu chỉ nhận mốc 15, nhận %v", got)
	}
}

func TestDueReminderOffsets_ChiMocVuaToiHan(t *testing.T) {
	start := time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC)
	offsets := []int{15, 60, 1440}
	cases := []struct {
		name string
		now  time.Time
		want []int
	}{
		{"đúng T-60", start.Add(-60 * time.Minute), []int{60}},
		{"T-60 trễ 1 phút vẫn trong ân hạn", start.Add(-59 * time.Minute), []int{60}},
		{"T-60 trễ hơn 2 phút thì bỏ", start.Add(-57 * time.Minute), nil},
		{"đúng T-15", start.Add(-15 * time.Minute), []int{15}},
		{"chưa tới mốc nào", start.Add(-30 * time.Minute), nil},
		{"đúng T-1 ngày", start.Add(-24 * time.Hour), []int{1440}},
		{"đã bắt đầu thì không còn nhắc trước", start, nil},
	}
	for _, tc := range cases {
		if got := dueReminderOffsets(start, tc.now, offsets); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v, muốn %v", tc.name, got, tc.want)
		}
	}
}

func TestReminderEventTypeOf_LiveLeTheoLivestreamConLaiTheoClass(t *testing.T) {
	for ref, want := range map[string]string{"livestream": "livestream", "class_session": "class", "class_schedule": "class"} {
		if got := reminderEventTypeOf(ref); got != want {
			t.Errorf("%s -> %s, muốn %s", ref, got, want)
		}
	}
}

func TestReminderTitle_GhiDungThoiGianNhacTruoc(t *testing.T) {
	cases := map[int]string{
		0:    "Đến giờ vào học",
		15:   "Lớp học bắt đầu sau 15 phút",
		60:   "Lớp học bắt đầu sau 1 giờ",
		90:   "Lớp học bắt đầu sau 1 giờ 30 phút",
		1440: "Lớp học bắt đầu sau 1 ngày",
		1505: "Lớp học bắt đầu sau 1 ngày 1 giờ 5 phút",
	}
	for mins, want := range cases {
		if got := reminderTitle(mins); got != want {
			t.Errorf("reminderTitle(%d) = %q, muốn %q", mins, got, want)
		}
	}
}
