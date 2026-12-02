package service

// order_completion_events.go — ai được báo khi một đơn hoàn tất, và báo gì. Một nguồn cho cả đơn trả tiền
// (PaymentService.notifyOrderCompleted, sau đối soát) lẫn đơn 0đ phụ huynh mua cho con (OrderService.createOrder),
// cùng đi qua PaymentCompletionNotifier (socket payment_status + thông báo in-app payment_success realtime).
//
// Mỗi người nhận đúng MỘT thông báo:
//   - đơn tự mua: chủ đơn + phụ huynh đã cấp mã trả hộ (nếu có), cùng một câu;
//   - đơn phụ huynh mua cho con (buyer_id khác user_id): con nhận "Phụ huynh đã mua khoá học cho bạn"; phụ huynh đặt đơn
//     và phụ huynh đã cấp mã (nếu là người khác) nhận "Thanh toán thành công" kèm data {order_id, child_id, parent_id}.

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// orderCompletionEvents: payer = phụ huynh đã cấp mã trả hộ (uuid.Nil nếu không có).
func orderCompletionEvents(db *gorm.DB, order *model.Order, payer uuid.UUID, paidAt time.Time) []PaymentCompleted {
	label := order.OrderNumber
	if label == "" {
		label = order.ID.String()
	}
	base := PaymentCompleted{Kind: PaymentKindOrder, ReferenceID: order.ID, Amount: order.TotalAmount, PaidAt: paidAt}

	if !order.BoughtForSomeoneElse() {
		ev := base
		ev.Recipients = []uuid.UUID{order.UserID, payer}
		ev.Title = "Thanh toán thành công"
		ev.Content = fmt.Sprintf("Đơn hàng %s đã nhận %s. Khoá học đã sẵn sàng trong mục Khoá học của tôi.", label, formatVND(order.TotalAmount))
		return []PaymentCompleted{ev}
	}

	courses, parentName, childName := orderCompletionNames(db, order)
	data, _ := json.Marshal(map[string]any{"order_id": order.ID, "child_id": order.UserID, "parent_id": order.BuyerID})

	child := base
	child.Recipients = []uuid.UUID{order.UserID}
	child.Title = "Phụ huynh đã mua khoá học cho bạn"
	child.Content = fmt.Sprintf("%s đã mua khoá học %s cho bạn. Bạn đã được ghi danh vào khoá học.", parentName, courses)
	child.Data = data

	parents := base
	parents.Recipients = []uuid.UUID{order.BuyerID}
	if payer != order.UserID { // con tự cấp mã thì con đã có thông báo của mình
		parents.Recipients = append(parents.Recipients, payer)
	}
	parents.Title = "Thanh toán thành công"
	parents.Content = fmt.Sprintf("Đơn %s đã thanh toán xong. %s đã được ghi danh vào khoá học %s.", label, childName, courses)
	parents.Data = data
	return []PaymentCompleted{child, parents}
}

// orderCompletionNames: tên khoá trong đơn, tên phụ huynh đặt đơn, tên con. Lỗi đọc chỉ làm câu chung chung hơn.
func orderCompletionNames(db *gorm.DB, order *model.Order) (courses, parentName, childName string) {
	courses, parentName, childName = "đã chọn", "Phụ huynh", "Con"
	if db == nil {
		return
	}
	var titles []string
	if err := db.Table("order_items oi").Joins("JOIN courses c ON c.id = oi.course_id").
		Where("oi.order_id = ?", order.ID).Order("c.title").Pluck("c.title", &titles).Error; err != nil {
		log.Printf("[ParentPurchase] đơn %s: đọc tên khoá cho thông báo: %v", order.ID, err)
	} else if len(titles) > 0 {
		courses = strings.Join(titles, ", ")
	}
	if name, err := displayNameOf(db, order.BuyerID); err == nil {
		parentName = name
	}
	if name, err := displayNameOf(db, order.UserID); err == nil {
		childName = name
	}
	return
}
