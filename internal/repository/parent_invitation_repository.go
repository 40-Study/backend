package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

type ParentInvitationRepository struct {
	db *gorm.DB
}

type ParentInvitationRepositoryInterface interface {
	Create(ctx context.Context, invitation *model.ParentInvitation) error                                                 // tạo lời mời
	FindByID(ctx context.Context, id uuid.UUID) (*model.ParentInvitation, error)                                          // tìm lời mời theo ID
	FindByTokenHash(ctx context.Context, tokenHash string) (*model.ParentInvitation, error)                               // tìm lời mời theo token hash (khi click link trong email)
	FindPendingByStudentAndEmail(ctx context.Context, studentID uuid.UUID, email string) (*model.ParentInvitation, error) // tìm lời mời đang chờ theo học sinh và email
	FindPendingByInviteeUserID(ctx context.Context, userID uuid.UUID) ([]model.ParentInvitation, error)                   // tìm lời mời đang chờ theo ID người được mời
	FindByStudentUserID(ctx context.Context, studentID uuid.UUID) ([]model.ParentInvitation, error)                       // tìm lời mời theo ID học sinh
	FindInvitedByEmail(ctx context.Context, email string) ([]model.ParentInvitation, error)                               // tìm lời mời đã gửi theo email
	UpdateStatus(ctx context.Context, id uuid.UUID, status string, respondedAt *time.Time) error                          // cập nhật trạng thái lời mời
	UpdateInviteeUserID(ctx context.Context, id uuid.UUID, userID uuid.UUID) error                                        // cập nhật ID người được mời
	ExpireOldInvitations(ctx context.Context) (int64, error)

	// Theo dõi gửi email lời mời (worker RabbitMQ).
	BeginEmailAttempt(ctx context.Context, id uuid.UUID, lease time.Duration) (attempts int, claimed bool, err error) // +1 lần thử và thuê lời mời trong `lease` nếu còn cần gửi
	MarkEmailSent(ctx context.Context, id uuid.UUID) error
	ScheduleEmailRetry(ctx context.Context, id uuid.UUID, reason string, delay time.Duration) error
	ReleaseEmailLease(ctx context.Context, id uuid.UUID, reason string) error
	MarkEmailFailed(ctx context.Context, id uuid.UUID, reason string) error
}

func NewParentInvitationRepository(db *gorm.DB) ParentInvitationRepositoryInterface {
	return &ParentInvitationRepository{db: db}
}

func (r *ParentInvitationRepository) Create(ctx context.Context, invitation *model.ParentInvitation) error {
	return r.db.WithContext(ctx).Create(invitation).Error
}

func (r *ParentInvitationRepository) FindByID(ctx context.Context, id uuid.UUID) (*model.ParentInvitation, error) {
	var invitation model.ParentInvitation
	err := r.db.WithContext(ctx).First(&invitation, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &invitation, nil
}

func (r *ParentInvitationRepository) FindByTokenHash(ctx context.Context, tokenHash string) (*model.ParentInvitation, error) {
	var invitation model.ParentInvitation
	err := r.db.WithContext(ctx).Preload("Student").First(&invitation, "token_hash = ?", tokenHash).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &invitation, nil
}

func (r *ParentInvitationRepository) FindPendingByStudentAndEmail(ctx context.Context, studentID uuid.UUID, email string) (*model.ParentInvitation, error) {
	var invitation model.ParentInvitation
	// chỉ tìm lời mời là "invited" hoặc "pending"
	// invited : đã gửi lời mời, chưa biết người nhận đã xem hay chưa
	// pending : người nhận đã xem lời mời nhưng chưa phản hồi (chấp nhận hay từ chối)
	err := r.db.WithContext(ctx).Where("student_user_id = ? AND invitee_email = ? AND status IN ?", studentID, email, []string{model.ParentInvitationStatusInvited, model.ParentInvitationStatusPending}).First(&invitation).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil // Chưa có lời mời nào → bình thường
		}
		return nil, err
	}
	return &invitation, nil
}

func (r *ParentInvitationRepository) FindPendingByInviteeUserID(ctx context.Context, userID uuid.UUID) ([]model.ParentInvitation, error) {
	var invitations []model.ParentInvitation
	// Lời mời quá expires_at không còn phản hồi được (RespondToInvitation từ chối) nên không đưa vào danh sách chờ; kèm học viên
	// đã mời để client biết lời mời của con nào.
	err := r.db.WithContext(ctx).Preload("Student").
		Where("invitee_user_id = ? AND status IN ? AND expires_at > ?", userID, []string{model.ParentInvitationStatusInvited, model.ParentInvitationStatusPending}, time.Now()).
		Order("created_at DESC").Find(&invitations).Error
	return invitations, err
}

func (r *ParentInvitationRepository) FindByStudentUserID(ctx context.Context, studentID uuid.UUID) ([]model.ParentInvitation, error) {
	var invitations []model.ParentInvitation
	err := r.db.WithContext(ctx).Where("student_user_id = ?", studentID).Find(&invitations).Error
	return invitations, err
}

func (r *ParentInvitationRepository) FindInvitedByEmail(ctx context.Context, email string) ([]model.ParentInvitation, error) {
	var invitations []model.ParentInvitation
	// LOW-4 (review 261129): lời mời tạo trước khi chuẩn hoá email (parent_invitation_service) còn lưu chữ hoa/thường lẫn
	// lộn; so lower() hai phía để chúng vẫn liên kết được với tài khoản có email đã chuẩn hoá.
	err := r.db.WithContext(ctx).Where("lower(invitee_email) = lower(?) AND status IN ?", email, []string{model.ParentInvitationStatusInvited, model.ParentInvitationStatusPending}).Find(&invitations).Error
	return invitations, err
}

func (r *ParentInvitationRepository) UpdateStatus(ctx context.Context, id uuid.UUID, status string, respondedAt *time.Time) error {
	return r.db.WithContext(ctx).Model(&model.ParentInvitation{}).Where("id = ?", id).Updates(map[string]interface{}{
		"status":       status,
		"responded_at": respondedAt,
	}).Error
}

func (r *ParentInvitationRepository) UpdateInviteeUserID(ctx context.Context, id uuid.UUID, userID uuid.UUID) error {
	return r.db.WithContext(ctx).Model(&model.ParentInvitation{}).Where("id = ?", id).Update("invitee_user_id", userID).Error
}

func (r *ParentInvitationRepository) ExpireOldInvitations(ctx context.Context) (int64, error) {
	// chỉ sửa những lời mời có status là "invited" hoặc "pending" và đã hết hạn (expires_at < now), chuyển sang status "expired"
	result := r.db.WithContext(ctx).Model(&model.ParentInvitation{}).Where("expires_at < ? AND status IN ?", time.Now(), []string{model.ParentInvitationStatusInvited, model.ParentInvitationStatusPending}).Updates(map[string]interface{}{
		"status": model.ParentInvitationStatusExpired,
	})
	return result.RowsAffected, result.Error
}

// emailClaimClockTolerance: bản retry từ delay queue có thể tới sớm hơn email_next_attempt_at vài giây (đồng hồ broker và
// DB lệch nhau); không có dung sai này bản retry hợp lệ sẽ bị coi là bản trùng và rơi mất.
const emailClaimClockTolerance = "5 seconds"

// BeginEmailAttempt tăng số lần thử và trả về số lần mới, đồng thời đặt email_next_attempt_at = now + lease: một "hợp
// đồng thuê" để bản message trùng/redeliver tới trong lúc bản đầu còn đang gửi không claim được. Chỉ claim khi email
// chưa gửi/chưa hỏng, lời mời còn hiệu lực (không bị huỷ/hết hạn/đã phản hồi) và không còn hợp đồng thuê. claimed=false
// -> bỏ qua message. Mốc thời gian dùng đồng hồ DB.
func (r *ParentInvitationRepository) BeginEmailAttempt(ctx context.Context, id uuid.UUID, lease time.Duration) (int, bool, error) {
	var attempts []int
	err := r.db.WithContext(ctx).Raw(
		`UPDATE parent_invitations
		 SET email_attempts = email_attempts + 1,
		     email_next_attempt_at = now() + make_interval(secs => ?),
		     updated_at = now()
		 WHERE id = ? AND email_status = ? AND status IN ?
		   AND (email_next_attempt_at IS NULL OR email_next_attempt_at <= now() + interval '`+emailClaimClockTolerance+`')
		 RETURNING email_attempts`,
		lease.Seconds(), id, model.InvitationEmailStatusPending, []string{model.ParentInvitationStatusInvited, model.ParentInvitationStatusPending},
	).Scan(&attempts).Error
	if err != nil || len(attempts) == 0 {
		return 0, false, err
	}
	return attempts[0], true, nil
}

func (r *ParentInvitationRepository) MarkEmailSent(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).Model(&model.ParentInvitation{}).Where("id = ?", id).Updates(map[string]interface{}{
		"email_status":          model.InvitationEmailStatusSent,
		"email_next_attempt_at": nil,
		"email_last_error":      nil,
	}).Error
}

// ScheduleEmailRetry ghi lần thử kế tiếp = now (DB) + delay; trong khoảng đó mọi bản trùng bị chặn bởi hợp đồng thuê.
func (r *ParentInvitationRepository) ScheduleEmailRetry(ctx context.Context, id uuid.UUID, reason string, delay time.Duration) error {
	return r.db.WithContext(ctx).Model(&model.ParentInvitation{}).Where("id = ?", id).Updates(map[string]interface{}{
		"email_next_attempt_at": gorm.Expr("now() + make_interval(secs => ?)", delay.Seconds()),
		"email_last_error":      reason,
	}).Error
}

// ReleaseEmailLease nhả hợp đồng thuê để message được requeue claim lại ngay (số lần thử đã tăng nên vẫn bị chặn trên).
func (r *ParentInvitationRepository) ReleaseEmailLease(ctx context.Context, id uuid.UUID, reason string) error {
	return r.db.WithContext(ctx).Model(&model.ParentInvitation{}).Where("id = ? AND email_status = ?", id, model.InvitationEmailStatusPending).Updates(map[string]interface{}{
		"email_next_attempt_at": nil,
		"email_last_error":      reason,
	}).Error
}

func (r *ParentInvitationRepository) MarkEmailFailed(ctx context.Context, id uuid.UUID, reason string) error {
	return r.db.WithContext(ctx).Model(&model.ParentInvitation{}).Where("id = ? AND email_status = ?", id, model.InvitationEmailStatusPending).Updates(map[string]interface{}{
		"email_status":          model.InvitationEmailStatusFailed,
		"email_next_attempt_at": nil,
		"email_last_error":      reason,
	}).Error
}
