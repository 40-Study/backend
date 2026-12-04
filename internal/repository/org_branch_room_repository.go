package repository

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// OrgBranchRoomRepository: chi nhánh và phòng học của tổ chức. Mọi hàm nhận orgID và lọc theo nó, nên id của tổ chức khác
// (đặt vào URL) không bao giờ đọc/sửa được: không thấy = nil, caller trả 404.
type OrgBranchRoomRepository struct {
	db *gorm.DB
}

func NewOrgBranchRoomRepository(db *gorm.DB) *OrgBranchRoomRepository {
	return &OrgBranchRoomRepository{db: db}
}

// ListBranches: chi nhánh của tổ chức kèm phòng, theo tên. Phòng của chi nhánh gom theo branch_id.
func (r *OrgBranchRoomRepository) ListBranches(ctx context.Context, orgID uuid.UUID) ([]model.OrgBranch, []model.OrgRoom, error) {
	var branches []model.OrgBranch
	if err := r.db.WithContext(ctx).Where("organization_id = ?", orgID).Order("lower(name), created_at").Find(&branches).Error; err != nil {
		return nil, nil, err
	}
	var rooms []model.OrgRoom
	if err := r.db.WithContext(ctx).Where("organization_id = ?", orgID).Order("lower(name), created_at").Find(&rooms).Error; err != nil {
		return nil, nil, err
	}
	return branches, rooms, nil
}

func (r *OrgBranchRoomRepository) GetBranch(ctx context.Context, orgID, branchID uuid.UUID) (*model.OrgBranch, error) {
	var b model.OrgBranch
	err := r.db.WithContext(ctx).Where("id = ? AND organization_id = ?", branchID, orgID).First(&b).Error
	return nilIfNotFound(&b, err)
}

func (r *OrgBranchRoomRepository) GetRoom(ctx context.Context, orgID, roomID uuid.UUID) (*model.OrgRoom, error) {
	var room model.OrgRoom
	err := r.db.WithContext(ctx).Where("id = ? AND organization_id = ?", roomID, orgID).First(&room).Error
	return nilIfNotFound(&room, err)
}

func (r *OrgBranchRoomRepository) CreateBranch(ctx context.Context, b *model.OrgBranch) error {
	return r.db.WithContext(ctx).Create(b).Error
}

func (r *OrgBranchRoomRepository) SaveBranch(ctx context.Context, b *model.OrgBranch) error {
	return r.db.WithContext(ctx).Save(b).Error
}

func (r *OrgBranchRoomRepository) CreateRoom(ctx context.Context, room *model.OrgRoom) error {
	return r.db.WithContext(ctx).Create(room).Error
}

func (r *OrgBranchRoomRepository) SaveRoom(ctx context.Context, room *model.OrgRoom) error {
	return r.db.WithContext(ctx).Save(room).Error
}

func (r *OrgBranchRoomRepository) DeleteBranch(ctx context.Context, b *model.OrgBranch) error {
	return r.db.WithContext(ctx).Delete(b).Error
}

func (r *OrgBranchRoomRepository) DeleteRoom(ctx context.Context, room *model.OrgRoom) error {
	return r.db.WithContext(ctx).Delete(room).Error
}

// BranchHasRooms: chi nhánh còn phòng chưa xoá.
func (r *OrgBranchRoomRepository) BranchHasRooms(ctx context.Context, branchID uuid.UUID) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.OrgRoom{}).Where("branch_id = ?", branchID).Count(&n).Error
	return n > 0, err
}

// RoomInUse: phòng đang được lớp (classes.room_id) hoặc buổi học (class_sessions.room_id) dùng. Dùng Unscoped: lớp/buổi đã xoá
// mềm vẫn giữ room_id, và xoá phòng sẽ để lại tham chiếu tới phòng không còn.
func (r *OrgBranchRoomRepository) RoomInUse(ctx context.Context, roomID uuid.UUID) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Raw(
		`SELECT (SELECT count(*) FROM classes WHERE room_id = ?) + (SELECT count(*) FROM class_sessions WHERE room_id = ?)`,
		roomID, roomID).Scan(&n).Error
	return n > 0, err
}

// ActiveRoomInOrg: phòng tồn tại, thuộc tổ chức orgID và đang hoạt động (gán được cho lớp / buổi học).
func (r *OrgBranchRoomRepository) ActiveRoomInOrg(ctx context.Context, roomID, orgID uuid.UUID) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.OrgRoom{}).
		Where("id = ? AND organization_id = ? AND is_active", roomID, orgID).Count(&n).Error
	return n > 0, err
}

func nilIfNotFound[T any](v *T, err error) (*T, error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}
