package dto_test

import (
	"encoding/json"
	"testing"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/utils"
)

// day_of_week = 0 là Chủ nhật: không được bị `required` coi là rỗng. Vắng field hoặc ngoài 0..6 vẫn bị chặn.
func TestCreateClassScheduleDTO_DayOfWeekValidation(t *testing.T) {
	cases := []struct {
		name  string
		day   string
		valid bool
	}{
		{"chủ nhật", `"day_of_week":0,`, true},
		{"thứ bảy", `"day_of_week":6,`, true},
		{"vắng field", ``, false},
		{"âm", `"day_of_week":-1,`, false},
		{"quá 6", `"day_of_week":7,`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			body := `{` + c.day + `"start_time":"07:00","end_time":"08:00","effective_from":"2026-12-14"}`
			var req dto.CreateClassScheduleDTO
			if err := json.Unmarshal([]byte(body), &req); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			errs := utils.ValidateStruct(req)
			if c.valid && errs != nil {
				t.Fatalf("hợp lệ nhưng bị chặn: %+v", errs)
			}
			if !c.valid && errs == nil {
				t.Fatalf("không hợp lệ nhưng được nhận")
			}
		})
	}
}
