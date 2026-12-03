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
	"study.com/v1/internal/utils"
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
	if err != nil || len(list) != 4 || list[0].EventType != "class" || list[0].IsEnabled || list[0].ID == nil {
		t.Errorf("GET sau PUT false phải trả cấu hình class đã lưu (có id) is_enabled=false: %+v err=%v", list, err)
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
	if resp.ID == nil || *resp.ID != row.ID {
		t.Errorf("id phản hồi %v khác id trong DB %s", resp.ID, row.ID)
	}

	// Đã tắt rồi PUT không gửi is_enabled (chỉ đổi phút nhắc): giữ nguyên false, không tự bật lại.
	resp, err = svc.UpdateReminderSetting(ctx, u.ID, dto.UpdateReminderSettingDTO{EventType: "class", RemindBeforeMinutes: []int32{15, 60}, Channels: []string{"push"}})
	if err != nil {
		t.Fatalf("PUT không gửi is_enabled: %v", err)
	}
	row = stored(u.ID, "class")
	if resp.IsEnabled || row.IsEnabled {
		t.Errorf("cấu hình đã tắt, PUT thiếu is_enabled phải giữ false: phản hồi=%v DB=%v", resp.IsEnabled, row.IsEnabled)
	}
	if len(row.RemindBeforeMinutes) != 2 {
		t.Errorf("phút nhắc phải được cập nhật: %+v", row)
	}

	// Bật lại tường minh.
	if resp, err = svc.UpdateReminderSetting(ctx, u.ID, dto.UpdateReminderSettingDTO{EventType: "class", RemindBeforeMinutes: []int32{15}, Channels: []string{"push"}, IsEnabled: &on}); err != nil || !resp.IsEnabled || !stored(u.ID, "class").IsEnabled {
		t.Fatalf("PUT is_enabled=true phải bật lại: %+v err=%v", resp, err)
	}

	// Cấu hình MỚI không gửi is_enabled: mặc định bật.
	if resp, err = svc.UpdateReminderSetting(ctx, u.ID, dto.UpdateReminderSettingDTO{EventType: "livestream", RemindBeforeMinutes: []int32{10}, Channels: []string{"push"}}); err != nil || !resp.IsEnabled || !stored(u.ID, "livestream").IsEnabled {
		t.Fatalf("cấu hình mới thiếu is_enabled phải bật: %+v err=%v", resp, err)
	}

	var n int64
	f.db.Model(&model.ReminderSetting{}).Where("user_id = ?", u.ID).Count(&n)
	if n != 3 {
		t.Errorf("có %d dòng reminder_settings, muốn 3 (class + quiz + livestream)", n)
	}
}

// User chưa lưu nhắc lịch nào: GET trả đủ 4 loại (class, livestream, assignment, quiz) với cấu hình mặc định (bật,
// 30 phút, push, không có id) thay vì []. Lưu một loại thì loại đó lấy dòng trong DB, các loại còn lại vẫn mặc định.
func TestReminderSetting_GetTraDuBonLoaiMacDinh_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	svc := NewScheduleService(repository.NewScheduleRepository(f.db), repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db), nil, nil)
	u := f.user("rem-default")
	wantOrder := []string{"class", "livestream", "assignment", "quiz"}

	list, err := svc.GetReminderSettings(ctx, u.ID)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	if len(list) != len(wantOrder) {
		t.Fatalf("user mới nhận %d cấu hình, muốn 4: %+v", len(list), list)
	}
	for i, rs := range list {
		if rs.EventType != wantOrder[i] || rs.ID != nil || !rs.IsEnabled ||
			len(rs.RemindBeforeMinutes) != 1 || rs.RemindBeforeMinutes[0] != 15 ||
			len(rs.Channels) != 1 || rs.Channels[0] != "in_app" {
			t.Errorf("cấu hình %d sai mặc định: %+v", i, rs)
		}
	}
	var n int64
	f.db.Model(&model.ReminderSetting{}).Where("user_id = ?", u.ID).Count(&n)
	if n != 0 {
		t.Errorf("GET không được ghi dòng nào, có %d", n)
	}

	off := false
	if _, err := svc.UpdateReminderSetting(ctx, u.ID, dto.UpdateReminderSettingDTO{EventType: "quiz", RemindBeforeMinutes: []int32{60, 1440}, Channels: []string{"email"}, IsEnabled: &off}); err != nil {
		t.Fatalf("PUT quiz: %v", err)
	}
	list, err = svc.GetReminderSettings(ctx, u.ID)
	if err != nil || len(list) != 4 {
		t.Fatalf("GET sau PUT: %+v err=%v", list, err)
	}
	quiz := list[3]
	if quiz.EventType != "quiz" || quiz.ID == nil || quiz.IsEnabled || len(quiz.RemindBeforeMinutes) != 2 || quiz.Channels[0] != "email" {
		t.Errorf("quiz phải là dòng đã lưu: %+v", quiz)
	}
	for _, rs := range list[:3] {
		if rs.ID != nil || !rs.IsEnabled {
			t.Errorf("%s chưa lưu phải giữ mặc định: %+v", rs.EventType, rs)
		}
	}
}

// PUT nhận kênh "in_app" (kênh mặc định GET trả về) và GET trả lại đúng giá trị đó.
func TestReminderSetting_PutNhanKenhInApp_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	svc := NewScheduleService(repository.NewScheduleRepository(f.db), repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db), nil, nil)
	u := f.user("rem-inapp")
	resp, err := svc.UpdateReminderSetting(ctx, u.ID, dto.UpdateReminderSettingDTO{EventType: "class", RemindBeforeMinutes: []int32{15}, Channels: []string{"in_app"}})
	if err != nil || len(resp.Channels) != 1 || resp.Channels[0] != "in_app" {
		t.Fatalf("PUT in_app: %+v err=%v", resp, err)
	}
	if errs := utils.ValidateStruct(dto.UpdateReminderSettingDTO{EventType: "class", RemindBeforeMinutes: []int32{15}, Channels: []string{"in_app"}}); len(errs) > 0 {
		t.Fatalf("validator từ chối channels=[in_app]: %v", errs)
	}
	list, err := svc.GetReminderSettings(ctx, u.ID)
	if err != nil || list[0].EventType != "class" || list[0].ID == nil || list[0].Channels[0] != "in_app" {
		t.Fatalf("GET sau PUT in_app: %+v err=%v", list, err)
	}
}
