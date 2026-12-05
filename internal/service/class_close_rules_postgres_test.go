package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Luật đóng/xoá lớp còn học viên (chốt 05/12/2026, class_close_rules.go):
//   - giảng viên chính, chủ khoá, người tạo lớp không lưu trữ / chuyển về nháp / xoá được lớp còn học viên active: CLASS_HAS_STUDENTS;
//   - lớp đã qua ngày kết thúc thì lưu trữ được (xoá vẫn chặn);
//   - không đặt được ngày kết thúc về quá khứ khi còn học viên;
//   - admin chỉ bị chặn khi có học viên đã thanh toán: CLASS_HAS_PAID_STUDENTS;
//   - lớp không còn học viên active (đã rút) thì đóng/xoá như cũ.
func TestClassClose_LopConHocVien_Postgres(t *testing.T) {
	ctx := context.Background()
	archived, draft := "archived", "draft"
	vnToday := time.Now().In(vnZone)
	yesterday := vnToday.AddDate(0, 0, -1).Format("2006-01-02")
	lastWeek := vnToday.AddDate(0, 0, -7).Format("2006-01-02")

	status := func(e *s4ClassEnv) string {
		t.Helper()
		var c model.Class
		if err := e.f.db.Unscoped().First(&c, "id = ?", e.class.ID).Error; err != nil {
			t.Fatal(err)
		}
		if c.DeletedAt.Valid {
			return "deleted"
		}
		return c.Status
	}
	pay := func(e *s4ClassEnv, student model.User) {
		t.Helper()
		now := time.Now()
		o := model.Order{UserID: student.ID, BeneficiaryUserID: student.ID, OrderNumber: "QA-CL-" + uuid.NewString()[:12], Currency: "VND",
			Status: "completed", Subtotal: decimal.NewFromInt(300000), TotalAmount: decimal.NewFromInt(300000), PaidAt: &now}
		if err := e.f.db.Create(&o).Error; err != nil {
			t.Fatal(err)
		}
		if err := e.f.db.Create(&model.OrderItem{OrderID: o.ID, CourseID: e.course.ID, Price: decimal.NewFromInt(300000), FinalPrice: decimal.NewFromInt(300000)}).Error; err != nil {
			t.Fatal(err)
		}
	}

	t.Run("giảng viên, chủ khoá, người tạo: không lưu trữ, không về nháp, không xoá lớp còn học viên", func(t *testing.T) {
		e := newS4ClassEnv(t)
		for name, u := range map[string]model.User{"giảng viên chính": e.coTeacher, "chủ khoá": e.owner, "người tạo lớp": e.creator} {
			if _, err := e.svc.UpdateClass(ctx, e.class.ID, u.ID, false, dto.UpdateClassDTO{Status: &archived}); !errors.Is(err, ErrClassHasStudents) {
				t.Errorf("%s lưu trữ: err=%v, muốn ErrClassHasStudents", name, err)
			}
			if _, err := e.svc.UpdateClass(ctx, e.class.ID, u.ID, false, dto.UpdateClassDTO{Status: &draft}); !errors.Is(err, ErrClassHasStudents) {
				t.Errorf("%s chuyển về nháp: err=%v, muốn ErrClassHasStudents", name, err)
			}
			if err := e.svc.DeleteClass(ctx, e.class.ID, u.ID, false, false); !errors.Is(err, ErrClassHasStudents) {
				t.Errorf("%s xoá lớp: err=%v, muốn ErrClassHasStudents", name, err)
			}
		}
		if got := status(e); got != "active" {
			t.Errorf("lớp bị đổi thành %q dù mọi thao tác phải bị chặn", got)
		}
		// Sửa thông tin khác vẫn được.
		name := "QA đổi tên"
		if _, err := e.svc.UpdateClass(ctx, e.class.ID, e.creator.ID, false, dto.UpdateClassDTO{Name: &name}); err != nil {
			t.Errorf("đổi tên lớp còn học viên: %v", err)
		}
	})

	t.Run("không đặt ngày kết thúc về quá khứ khi còn học viên", func(t *testing.T) {
		e := newS4ClassEnv(t)
		if _, err := e.svc.UpdateClass(ctx, e.class.ID, e.creator.ID, false, dto.UpdateClassDTO{EndDate: &yesterday}); !errors.Is(err, ErrClassEndDatePastWithStudents) {
			t.Errorf("đặt ngày kết thúc hôm qua: err=%v, muốn ErrClassEndDatePastWithStudents", err)
		}
		if _, err := e.svc.UpdateClass(ctx, e.class.ID, e.creator.ID, false, dto.UpdateClassDTO{Status: &archived, EndDate: &yesterday}); err == nil {
			t.Error("đặt ngày kết thúc hôm qua kèm lưu trữ trong cùng request phải bị chặn")
		}
	})

	t.Run("lớp đã qua ngày kết thúc: lưu trữ được, xoá vẫn chặn", func(t *testing.T) {
		e := newS4ClassEnv(t)
		if err := e.f.db.Model(&model.Class{}).Where("id = ?", e.class.ID).Update("end_date", lastWeek).Error; err != nil {
			t.Fatal(err)
		}
		if err := e.svc.DeleteClass(ctx, e.class.ID, e.creator.ID, false, false); !errors.Is(err, ErrClassHasStudents) {
			t.Errorf("xoá lớp đã kết thúc còn học viên: err=%v, muốn ErrClassHasStudents", err)
		}
		if _, err := e.svc.UpdateClass(ctx, e.class.ID, e.creator.ID, false, dto.UpdateClassDTO{Status: &archived}); err != nil {
			t.Errorf("lưu trữ lớp đã kết thúc: %v", err)
		}
		if got := status(e); got != "archived" {
			t.Errorf("trạng thái sau lưu trữ: %q", got)
		}
	})

	t.Run("admin: chặn khi có học viên đã thanh toán, không thì làm được", func(t *testing.T) {
		e := newS4ClassEnv(t)
		pay(e, e.student)
		if _, err := e.svc.UpdateClass(ctx, e.class.ID, e.admin.ID, true, dto.UpdateClassDTO{Status: &archived}); !errors.Is(err, ErrClassHasPaidStudents) {
			t.Errorf("admin lưu trữ lớp có học viên đã trả tiền: err=%v, muốn ErrClassHasPaidStudents", err)
		}
		if err := e.svc.DeleteClass(ctx, e.class.ID, e.admin.ID, true, true); !errors.Is(err, ErrClassHasPaidStudents) {
			t.Errorf("admin xoá cứng lớp có học viên đã trả tiền: err=%v, muốn ErrClassHasPaidStudents", err)
		}
		if got := status(e); got != "active" {
			t.Errorf("lớp bị đổi thành %q", got)
		}

		e2 := newS4ClassEnv(t) // học viên chưa thanh toán
		if err := e2.svc.DeleteClass(ctx, e2.class.ID, e2.admin.ID, true, false); err != nil {
			t.Errorf("admin xoá lớp chỉ có học viên chưa trả tiền: %v", err)
		}
	})

	t.Run("học viên đã rút khỏi lớp không tính: lớp đóng/xoá được như cũ", func(t *testing.T) {
		e := newS4ClassEnv(t)
		if err := e.f.db.Model(&model.StudentClass{}).Where("class_id = ?", e.class.ID).Update("status", "dropped").Error; err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.UpdateClass(ctx, e.class.ID, e.creator.ID, false, dto.UpdateClassDTO{Status: &archived}); err != nil {
			t.Errorf("lưu trữ lớp không còn học viên active: %v", err)
		}
		active := "active"
		if _, err := e.svc.UpdateClass(ctx, e.class.ID, e.creator.ID, false, dto.UpdateClassDTO{Status: &active}); err != nil {
			t.Errorf("mở lại lớp: %v", err)
		}
		if err := e.svc.DeleteClass(ctx, e.class.ID, e.creator.ID, false, false); err != nil {
			t.Errorf("xoá lớp không còn học viên active: %v", err)
		}
	})
}
