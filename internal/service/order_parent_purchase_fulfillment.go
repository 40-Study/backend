package service

// order_parent_purchase_fulfillment.go — bước thêm khi ghi danh một đơn phụ huynh mua cho con (buyer_id khác user_id).
// Chạy trong completeOrderFulfillment, tức CÙNG transaction ghi danh ở mọi đường hoàn tất (đơn 0đ lúc tạo, khớp tiền
// ngân hàng, đối soát), nên không phải sửa từng đường.
//
// Liên kết được kiểm lại ở đây (lúc ghi danh), sau lần kiểm lúc tạo đơn và lúc cấp mã chuyển khoản. Tiền đã về thì
// KHÔNG từ chối ghi danh: người học vẫn là con, và đơn completed không ghi danh sẽ thành tiền treo không ai thấy. Thay
// vào đó ghi dòng lịch sử buyer_link_inactive để admin thấy đơn được trả khi liên kết đã gỡ.
//
// Thông báo (con: "phụ huynh đã mua khoá X cho bạn", phụ huynh: "thanh toán thành công") ghi trong SAVEPOINT: lỗi
// thông báo không được làm hỏng transaction ghi danh.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// buyerLinkInactiveStatus: marker trong order_status_histories (như parent_payer, không phải trạng thái đơn).
const buyerLinkInactiveStatus = "buyer_link_inactive"

func parentPurchaseFulfilled(ctx context.Context, tx *gorm.DB, order *model.Order, items []model.OrderItem) {
	if tx == nil || !order.BoughtForSomeoneElse() {
		return
	}
	db := tx.WithContext(ctx)

	// Kiểm liên kết cũng trong SAVEPOINT: lỗi SQL ở đây (ctx huỷ, lock timeout) không được làm hỏng transaction ghi danh.
	withSavepoint(db, "parent_purchase_link_check", func(sp *gorm.DB) error {
		var active int64
		if err := sp.Model(&model.ParentStudentRelation{}).
			Where("parent_user_id = ? AND student_user_id = ? AND status = ?", order.BuyerID, order.UserID, model.ParentStudentStatusActive).
			Count(&active).Error; err != nil {
			return fmt.Errorf("check parent link: %w", err)
		}
		if active > 0 {
			return nil
		}
		log.Printf("[ParentPurchase] đơn %s: liên kết phụ huynh %s - con %s không còn active lúc ghi danh", order.ID, order.BuyerID, order.UserID)
		actor := order.BuyerID.String()
		return sp.Create(&model.OrderStatusHistory{
			ID: uuid.New(), CreatedAt: time.Now(), OrderID: order.ID, FromStatus: order.Status, ToStatus: buyerLinkInactiveStatus,
			Reason: "Parent-child link was no longer active when the paid order was fulfilled", Actor: &actor,
		}).Error
	})

	withSavepoint(db, "parent_purchase_notify", func(sp *gorm.DB) error {
		return createParentPurchaseNotifications(sp, order, items)
	})
}

func createParentPurchaseNotifications(db *gorm.DB, order *model.Order, items []model.OrderItem) error {
	courseIDs := make([]uuid.UUID, 0, len(items))
	for _, it := range items {
		courseIDs = append(courseIDs, it.CourseID)
	}
	var titles []string
	if err := db.Model(&model.Course{}).Unscoped().Where("id IN ?", courseIDs).Order("title").Pluck("title", &titles).Error; err != nil {
		return fmt.Errorf("course titles: %w", err)
	}
	courses := strings.Join(titles, ", ")
	parentName, err := displayNameOf(db, order.BuyerID)
	if err != nil {
		return err
	}
	childName, err := displayNameOf(db, order.UserID)
	if err != nil {
		return err
	}

	refType := "order"
	data, _ := json.Marshal(map[string]any{"order_id": order.ID, "child_id": order.UserID, "parent_id": order.BuyerID})
	rows := []model.Notification{
		{
			ID: uuid.New(), CreatedAt: time.Now(), UserID: order.UserID, NotificationType: "payment_success",
			Title:         "Phụ huynh đã mua khoá học cho bạn",
			Content:       fmt.Sprintf("%s đã mua khoá học %s cho bạn. Bạn đã được ghi danh vào khoá học.", parentName, courses),
			ReferenceType: &refType, ReferenceID: &order.ID, Data: datatypes.JSON(data),
		},
		{
			ID: uuid.New(), CreatedAt: time.Now(), UserID: order.BuyerID, NotificationType: "payment_success",
			Title:         "Thanh toán thành công",
			Content:       fmt.Sprintf("Đơn %s đã thanh toán xong. %s đã được ghi danh vào khoá học %s.", order.OrderNumber, childName, courses),
			ReferenceType: &refType, ReferenceID: &order.ID, Data: datatypes.JSON(data),
		},
	}
	return db.Create(&rows).Error
}

// displayNameOf: full_name, không có thì user_name. Tài khoản đã xoá mềm vẫn đọc được.
func displayNameOf(db *gorm.DB, userID uuid.UUID) (string, error) {
	var u model.User
	if err := db.Unscoped().Select("id", "full_name", "user_name").First(&u, "id = ?", userID).Error; err != nil {
		return "", fmt.Errorf("user name %s: %w", userID, err)
	}
	if u.FullName != nil && strings.TrimSpace(*u.FullName) != "" {
		return strings.TrimSpace(*u.FullName), nil
	}
	return u.UserName, nil
}

// withSavepoint chạy fn trong SAVEPOINT của transaction đang mở; lỗi thì quay lui riêng phần đó và chỉ log, phần còn
// lại của transaction (ghi danh) không bị huỷ.
func withSavepoint(tx *gorm.DB, name string, fn func(*gorm.DB) error) {
	if err := tx.SavePoint(name).Error; err != nil {
		log.Printf("[ParentPurchase] savepoint %s: %v", name, err)
		return
	}
	if err := fn(tx); err != nil {
		log.Printf("[ParentPurchase] %s lỗi, bỏ qua (không ảnh hưởng ghi danh): %v", name, err)
		if rerr := tx.RollbackTo(name).Error; rerr != nil {
			log.Printf("[ParentPurchase] rollback savepoint %s: %v", name, rerr)
		}
	}
}
