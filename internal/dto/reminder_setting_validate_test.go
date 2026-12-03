package dto

import (
	"testing"

	"study.com/v1/internal/utils"
)

// PUT /reminders/settings: remind_before_minutes phải có ít nhất 1 mốc, mỗi mốc 1..1440 phút (trần của bộ gửi nhắc).
// Trước đây [] hay số âm vẫn lưu được nhưng không bao giờ nhắc; mốc rất lớn kéo cửa sổ quét của mọi người.
func TestUpdateReminderSettingDTO_KiemMienPhutNhac(t *testing.T) {
	cases := []struct {
		name    string
		minutes []int32
		ok      bool
	}{
		{"một mốc mobile gửi", []int32{15}, true},
		{"nhiều mốc tới 1 ngày", []int32{10, 60, 1440}, true},
		{"thiếu", nil, false},
		{"rỗng", []int32{}, false},
		{"mốc 0", []int32{0}, false},
		{"mốc âm", []int32{15, -5}, false},
		{"vượt 1 ngày", []int32{1441}, false},
	}
	for _, tc := range cases {
		errs := utils.ValidateStruct(UpdateReminderSettingDTO{EventType: "class", RemindBeforeMinutes: tc.minutes, Channels: []string{"in_app"}})
		if (len(errs) == 0) != tc.ok {
			t.Errorf("%s %v: hợp lệ=%v, muốn %v (errs=%v)", tc.name, tc.minutes, len(errs) == 0, tc.ok, errs)
		}
	}
}
