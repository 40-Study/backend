package service

// Postgres thật: PUT /classes/:id từ chối sĩ số thấp hơn số học viên (CLASS_CAPACITY_BELOW_ENROLLED) và khoảng ngày ngược
// (CLASS_INVALID_DATE_RANGE). Bỏ kiểm trong UpdateClass thì test ĐỎ.

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestUpdateClass_CapacityBelowEnrolledIs422(t *testing.T) {
	e := newS4ClassEnv(t) // lớp có 1 học viên
	ctx := context.Background()
	extra := e.f.user("extra-student")
	mustCreate(t, e.f.db, &model.StudentClass{StudentID: extra.ID, ClassID: e.class.ID, Status: "active"})
	update := func(max int) error {
		_, err := e.svc.UpdateClass(ctx, e.class.ID, e.owner.ID, false, dto.UpdateClassDTO{MaxStudents: &max})
		return err
	}
	maxOf := func() *int {
		var c model.Class
		e.f.db.First(&c, "id = ?", e.class.ID)
		return c.MaxStudents
	}

	if err := update(1); !errors.Is(err, ErrClassCapacityBelowEnrolled) {
		t.Fatalf("sĩ số 1 < 2 học viên: err=%v, muốn ErrClassCapacityBelowEnrolled", err)
	}
	if ErrClassCapacityBelowEnrolled.Status != http.StatusUnprocessableEntity || ErrClassCapacityBelowEnrolled.Code != "CLASS_CAPACITY_BELOW_ENROLLED" || ErrClassCapacityBelowEnrolled.Message == "" {
		t.Errorf("ErrClassCapacityBelowEnrolled = %+v", ErrClassCapacityBelowEnrolled)
	}
	if got := maxOf(); got != nil {
		t.Fatalf("max_students bị ghi (%d) dù bị chặn", *got)
	}
	if err := update(2); err != nil { // bằng đúng số học viên: được
		t.Errorf("sĩ số = số học viên: %v", err)
	}
	if err := update(30); err != nil {
		t.Errorf("sĩ số lớn hơn: %v", err)
	}
	// Gỡ một học viên thì hạ được xuống 1.
	e.f.db.Delete(&model.StudentClass{}, "class_id = ? AND student_id = ?", e.class.ID, extra.ID)
	if err := update(1); err != nil {
		t.Errorf("sau khi gỡ học viên: %v", err)
	}
	// Không gửi max_students: lớp đã vượt sĩ số (dữ liệu cũ) vẫn sửa được tên.
	mustCreate(t, e.f.db, &model.StudentClass{StudentID: extra.ID, ClassID: e.class.ID, Status: "active"})
	name := "tên mới"
	if _, err := e.svc.UpdateClass(ctx, e.class.ID, e.owner.ID, false, dto.UpdateClassDTO{Name: &name}); err != nil {
		t.Errorf("sửa tên lớp đang vượt sĩ số: %v", err)
	}
}

func TestUpdateClass_EndBeforeStartIs422(t *testing.T) {
	e := newS4ClassEnv(t)
	ctx := context.Background()
	str := func(s string) *string { return &s }
	update := func(start, end *string) error {
		_, err := e.svc.UpdateClass(ctx, e.class.ID, e.owner.ID, false, dto.UpdateClassDTO{StartDate: start, EndDate: end})
		return err
	}

	if err := update(str("2031-03-10"), str("2031-03-01")); !errors.Is(err, ErrClassInvalidDateRange) {
		t.Fatalf("kết thúc trước bắt đầu: err=%v, muốn ErrClassInvalidDateRange", err)
	}
	if ErrClassInvalidDateRange.Status != http.StatusUnprocessableEntity || ErrClassInvalidDateRange.Code != "CLASS_INVALID_DATE_RANGE" || ErrClassInvalidDateRange.Message == "" {
		t.Errorf("ErrClassInvalidDateRange = %+v", ErrClassInvalidDateRange)
	}
	var c model.Class
	e.f.db.First(&c, "id = ?", e.class.ID)
	if c.StartDate != nil || c.EndDate != nil {
		t.Fatalf("ngày bị ghi dù bị chặn: %v %v", c.StartDate, c.EndDate)
	}
	if err := update(str("2031-03-10"), str("2031-03-10")); err != nil { // cùng ngày: được
		t.Errorf("bắt đầu = kết thúc: %v", err)
	}
	if err := update(str("2031-03-01"), str("2031-04-01")); err != nil {
		t.Errorf("khoảng hợp lệ: %v", err)
	}
	// Gửi riêng một đầu thì so với đầu còn lại đã lưu.
	if err := update(nil, str("2031-02-01")); !errors.Is(err, ErrClassInvalidDateRange) {
		t.Errorf("chỉ gửi end_date trước start_date đã lưu: err=%v", err)
	}
	if err := update(str("2031-05-01"), nil); !errors.Is(err, ErrClassInvalidDateRange) {
		t.Errorf("chỉ gửi start_date sau end_date đã lưu: err=%v", err)
	}
	// Không đổi ngày: lớp cũ có khoảng ngược vẫn sửa được tên.
	e.f.db.Model(&model.Class{}).Where("id = ?", e.class.ID).Updates(map[string]any{"start_date": "2031-06-01", "end_date": "2031-05-01"})
	name := "tên mới"
	if _, err := e.svc.UpdateClass(ctx, e.class.ID, e.owner.ID, false, dto.UpdateClassDTO{Name: &name}); err != nil {
		t.Errorf("sửa tên lớp có khoảng ngày ngược từ trước: %v", err)
	}
}
