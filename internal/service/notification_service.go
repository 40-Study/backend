package service

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/socket"
	"study.com/v1/internal/utils"
)

type NotificationServiceInterface interface {
	GetNotifications(userID uuid.UUID, page, pageSize int) (*dto.NotificationListResponseDTO, error)
	GetUnreadCount(userID uuid.UUID) (int64, error)
	MarkAsRead(id, userID uuid.UUID) error
	MarkAllAsRead(userID uuid.UUID) error
	SendNotification(req dto.CreateNotificationDTO) error
	DeleteNotification(id, userID uuid.UUID) error
	GetSettings(userID uuid.UUID) (*dto.NotificationSettingsResponseDTO, error)
	UpdateSettings(userID uuid.UUID, req dto.UpdateNotificationSettingsDTO) (*dto.NotificationSettingsResponseDTO, error)
}

type NotificationService struct {
	repo     repository.NotificationRepositoryInterface
	notifier *socket.Notifier
}

func NewNotificationService(repo repository.NotificationRepositoryInterface, notifier *socket.Notifier) *NotificationService {
	return &NotificationService{repo: repo, notifier: notifier}
}

func (s *NotificationService) GetNotifications(userID uuid.UUID, page, pageSize int) (*dto.NotificationListResponseDTO, error) {
	if page < 1 {
		page = 1
	}
	pageSize = utils.ClampPageSize(pageSize, 20, 100)

	notifications, total, err := s.repo.GetByUserID(userID, page, pageSize)
	if err != nil {
		return nil, err
	}

	unreadCount, err := s.repo.GetUnreadCount(userID)
	if err != nil {
		return nil, err
	}

	dtos := make([]dto.NotificationResponseDTO, len(notifications))
	for i, n := range notifications {
		dtos[i] = mapNotificationToDTO(n)
	}

	return &dto.NotificationListResponseDTO{
		Notifications: dtos,
		Total:         total,
		UnreadCount:   unreadCount,
		Page:          page,
		PageSize:      pageSize,
	}, nil
}

func (s *NotificationService) GetUnreadCount(userID uuid.UUID) (int64, error) {
	return s.repo.GetUnreadCount(userID)
}

// ErrNotificationNotFound: thông báo không tồn tại HOẶC không thuộc người gọi (không phân biệt, để không dò được id). Handler trả 404.
var ErrNotificationNotFound = errors.New("notification not found")

func (s *NotificationService) MarkAsRead(id, userID uuid.UUID) error {
	return notificationNotFound(s.repo.MarkAsRead(id, userID))
}

func notificationNotFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotificationNotFound
	}
	return err
}

func (s *NotificationService) MarkAllAsRead(userID uuid.UUID) error {
	return s.repo.MarkAllAsRead(userID)
}

func (s *NotificationService) SendNotification(req dto.CreateNotificationDTO) error {
	notifications := make([]model.Notification, len(req.UserIDs))
	for i, uid := range req.UserIDs {
		notifications[i] = model.Notification{
			UserID:           uid,
			Title:            req.Title,
			Content:          req.Content,
			NotificationType: req.NotificationType,
			ReferenceType:    req.ReferenceType,
			ReferenceID:      req.ReferenceID,
		}
		if len(req.Data) > 0 {
			notifications[i].Data = datatypes.JSON(req.Data)
		}
	}

	if err := s.repo.CreateBatch(notifications); err != nil {
		return err
	}

	// Đẩy realtime qua WebSocket, trừ người đã tắt loại này trong cài đặt (bản ghi in-app vẫn được lưu ở trên).
	muted := s.pushMutedUsers(req.UserIDs, req.NotificationType)
	for _, n := range notifications {
		if muted[n.UserID] {
			continue
		}
		if len(n.Data) > 0 {
			// Lane BE-TRACK: loại có dữ liệu kèm đi thẳng payload đầy đủ; NotifyNewNotification giữ chữ ký cũ cho mọi caller khác.
			s.notifier.SendNotification(n.UserID, socket.NotificationPayload{ID: n.ID, Title: n.Title, Content: n.Content,
				NotificationType: n.NotificationType, ReferenceType: n.ReferenceType, ReferenceID: n.ReferenceID,
				CreatedAt: time.Now().UTC().Format(time.RFC3339), Data: json.RawMessage(n.Data)})
			continue
		}
		s.notifier.NotifyNewNotification(
			n.UserID,
			n.ID,
			n.Title,
			n.Content,
			n.NotificationType,
			n.ReferenceType,
			n.ReferenceID,
		)
	}

	return nil
}

func (s *NotificationService) DeleteNotification(id, userID uuid.UUID) error {
	return notificationNotFound(s.repo.Delete(id, userID))
}

// defaultNotificationSettings là giá trị mặc định của người chưa từng lưu cài đặt thông báo.
func defaultNotificationSettings(userID uuid.UUID) *model.NotificationSettings {
	return &model.NotificationSettings{
		UserID:               userID,
		EmailCourseUpdates:   true,
		EmailPromotions:      true,
		EmailRecommendations: true,
		PushCourseUpdates:    true,
		PushQuizReminders:    true,
		PushPromotions:       false,
		PushAchievements:     true,
		PushStreakReminders:  true,
		PushChildFocusAlerts: true,
	}
}

func (s *NotificationService) GetSettings(userID uuid.UUID) (*dto.NotificationSettingsResponseDTO, error) {
	settings, err := s.repo.GetSettingsByUserID(userID)
	if err != nil {
		return nil, err
	}
	if settings == nil {
		// F-22: GET không ghi. Chưa có dòng -> trả mặc định; dòng chỉ được tạo ở UpdateSettings (PUT).
		settings = defaultNotificationSettings(userID)
	}
	return mapSettingsToDTO(settings), nil
}

func (s *NotificationService) UpdateSettings(userID uuid.UUID, req dto.UpdateNotificationSettingsDTO) (*dto.NotificationSettingsResponseDTO, error) {
	settings, err := s.repo.GetSettingsByUserID(userID)
	if err != nil {
		return nil, err
	}
	if settings == nil {
		settings = defaultNotificationSettings(userID)
	}
	if req.EmailCourseUpdates != nil {
		settings.EmailCourseUpdates = *req.EmailCourseUpdates
	}
	if req.EmailPromotions != nil {
		settings.EmailPromotions = *req.EmailPromotions
	}
	if req.EmailRecommendations != nil {
		settings.EmailRecommendations = *req.EmailRecommendations
	}
	if req.PushCourseUpdates != nil {
		settings.PushCourseUpdates = *req.PushCourseUpdates
	}
	if req.PushQuizReminders != nil {
		settings.PushQuizReminders = *req.PushQuizReminders
	}
	if req.PushPromotions != nil {
		settings.PushPromotions = *req.PushPromotions
	}
	if req.PushAchievements != nil {
		settings.PushAchievements = *req.PushAchievements
	}
	if req.PushStreakReminders != nil {
		settings.PushStreakReminders = *req.PushStreakReminders
	}
	if req.PushChildFocusAlerts != nil {
		settings.PushChildFocusAlerts = *req.PushChildFocusAlerts
	}
	if err := s.repo.UpsertSettings(settings); err != nil {
		return nil, err
	}
	return mapSettingsToDTO(settings), nil
}

func mapSettingsToDTO(s *model.NotificationSettings) *dto.NotificationSettingsResponseDTO {
	return &dto.NotificationSettingsResponseDTO{
		EmailCourseUpdates:   s.EmailCourseUpdates,
		EmailPromotions:      s.EmailPromotions,
		EmailRecommendations: s.EmailRecommendations,
		PushCourseUpdates:    s.PushCourseUpdates,
		PushQuizReminders:    s.PushQuizReminders,
		PushPromotions:       s.PushPromotions,
		PushAchievements:     s.PushAchievements,
		PushStreakReminders:  s.PushStreakReminders,
		PushChildFocusAlerts: s.PushChildFocusAlerts,
	}
}

func mapNotificationToDTO(n model.Notification) dto.NotificationResponseDTO {
	return dto.NotificationResponseDTO{
		ID:               n.ID,
		Title:            n.Title,
		Content:          n.Content,
		NotificationType: n.NotificationType,
		ReferenceType:    n.ReferenceType,
		ReferenceID:      n.ReferenceID,
		Data:             json.RawMessage(n.Data),
		IsRead:           n.IsRead,
		ReadAt:           n.ReadAt,
		CreatedAt:        n.CreatedAt,
	}
}
