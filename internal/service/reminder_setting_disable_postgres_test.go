package service

// PUT /reminders/settings với is_enabled=false phải lưu và trả false, cả khi dòng đã có (đang bật) lẫn khi
// tạo mới. Cột is_enabled có default:true nên GORM bỏ qua giá trị false (zero value) ở cả Assign(struct) lẫn
// INSERT, khiến tắt nhắc lịch không bao giờ có tác dụng. Test chạy Postgres thật qua đúng service + repository.

import (
	"context"
	"testing"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestReminderSetting_TatNhacLuuVaTraFalse_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	svc := NewScheduleService(repository.NewScheduleRepository(f.db), repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db), nil, nil)
	on, off := true, false

	stored := func(userID interface{}, eventType string) model.ReminderSetting {
		t.Helper()
		var rs model.ReminderSetting
		if err := f.db.Where("user_id = ? AND event_type = ?", userID, eventType).First(&rs).Error; err != nil {
			t.Fatalf("đọc reminder_settings %s: %v", eventType, err)
		}
		return rs
	}

	// Dòng đang bật -> tắt.
	u := f.user("rem-off")
	if _, err := svc.UpdateReminderSetting(ctx, u.ID, dto.UpdateReminderSettingDTO{EventType: "class", RemindBeforeMinutes: []int32{30}, Channels: []string{"push"}, IsEnabled: &on}); err != nil {
		t.Fatalf("bật nhắc: %v", err)
	}
	if !stored(u.ID, "class").IsEnabled {
		t.Fatal("tiền điều kiện: dòng vừa bật phải có is_enabled=true")
	}
	resp, err := svc.UpdateReminderSetting(ctx, u.ID, dto.UpdateReminderSettingDTO{EventType: "class", RemindBeforeMinutes: []int32{30}, Channels: []string{"push"}, IsEnabled: &off})
	if err != nil {
		t.Fatalf("tắt nhắc: %v", err)
	}
	if resp.IsEnabled {
		t.Errorf("phản hồi PUT is_enabled=false phải trả false, nhận true")
	}
	if stored(u.ID, "class").IsEnabled {
		t.Errorf("DB vẫn lưu is_enabled=true sau PUT false")
	}
	list, err := svc.GetReminderSettings(ctx, u.ID)
	if err != nil || len(list) != 1 || list[0].IsEnabled {
		t.Errorf("GET sau PUT false phải có đúng 1 cấu hình is_enabled=false: %+v err=%v", list, err)
	}

	// Tạo mới đã tắt ngay lần đầu; id phản hồi trùng id dòng trong DB.
	resp, err = svc.UpdateReminderSetting(ctx, u.ID, dto.UpdateReminderSettingDTO{EventType: "quiz", RemindBeforeMinutes: []int32{60}, Channels: []string{"email"}, IsEnabled: &off})
	if err != nil {
		t.Fatalf("tạo cấu hình đã tắt: %v", err)
	}
	row := stored(u.ID, "quiz")
	if resp.IsEnabled || row.IsEnabled {
		t.Errorf("tạo mới với is_enabled=false: phản hồi=%v DB=%v, muốn cả hai false", resp.IsEnabled, row.IsEnabled)
	}
	if resp.ID != row.ID {
		t.Errorf("id phản hồi %s khác id trong DB %s", resp.ID, row.ID)
	}

	// Bật lại và thiếu is_enabled (mặc định bật) vẫn hoạt động; dòng không bị nhân đôi.
	resp, err = svc.UpdateReminderSetting(ctx, u.ID, dto.UpdateReminderSettingDTO{EventType: "class", RemindBeforeMinutes: []int32{15, 60}, Channels: []string{"push"}})
	if err != nil || !resp.IsEnabled {
		t.Fatalf("PUT không gửi is_enabled phải bật lại: %+v err=%v", resp, err)
	}
	row = stored(u.ID, "class")
	if !row.IsEnabled || len(row.RemindBeforeMinutes) != 2 {
		t.Errorf("DB sau khi bật lại: %+v", row)
	}
	var n int64
	f.db.Model(&model.ReminderSetting{}).Where("user_id = ?", u.ID).Count(&n)
	if n != 2 {
		t.Errorf("có %d dòng reminder_settings, muốn 2 (class + quiz)", n)
	}
}
