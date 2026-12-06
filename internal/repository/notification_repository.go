package repository

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

type NotificationRepositoryInterface interface {
	GetByUserID(userID uuid.UUID, page, pageSize int) ([]model.Notification, int64, error)
	GetUnreadCount(userID uuid.UUID) (int64, error)
	MarkAsRead(id, userID uuid.UUID) error
	MarkAllAsRead(userID uuid.UUID) error
	Create(notification *model.Notification) error
	CreateBatch(notifications []model.Notification) error
	Delete(id, userID uuid.UUID) error
	GetSettingsByUserID(userID uuid.UUID) (*model.NotificationSettings, error)
	GetSettingsByUserIDs(userIDs []uuid.UUID) ([]model.NotificationSettings, error)
	UpsertSettings(settings *model.NotificationSettings) error
}

type NotificationRepository struct {
	db *gorm.DB
}

func NewNotificationRepository(db *gorm.DB) *NotificationRepository {
	return &NotificationRepository{db: db}
}

func (r *NotificationRepository) GetByUserID(userID uuid.UUID, page, pageSize int) ([]model.Notification, int64, error) {
	var notifications []model.Notification
	var total int64

	query := r.db.Model(&model.Notification{}).Where("user_id = ?", userID)

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * pageSize
	err := query.Order("created_at DESC").Offset(offset).Limit(pageSize).Find(&notifications).Error
	return notifications, total, err
}

func (r *NotificationRepository) GetUnreadCount(userID uuid.UUID) (int64, error) {
	var count int64
	err := r.db.Model(&model.Notification{}).
		Where("user_id = ? AND is_read = false", userID).
		Count(&count).Error
	return count, err
}

// MarkAsRead trả gorm.ErrRecordNotFound khi không có thông báo nào của userID với id này (không tồn tại hoặc của
// người khác: hai trường hợp không phân biệt được), để handler trả 404 thay vì 200 giả.
func (r *NotificationRepository) MarkAsRead(id, userID uuid.UUID) error {
	now := time.Now()
	res := r.db.Model(&model.Notification{}).
		Where("id = ? AND user_id = ?", id, userID).
		Updates(map[string]interface{}{"is_read": true, "read_at": now})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *NotificationRepository) MarkAllAsRead(userID uuid.UUID) error {
	now := time.Now()
	return r.db.Model(&model.Notification{}).
		Where("user_id = ? AND is_read = false", userID).
		Updates(map[string]interface{}{"is_read": true, "read_at": now}).Error
}

func (r *NotificationRepository) Create(notification *model.Notification) error {
	return r.db.Create(notification).Error
}

func (r *NotificationRepository) CreateBatch(notifications []model.Notification) error {
	return r.db.Create(&notifications).Error
}

// DeleteResolvedFriendRequestNotices xoá thông báo "lời mời kết bạn" đã hết hiệu lực (model.ResolvedFriendRequestNoticeSQL)
// của các user cho trước; không truyền user nào thì quét toàn bảng (bước sửa một lần ở package database dùng SQL
// chung, không gọi hàm này). Gọi sau khi lời mời bị huỷ/từ chối/chấp nhận/chặn để người nhận không còn thấy thông
// báo dẫn tới tab Lời mời trống (QA hồi quy A-14).
func (r *NotificationRepository) DeleteResolvedFriendRequestNotices(userIDs ...uuid.UUID) error {
	q := r.db.Where(model.ResolvedFriendRequestNoticeSQL)
	if len(userIDs) > 0 {
		q = q.Where("user_id IN ?", userIDs)
	}
	return q.Delete(&model.Notification{}).Error
}

// DeleteChildAttendanceNotices xoá thông báo child_absent/child_late đã gửi phụ huynh cho buổi sessionID của học sinh childID
// (notifications.data ghi child_id và session_id). Gọi khi điểm danh được sửa khỏi vắng/muộn để phụ huynh không còn thấy
// thông báo sai.
func (r *NotificationRepository) DeleteChildAttendanceNotices(childID, sessionID uuid.UUID) error {
	return r.db.Where("notification_type IN ? AND data->>'child_id' = ? AND data->>'session_id' = ?",
		[]string{model.NotificationTypeChildAbsent, model.NotificationTypeChildLate}, childID.String(), sessionID.String()).
		Delete(&model.Notification{}).Error
}

// UpsertConversationMessageNotice ghi thông báo new_message của hội thoại convID cho userID: đã có thông báo CHƯA ĐỌC của hội
// thoại đó thì cập nhật nội dung, đưa lên đầu (created_at = now) và tăng data.message_count; chưa có thì tạo mới. data là
// JSON object (không gồm message_count).
func (r *NotificationRepository) UpsertConversationMessageNotice(userID, convID uuid.UUID, title, content string, data []byte) error {
	// Một câu INSERT ... ON CONFLICT trên index một phần uq_notifications_new_message_unread (database/migrations.go): hai tin
	// tới cùng lúc cũng chỉ còn một dòng chưa đọc.
	return r.db.Exec(`INSERT INTO notifications (user_id, title, content, notification_type, reference_type, reference_id, data, created_at)
		VALUES (?, ?, ?, ?, 'conversation', ?, CAST(? AS jsonb) || jsonb_build_object('message_count', 1), NOW())
		ON CONFLICT (user_id, reference_id) WHERE notification_type = 'new_message' AND is_read = false
		DO UPDATE SET title = EXCLUDED.title, content = EXCLUDED.content, created_at = NOW(),
			data = EXCLUDED.data || jsonb_build_object('message_count', COALESCE((notifications.data->>'message_count')::int, 1) + 1)`,
		userID, title, content, model.NotificationTypeNewMessage, convID, string(data)).Error
}

// MarkConversationMessageNoticesRead đánh dấu đã đọc thông báo new_message của hội thoại convID (người dùng đã mở hội thoại).
func (r *NotificationRepository) MarkConversationMessageNoticesRead(userID, convID uuid.UUID) error {
	return r.db.Model(&model.Notification{}).
		Where("user_id = ? AND notification_type = ? AND reference_type = 'conversation' AND reference_id = ? AND is_read = false",
			userID, model.NotificationTypeNewMessage, convID).
		Updates(map[string]any{"is_read": true, "read_at": time.Now()}).Error
}

// Delete chỉ xoá thông báo của chính userID; 0 dòng bị xoá (không tồn tại hoặc của người khác) trả gorm.ErrRecordNotFound.
func (r *NotificationRepository) Delete(id, userID uuid.UUID) error {
	res := r.db.Where("id = ? AND user_id = ?", id, userID).Delete(&model.Notification{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *NotificationRepository) GetSettingsByUserID(userID uuid.UUID) (*model.NotificationSettings, error) {
	var settings model.NotificationSettings
	err := r.db.Where("user_id = ?", userID).First(&settings).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &settings, nil
}

// GetSettingsByUserIDs trả các dòng cài đặt đã lưu của nhóm user; user chưa lưu bao giờ không có dòng (dùng mặc định).
func (r *NotificationRepository) GetSettingsByUserIDs(userIDs []uuid.UUID) ([]model.NotificationSettings, error) {
	var rows []model.NotificationSettings
	if len(userIDs) == 0 {
		return rows, nil
	}
	err := r.db.Where("user_id IN ?", userIDs).Find(&rows).Error
	return rows, err
}

// UpsertSettings lưu cài đặt thông báo. Dòng đã có: Save ghi đủ mọi cột kể cả false. Dòng mới: các cột bool có
// default:true nên INSERT của GORM thay false (zero value) bằng giá trị mặc định và ghi đè cả struct; vì vậy ghi lại
// các cột cài đặt ngay sau INSERT (cùng transaction) rồi trả struct về đúng giá trị người dùng chọn.
func (r *NotificationRepository) UpsertSettings(settings *model.NotificationSettings) error {
	if settings.ID != uuid.Nil {
		return r.db.Save(settings).Error
	}
	prefs := *settings
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(settings).Error; err != nil {
			return err
		}
		if err := tx.Model(settings).Updates(map[string]interface{}{
			"email_course_updates":    prefs.EmailCourseUpdates,
			"email_promotions":        prefs.EmailPromotions,
			"email_recommendations":   prefs.EmailRecommendations,
			"push_course_updates":     prefs.PushCourseUpdates,
			"push_quiz_reminders":     prefs.PushQuizReminders,
			"push_promotions":         prefs.PushPromotions,
			"push_achievements":       prefs.PushAchievements,
			"push_streak_reminders":   prefs.PushStreakReminders,
			"push_child_focus_alerts": prefs.PushChildFocusAlerts,
		}).Error; err != nil {
			return err
		}
		prefs.BaseModel = settings.BaseModel
		*settings = prefs
		return nil
	})
}
