package service

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
)

const tuitionSecret = "SECRET-TRANSACTION-REF-9876"

// tuitionOrder: đơn của `owner` (người học) với mã giao dịch/phương thức nhạy cảm để kiểm không bị lộ.
func (w *aiToolWorld) tuitionOrder(owner model.User, c model.Course, price int64, status string, expires *time.Time) model.Order {
	w.t.Helper()
	method, ref := "bank_transfer", tuitionSecret
	paid := parentChildNow.Add(-72 * time.Hour)
	o := model.Order{UserID: owner.ID, OrderNumber: "HP-" + uuid.NewString()[:8], Currency: "VND", Status: status,
		Subtotal: decimal.NewFromInt(price), TotalAmount: decimal.NewFromInt(price), PaymentMethod: &method, PaymentTransactionID: &ref,
		PaymentCodeExpiredAt: expires}
	if status == "completed" {
		o.PaidAt = &paid
	}
	w.must(w.db.Create(&o).Error)
	w.must(w.db.Create(&model.OrderItem{OrderID: o.ID, CourseID: c.ID, Price: decimal.NewFromInt(price), FinalPrice: decimal.NewFromInt(price)}).Error)
	return o
}

func TestAITools_Tuition_ParentSeesOnlyLinkedChildAndNoSecrets(t *testing.T) {
	w := newAIToolWorld(t)
	w.link(false, false)
	course := w.course(w.teacher, "Toán nâng cao 9", "published", 500000)
	w.class("Lớp Toán 9A", "active", &course.ID)
	due := time.Now().Add(48 * time.Hour)
	w.tuitionOrder(w.child, course, 500000, "pending", &due)
	w.tuitionOrder(w.child, course, 300000, "processing", &due)
	w.tuitionOrder(w.child, course, 450000, "completed", nil)
	w.tuitionOrder(w.child, course, 450000, "cancelled", nil) // đơn huỷ không phải học phí cần đóng
	lapsed := parentChildNow.Add(-24 * time.Hour)
	w.tuitionOrder(w.child, course, 123000, "pending", &lapsed) // quá hạn giữ đơn: không còn thanh toán được
	// Đơn của học sinh khác không được lẫn vào.
	w.tuitionOrder(w.other, course, 777000, "pending", &due)

	args := map[string]interface{}{"child_id": w.child.ID.String()}
	out := w.wantOK(w.call("PARENT", w.parent, "get_child_tuition", args))
	unpaid := out["unpaid_orders"].([]map[string]interface{})
	paid := out["recent_paid"].([]map[string]interface{})
	if out["unpaid_count"] != int64(2) || out["unpaid_total"] != 800000.0 || out["unpaid_total_text"] != "800.000đ" || len(unpaid) != 2 || len(paid) != 1 {
		t.Fatalf("học phí con sai: %s", aiToolJSON(out))
	}
	if paid[0]["total_amount"] != 450000.0 || paid[0]["paid_date"] == nil {
		t.Fatalf("đơn đã thanh toán sai: %s", aiToolJSON(paid))
	}
	if unpaid[0]["pay_before"] == nil || out["pay_path"] != "/parent/children/"+w.child.ID.String()+"?tab=tuition" || out["name"] == nil {
		t.Fatalf("thiếu hạn / đường dẫn thanh toán / tên: %s", aiToolJSON(out))
	}
	items := unpaid[0]["items"].([]map[string]interface{})
	if items[0]["course_name"] != "Toán nâng cao 9" {
		t.Fatalf("thiếu tên khoá: %s", aiToolJSON(items))
	}
	w.wantNoLeak(out, tuitionSecret, "bank_transfer", "777000", "123000", "123.000đ", w.child.Email, w.parent.Email, w.other.Email, "40study.test")
}

func TestAITools_Tuition_LinkAndPaymentPermissionBoundaries(t *testing.T) {
	w := newAIToolWorld(t)
	course := w.course(w.teacher, "Lý 10", "published", 400000)
	due := time.Now().Add(24 * time.Hour)
	w.tuitionOrder(w.child, course, 400000, "pending", &due)
	args := map[string]interface{}{"child_id": w.child.ID.String()}

	// Chưa liên kết -> not_linked, không kèm dữ liệu; liên kết đang chờ cũng vậy.
	w.wantCode(w.call("PARENT", w.parent, "get_child_tuition", args), AIToolNotLinked)
	w.must(w.db.Create(&model.ParentStudentRelation{ParentUserID: w.parent.ID, StudentUserID: w.child.ID, Status: "pending"}).Error)
	w.wantCode(w.call("PARENT", w.parent, "get_child_tuition", args), AIToolNotLinked)

	// Phụ huynh khác liên kết với con khác không xem được con này.
	stranger := w.user("p2", "PARENT")
	w.must(w.db.Create(&model.ParentStudentRelation{ParentUserID: stranger.ID, StudentUserID: w.other.ID, Status: model.ParentStudentStatusActive}).Error)
	denied := w.call("PARENT", stranger, "get_child_tuition", args)
	w.wantCode(denied, AIToolNotLinked)
	w.wantNoLeak(denied, "Lý 10", "400000", tuitionSecret)

	// Liên kết active nhưng con tắt quyền thanh toán -> permission_denied.
	w.must(w.db.Where("parent_user_id = ? AND student_user_id = ?", w.parent.ID, w.child.ID).Delete(&model.ParentStudentRelation{}).Error)
	w.link(true, true)
	w.must(w.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ?", w.parent.ID).Update("can_make_payments", false).Error)
	denied = w.call("PARENT", w.parent, "get_child_tuition", args)
	w.wantCode(denied, AIToolPermissionDenied)
	w.wantNoLeak(denied, "Lý 10", "400000")
	w.must(w.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ?", w.parent.ID).Update("can_make_payments", true).Error)
	w.wantOK(w.call("PARENT", w.parent, "get_child_tuition", args))

	// Tham số sai / vai trò sai.
	w.wantCode(w.call("PARENT", w.parent, "get_child_tuition", map[string]interface{}{"child_id": "abc"}), AIToolInvalidArgs)
	w.wantCode(w.call("PARENT", w.parent, "get_child_tuition", nil), AIToolInvalidArgs)
	w.wantCode(w.call("STUDENT", w.child, "get_child_tuition", args), AIToolPermissionDenied)
	w.wantCode(w.call("TEACHER", w.teacher, "get_child_tuition", args), AIToolPermissionDenied)
	w.wantCode(w.call("PARENT", w.parent, "get_my_tuition", nil), AIToolPermissionDenied)
	// list_my_children cho biết quyền thanh toán.
	children := w.wantOK(w.call("PARENT", w.parent, "list_my_children", nil))["children"].([]map[string]interface{})
	if len(children) != 1 || children[0]["permissions"].(map[string]bool)["payments"] != true {
		t.Fatalf("list_my_children phải có quyền payments: %s", aiToolJSON(children))
	}
}

func TestAITools_Tuition_StudentSeesOnlyOwnOrders(t *testing.T) {
	w := newAIToolWorld(t)
	course := w.course(w.teacher, "Hoá 11", "published", 250000)
	due := time.Now().Add(24 * time.Hour)
	w.tuitionOrder(w.child, course, 250000, "pending", &due)
	w.tuitionOrder(w.child, course, 250000, "completed", nil)
	w.tuitionOrder(w.other, course, 999000, "pending", &due)

	out := w.wantOK(w.call("STUDENT", w.child, "get_my_tuition", nil))
	if out["unpaid_count"] != int64(1) || out["unpaid_total"] != 250000.0 || len(out["recent_paid"].([]map[string]interface{})) != 1 || out["pay_path"] != "/orders" {
		t.Fatalf("học phí học sinh sai: %s", aiToolJSON(out))
	}
	w.wantNoLeak(out, tuitionSecret, "999000", w.other.Email, w.child.Email, "40study.test")
	// Học sinh khác không có đơn nào của em này.
	empty := w.wantOK(w.call("STUDENT", w.user("s3", "STUDENT"), "get_my_tuition", nil))
	if empty["unpaid_count"] != int64(0) || len(empty["recent_paid"].([]map[string]interface{})) != 0 {
		t.Fatalf("học sinh không có đơn phải nhận rỗng: %s", aiToolJSON(empty))
	}
	if strings.Contains(aiToolJSON(empty), "Hoá 11") {
		t.Fatal("lộ đơn của người khác")
	}
}

// Tổng nợ phải cộng trên TOÀN BỘ đơn chưa đóng, kể cả khi danh sách bị cắt; danh sách cắt thì có cờ truncated.
func TestAITools_Tuition_UnpaidTotalCoversOrdersBeyondTheListCap(t *testing.T) {
	w := newAIToolWorld(t)
	w.link(false, false)
	course := w.course(w.teacher, "Sinh 12", "published", 10000)
	due := time.Now().Add(48 * time.Hour)
	lapsed := parentChildNow.Add(-24 * time.Hour)
	for i := 0; i < tuitionUnpaidLimit+5; i++ {
		w.tuitionOrder(w.child, course, 10000, "pending", &due)
	}
	w.tuitionOrder(w.child, course, 70000, "processing", &due)
	w.tuitionOrder(w.child, course, 999000, "pending", &lapsed) // quá hạn giữ đơn: không tính

	check := func(out map[string]interface{}) {
		t.Helper()
		if out["unpaid_count"] != int64(tuitionUnpaidLimit+6) || out["unpaid_total"] != 320000.0 || out["unpaid_total_text"] != "320.000đ" ||
			out["truncated"] != true || out["unpaid_listed"] != tuitionUnpaidLimit+1 {
			t.Fatalf("tổng nợ phải gồm cả đơn ngoài danh sách và có cờ truncated: %s", aiToolJSON(out))
		}
		if note, _ := out["ghi_chu"].(string); !strings.Contains(note, "chỉ là một phần") {
			t.Fatalf("ghi_chu phải nói danh sách chỉ là một phần: %q", note)
		}
		w.wantNoLeak(out, "999000")
	}
	check(w.wantOK(w.call("PARENT", w.parent, "get_child_tuition", map[string]interface{}{"child_id": w.child.ID.String()})))
	check(w.wantOK(w.call("STUDENT", w.child, "get_my_tuition", nil)))

	// Không bị cắt thì không có cờ.
	small := w.wantOK(w.call("STUDENT", w.other, "get_my_tuition", nil))
	if _, has := small["truncated"]; has || small["unpaid_count"] != int64(0) {
		t.Fatalf("không có đơn thì không có truncated: %s", aiToolJSON(small))
	}
}
