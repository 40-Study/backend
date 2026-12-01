package service

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// createMessage ghi tin; có attachments thì gắn tệp trong cùng transaction (ConversationService.SendMessage).
func (s *ConversationService) createMessage(ctx context.Context, msg *model.Message, senderID uuid.UUID, req dto.SendMessageRequest) error {
	if len(req.Attachments) == 0 {
		return s.messageRepo.Create(ctx, msg)
	}
	if s.attachments == nil {
		return ErrMessageAttachmentsUnavailable
	}
	ids := uniqueUUIDs(req.Attachments)
	if len(ids) > dto.MaxMessageAttachments {
		return ErrMessageAttachmentTooMany
	}
	err := s.attachments.repo.CreateMessageWithUploads(ctx, msg, senderID, ids, func(uploads []model.MessageUpload) {
		if req.Type == "" {
			msg.Type = messageTypeForUploads(uploads)
		}
	})
	switch {
	case errors.Is(err, repository.ErrMessageUploadNotFound):
		return ErrMessageAttachmentNotFound
	case errors.Is(err, repository.ErrMessageUploadAlreadyAttached):
		return ErrMessageAttachmentUsed
	}
	return err
}

func uniqueUUIDs(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]bool, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
