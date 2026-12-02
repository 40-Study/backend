package service

// Thông báo in-app của phí sàn cho đối tác.

import (
	"context"
	"log"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// platformFeeRecipients: giảng viên (chính user) hoặc mọi chủ (ORG_OWNER) của tổ chức.
func (s *PlatformFeeService) platformFeeRecipients(ctx context.Context, sub *model.PlatformSubscription) []uuid.UUID {
	if sub.OwnerType == model.PlatformFeeTargetTeacher {
		return []uuid.UUID{sub.OwnerID}
	}
	ids, err := s.repo.OrgOwnerUserIDs(ctx, sub.OwnerID)
	if err != nil {
		log.Printf("[PLATFORM-FEE] tra chủ tổ chức %s lỗi: %v", sub.OwnerID, err)
	}
	return ids
}

func (s *PlatformFeeService) notifyOwner(ctx context.Context, sub *model.PlatformSubscription, title, content string) {
	s.notifyOwnerTyped(ctx, sub, "system", title, content, nil)
}

// notifyOwnerTyped gửi thông báo in-app cho đối tác. Lỗi chỉ ghi log: thông báo hỏng không được đổi kết quả thanh toán.
func (s *PlatformFeeService) notifyOwnerTyped(ctx context.Context, sub *model.PlatformSubscription, notificationType, title, content string, invoiceID *uuid.UUID) {
	if s.notifications == nil || sub == nil {
		return
	}
	recipients := s.platformFeeRecipients(ctx, sub)
	if len(recipients) == 0 {
		return
	}
	refType, refID := "platform_subscription", sub.ID
	if invoiceID != nil {
		refType, refID = model.BankTransactionReferencePlatformInvoice, *invoiceID
	}
	if err := s.notifications.SendNotification(dto.CreateNotificationDTO{Title: title, Content: content,
		NotificationType: notificationType, ReferenceType: &refType, ReferenceID: &refID, UserIDs: recipients}); err != nil {
		log.Printf("[PLATFORM-FEE] gửi thông báo cho đăng ký %s lỗi: %v", sub.ID, err)
	}
}

func platformFeePeriodLabel(period string) string {
	switch period {
	case model.PlatformFeePeriodQuarterly:
		return "1 quý"
	case model.PlatformFeePeriodYearly:
		return "1 năm"
	}
	return "1 tháng"
}
