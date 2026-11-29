package service

import (
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// parentPayerHistoryStatus: dòng order_status_histories đánh dấu phụ huynh là người trả đơn (Actor = id phụ huynh).
// Cùng mẫu dòng đánh dấu late_refund_done (payment_service.go): to_status là marker riêng, không phải trạng thái đơn,
// nên các truy vấn lọc theo to_status cụ thể (cancelled, payment_after_expiry...) không bị ảnh hưởng.
//
// Ghi khi phụ huynh (a) là người CẤP mã chuyển khoản (đơn đang pending lúc gọi payment-intent) hoặc (b) bấm "Tôi đã
// chuyển khoản". Mỗi đơn chỉ có một mã chuyển khoản trong đời (pending -> processing một lần), nên người cấp mã/báo
// chuyển khoản là tín hiệu tốt nhất hệ thống có về người chuyển tiền. Không có dòng này thì biên lai KHÔNG ghi ai là
// người trả, chỉ ghi người tải biên lai.
const parentPayerHistoryStatus = "parent_payer"

// recordParentPayer ghi marker một lần cho mỗi (đơn, phụ huynh). Lỗi chỉ log: tiền và đơn không phụ thuộc vào nó, chỉ
// biên lai mất thông tin người trả (rơi về "Người tải biên lai").
func recordParentPayer(history repository.OrderStatusHistoryRepositoryInterface, orderID, parentID uuid.UUID, orderStatus, how string) {
	if history == nil {
		return
	}
	if _, found, err := parentPayerOf(history, orderID, &parentID); err != nil || found {
		if err != nil {
			log.Printf("[ParentTuition] đọc người trả đơn %s: %v", orderID, err)
		}
		return
	}
	actor := parentID.String()
	row := &model.OrderStatusHistory{
		ID: uuid.New(), CreatedAt: time.Now(), OrderID: orderID, FromStatus: orderStatus, ToStatus: parentPayerHistoryStatus,
		Reason: fmt.Sprintf("Parent %s %s on behalf of the student", parentID, how), Actor: &actor,
	}
	if err := history.Create(row); err != nil {
		log.Printf("[ParentTuition] ghi người trả đơn %s: %v", orderID, err)
	}
}

// parentPayerOf trả phụ huynh được ghi là người trả đơn (dòng sớm nhất). only != nil: chỉ tìm đúng phụ huynh đó.
func parentPayerOf(history repository.OrderStatusHistoryRepositoryInterface, orderID uuid.UUID, only *uuid.UUID) (uuid.UUID, bool, error) {
	if history == nil {
		return uuid.Nil, false, nil
	}
	rows, err := history.GetByOrderID(orderID)
	if err != nil {
		return uuid.Nil, false, err
	}
	var payer uuid.UUID
	var at time.Time
	found := false
	for _, r := range rows {
		if r.ToStatus != parentPayerHistoryStatus || r.Actor == nil {
			continue
		}
		id, err := uuid.Parse(*r.Actor)
		if err != nil || (only != nil && id != *only) {
			continue
		}
		if !found || r.CreatedAt.Before(at) {
			payer, at, found = id, r.CreatedAt, true
		}
	}
	return payer, found, nil
}
