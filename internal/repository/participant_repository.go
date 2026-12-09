package repository

import (
	"context"
	"errors"
	"log"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

type ParticipantRepositoryInterface interface {
	Create(ctx context.Context, participant *model.Participant) error
	CreateIfAbsent(ctx context.Context, participant *model.Participant) (bool, error)
	GetByID(ctx context.Context, id uuid.UUID) (*model.Participant, error)
	GetBySessionAndUser(ctx context.Context, sessionID, userID uuid.UUID) (*model.Participant, error)
	GetBySession(ctx context.Context, sessionID uuid.UUID, page, pageSize int) ([]model.Participant, int64, error)
	GetActiveBySession(ctx context.Context, sessionID uuid.UUID) ([]model.Participant, error)
	Update(ctx context.Context, participant *model.Participant) error
	UpdateRole(ctx context.Context, id uuid.UUID, role model.ParticipantRole) (bool, error)
	SetLeft(ctx context.Context, id uuid.UUID) error
	SetRejoined(ctx context.Context, id uuid.UUID) (bool, error)
	MarkKicked(ctx context.Context, id uuid.UUID) error
	Delete(ctx context.Context, id uuid.UUID) error
	CountBySession(ctx context.Context, sessionID uuid.UUID) (int64, error)
	CountActiveBySession(ctx context.Context, sessionID uuid.UUID) (int64, error)
	FindActiveByParentAndStudent(ctx context.Context, parentID, studentID uuid.UUID) (*model.ParentStudentRelation, error) // tự động hết hạn lời mời cũ (status chuyển sang "expired")
	CountActiveByStudentID(ctx context.Context, studentID uuid.UUID) (int64, error)
}

type ParticipantRepository struct {
	db *gorm.DB
}

func NewParticipantRepository(db *gorm.DB) *ParticipantRepository {
	return &ParticipantRepository{db: db}
}

func (r *ParticipantRepository) Create(ctx context.Context, participant *model.Participant) error {
	return r.db.WithContext(ctx).Create(participant).Error
}

// CreateIfAbsent tạo dòng participant nếu (phiên, người) chưa có dòng nào còn sống. Hai request vào phòng cùng lúc chỉ
// một bên tạo được (unique index uq_participants_session_user); bên thua nhận created=false và phải đọc lại dòng của
// bên thắng thay vì tạo thêm dòng thứ hai.
func (r *ParticipantRepository) CreateIfAbsent(ctx context.Context, participant *model.Participant) (bool, error) {
	res := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:     []clause.Column{{Name: "session_id"}, {Name: "user_id"}},
		TargetWhere: clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "deleted_at IS NULL"}}},
		DoNothing:   true,
	}).Create(participant)
	if res.Error != nil {
		if !isMissingConflictIndex(res.Error) {
			return false, res.Error
		}
		// DB chưa có uq_participants_session_user (khởi động với SKIP_DB_MIGRATE=true nên migration chưa chạy): ON CONFLICT
		// không có index khớp thì Postgres báo 42P10 và mọi lượt vào phòng thành 500. Vẫn cho vào phòng: kiểm tra dòng
		// đang có rồi mới tạo (mất bảo đảm chống trùng khi hai request đến cùng lúc cho tới khi chạy migration).
		log.Printf("[LIVE] thiếu index uq_participants_session_user, tạo participant không dùng ON CONFLICT; hãy chạy migration")
		return r.createIfAbsentWithoutIndex(ctx, participant)
	}
	return res.RowsAffected == 1, nil
}

// isMissingConflictIndex: lỗi 42P10 "there is no unique or exclusion constraint matching the ON CONFLICT specification".
func isMissingConflictIndex(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42P10"
}

func (r *ParticipantRepository) createIfAbsentWithoutIndex(ctx context.Context, participant *model.Participant) (bool, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&model.Participant{}).
		Where("session_id = ? AND user_id = ?", participant.SessionID, participant.UserID).
		Count(&count).Error; err != nil {
		return false, err
	}
	if count > 0 {
		return false, nil
	}
	if err := r.db.WithContext(ctx).Create(participant).Error; err != nil {
		return false, err
	}
	return true, nil
}

func (r *ParticipantRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.Participant, error) {
	var participant model.Participant
	err := r.db.WithContext(ctx).First(&participant, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &participant, nil
}

// GetBySessionAndUser trả dòng participant của người trong phiên BẤT KỂ is_active: người đã rời (SetLeft) và người bị
// kick (MarkKicked) đều có is_active=false, nên lọc theo is_active làm "đã bị kick" và "đã từng vào" biến mất — người bị
// kick vào lại được, người đã rời bị tạo thêm dòng thứ hai. Nơi cần "đang có mặt" tự kiểm IsActive trên dòng trả về.
// unique index giữ mỗi (phiên, người) một dòng; dữ liệu cũ còn trùng thì ưu tiên dòng đã kick, rồi dòng mới nhất, để kết quả
// xác định. ORDER BY chỉ là phương án dự phòng khi unique index uq_participants_session_user chưa có (migration chạy lúc
// khởi động tạo nó); khi index có mặt thì tối đa một dòng khớp và thứ tự không còn ý nghĩa.
func (r *ParticipantRepository) GetBySessionAndUser(ctx context.Context, sessionID, userID uuid.UUID) (*model.Participant, error) {
	var participant model.Participant
	err := r.db.WithContext(ctx).
		Where("session_id = ? AND user_id = ?", sessionID, userID).
		Order("is_kicked DESC, created_at DESC, id DESC").
		First(&participant).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &participant, nil
}

func (r *ParticipantRepository) GetBySession(ctx context.Context, sessionID uuid.UUID, page, pageSize int) ([]model.Participant, int64, error) {
	var participants []model.Participant
	var total int64

	query := r.db.WithContext(ctx).Model(&model.Participant{}).Where("session_id = ?", sessionID)

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	err := utils.ApplyPagination(query, page, pageSize).
		Preload("User").
		Order("joined_at DESC").
		Find(&participants).Error

	return participants, total, err
}

func (r *ParticipantRepository) GetActiveBySession(ctx context.Context, sessionID uuid.UUID) ([]model.Participant, error) {
	var participants []model.Participant
	err := r.db.WithContext(ctx).
		Where("session_id = ? AND is_active = ?", sessionID, true).
		Find(&participants).Error
	return participants, err
}

func (r *ParticipantRepository) Update(ctx context.Context, participant *model.Participant) error {
	return r.db.WithContext(ctx).Save(participant).Error
}

// UpdateRole chỉ ghi cột role (không ghi đè cả dòng như Save) và chỉ khi dòng chưa bị kick: một lệnh kick xen vào giữa lúc
// Join đọc dòng và lúc ghi vai không bị xoá mất. Trả false khi không dòng nào được cập nhật (đã bị kick hoặc dòng không còn).
func (r *ParticipantRepository) UpdateRole(ctx context.Context, id uuid.UUID, role model.ParticipantRole) (bool, error) {
	res := r.db.WithContext(ctx).
		Model(&model.Participant{}).
		Where("id = ? AND is_kicked = false", id).
		Update("role", role)
	return res.RowsAffected == 1, res.Error
}

func (r *ParticipantRepository) SetLeft(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).
		Model(&model.Participant{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"is_active": false,
			"left_at":   gorm.Expr("CURRENT_TIMESTAMP"),
		}).Error
}

// SetRejoined: người đã rời (left_at) vào lại phòng thì quay về trạng thái đang có mặt; thời lượng có mặt của buổi tính
// từ joined_at tới lần rời cuối, nên left_at phải được xoá để lần rời sau ghi lại mốc mới. Không đụng dòng đã bị kick; trả
// false khi không dòng nào được cập nhật (đã bị kick, kể cả lúc xen giữa lần đọc và lần ghi này) để Join từ chối cấp token.
func (r *ParticipantRepository) SetRejoined(ctx context.Context, id uuid.UUID) (bool, error) {
	res := r.db.WithContext(ctx).
		Model(&model.Participant{}).
		Where("id = ? AND is_kicked = false", id).
		Updates(map[string]interface{}{"is_active": true, "left_at": nil})
	return res.RowsAffected == 1, res.Error
}

// MarkKicked (F-5, issue #58 review vòng 2): ghi bền trạng thái "đã bị kick" — trước đây kick chỉ
// gọi LiveKit RemoveParticipant (ngắt kết nối realtime), không đổi gì trong DB, nên người bị kick
// gọi lại POST /:id/join là được cho vào lại ngay lập tức. Gộp luôn is_active=false/left_at cùng
// một update, không cần gọi SetLeft riêng.
func (r *ParticipantRepository) MarkKicked(ctx context.Context, id uuid.UUID) error {
	// R2-8 (issue #58 review vong 3): truoc day khong ghi kicked_at du cot da duoc khai bao va
	// migrate — cot chet, khong ai doc. Ghi luon "now()" o day (re hon xoa cot vi cot da ton tai
	// va co the co gia tri huu ich cho audit sau nay).
	return r.db.WithContext(ctx).
		Model(&model.Participant{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"is_kicked": true,
			"is_active": false,
			"left_at":   gorm.Expr("CURRENT_TIMESTAMP"),
			"kicked_at": gorm.Expr("CURRENT_TIMESTAMP"),
		}).Error
}

func (r *ParticipantRepository) Delete(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).Delete(&model.Participant{}, "id = ?", id).Error
}

func (r *ParticipantRepository) CountBySession(ctx context.Context, sessionID uuid.UUID) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&model.Participant{}).
		Where("session_id = ?", sessionID).
		Count(&count).Error
	return count, err
}

func (r *ParticipantRepository) CountActiveBySession(ctx context.Context, sessionID uuid.UUID) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&model.Participant{}).
		Where("session_id = ? AND is_active = ?", sessionID, true).
		Count(&count).Error
	return count, err
}

func (r *ParticipantRepository) FindActiveByParentAndStudent(ctx context.Context, parentID, studentID uuid.UUID) (*model.ParentStudentRelation, error) {
	var relation model.ParentStudentRelation
	err := r.db.WithContext(ctx).
		Where("parent_user_id = ? AND student_user_id = ? AND status = ?", parentID, studentID, model.ParentStudentRelationStatusActive).
		First(&relation).Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &relation, nil
}

func (r *ParticipantRepository) CountActiveByStudentID(ctx context.Context, studentID uuid.UUID) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&model.ParentStudentRelation{}).
		Where("student_user_id = ? AND status = ?", studentID, model.ParentStudentRelationStatusActive).
		Count(&count).Error
	return count, err
}
