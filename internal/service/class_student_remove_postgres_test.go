package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"study.com/v1/internal/model"
)

// Luật gỡ học viên khỏi lớp (chốt 05/12/2026, class_student_remove_rules.go):
//   - giảng viên chính, trợ giảng, chủ khoá, người tạo lớp KHÔNG gỡ được: ErrClassStudentRemoveForbidden, học viên vẫn ở lớp;
//   - admin hệ thống gỡ được học viên chưa thanh toán khoá của lớp (kể cả đơn 0 đồng);
//   - học viên có đơn completed giá > 0 cho khoá của lớp thì admin cũng không gỡ được: ErrClassStudentPaid.
func TestClassStudentRemove_ChiAdminVaHocVienChuaTraTien_Postgres(t *testing.T) {
	e := newS4ClassEnv(t)
	ctx := context.Background()

	inClass := func(student model.User) bool {
		t.Helper()
		var n int64
		if err := e.f.db.Model(&model.StudentClass{}).Where("class_id = ? AND student_id = ?", e.class.ID, student.ID).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n > 0
	}
	seat := func(kind string) model.User {
		t.Helper()
		u := e.f.user(kind)
		if err := e.f.db.Create(&model.StudentClass{StudentID: u.ID, ClassID: e.class.ID, Status: "active"}).Error; err != nil {
			t.Fatal(err)
		}
		return u
	}
	order := func(student model.User, status string, price int64) {
		t.Helper()
		paidAt := time.Now()
		o := model.Order{UserID: student.ID, BeneficiaryUserID: student.ID, OrderNumber: "QA-RM-" + uuid.NewString()[:12], Currency: "VND",
			Status: status, Subtotal: decimal.NewFromInt(price), TotalAmount: decimal.NewFromInt(price), PaidAt: &paidAt}
		if err := e.f.db.Create(&o).Error; err != nil {
			t.Fatal(err)
		}
		item := model.OrderItem{OrderID: o.ID, CourseID: e.course.ID, Price: decimal.NewFromInt(price), FinalPrice: decimal.NewFromInt(price)}
		if err := e.f.db.Create(&item).Error; err != nil {
			t.Fatal(err)
		}
	}

	assistant := e.f.user("assistant")
	if err := e.f.db.Create(&model.TeacherClass{TeacherID: assistant.ID, ClassID: e.class.ID, Role: "assistant"}).Error; err != nil {
		t.Fatal(err)
	}

	t.Run("giảng viên, trợ giảng, chủ khoá, người tạo lớp: 403 và học viên vẫn ở lớp", func(t *testing.T) {
		for name, u := range map[string]model.User{"giảng viên chính": e.coTeacher, "trợ giảng": assistant, "chủ khoá": e.owner, "người tạo lớp": e.creator} {
			if err := e.svc.RemoveStudentFromClass(ctx, e.class.ID, e.student.ID, u.ID, false); !errors.Is(err, ErrClassStudentRemoveForbidden) {
				t.Errorf("%s gỡ học viên: err=%v, muốn ErrClassStudentRemoveForbidden", name, err)
			}
		}
		if !inClass(e.student) {
			t.Error("học viên đã bị gỡ dù mọi lần gỡ phải bị chặn")
		}
	})

	t.Run("người ngoài vẫn 404 trước luật mới", func(t *testing.T) {
		if err := e.svc.RemoveStudentFromClass(ctx, e.class.ID, e.student.ID, e.stranger.ID, false); !errors.Is(err, ErrClassNotFound) {
			t.Errorf("giảng viên lạ: err=%v, muốn ErrClassNotFound", err)
		}
	})

	t.Run("admin: học viên đã thanh toán thì 409, chưa thanh toán hoặc đơn 0 đồng thì gỡ được", func(t *testing.T) {
		paid := seat("paid")
		order(paid, "completed", 500000)
		if err := e.svc.RemoveStudentFromClass(ctx, e.class.ID, paid.ID, e.admin.ID, true); !errors.Is(err, ErrClassStudentPaid) {
			t.Errorf("admin gỡ học viên đã trả tiền: err=%v, muốn ErrClassStudentPaid", err)
		}
		if !inClass(paid) {
			t.Error("học viên đã trả tiền bị gỡ khỏi lớp")
		}

		pending := seat("pending")
		order(pending, "pending", 500000) // đơn chưa thanh toán không tính
		free := seat("free")
		order(free, "completed", 0) // khoá 0 đồng không tính là đã trả tiền
		unpaid := seat("unpaid")
		for name, u := range map[string]model.User{"đơn chưa thanh toán": pending, "đơn 0 đồng": free, "không có đơn": unpaid} {
			if err := e.svc.RemoveStudentFromClass(ctx, e.class.ID, u.ID, e.admin.ID, true); err != nil {
				t.Errorf("admin gỡ học viên %s: %v", name, err)
			}
			if inClass(u) {
				t.Errorf("học viên %s vẫn ở lớp sau khi admin gỡ", name)
			}
		}
	})
}
