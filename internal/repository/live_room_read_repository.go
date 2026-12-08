package repository

// Đọc cho ngữ cảnh buổi live của giảng viên (tool MCP): danh sách buổi giảng viên quản trị được, và người trong phòng kèm
// số theo trạng thái trên TOÀN BỘ phòng. Mỗi thao tác là một truy vấn, không lặp theo từng buổi / từng người.

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// LiveManageableSession: một buổi live giảng viên quản trị được, kèm tên lớp (cùng truy vấn).
type LiveManageableSession struct {
	ID             uuid.UUID
	Title          string
	Status         string
	ClassID        uuid.UUID
	ClassName      *string
	StartAt        time.Time
	ScheduledEndAt *time.Time
	StartedAt      *time.Time
	EndedAt        *time.Time
}

// LiveManageableFilter: người hỏi, cửa sổ thời gian (theo giờ bắt đầu = scheduled_at, không có thì started_at), trạng thái
// tuỳ chọn và số buổi tối đa. Buổi đang diễn ra (live) luôn được lấy dù ngoài cửa sổ.
//
// SubstituteStartsBefore / SubstituteEndsAfter là hai mốc của cửa sổ truy cập người dạy thay (service tính từ bây giờ):
// buổi học của người dạy thay mở cửa sổ khi giờ bắt đầu <= SubstituteStartsBefore và giờ kết thúc > SubstituteEndsAfter.
type LiveManageableFilter struct {
	UserID                 uuid.UUID
	From, Until            time.Time
	Status                 string
	Limit                  int
	SubstituteStartsBefore time.Time
	SubstituteEndsAfter    time.Time
}

// LiveRosterCounts: số người theo trạng thái trên toàn bộ phòng (không phải chỉ phần được trả về).
type LiveRosterCounts struct {
	Total  int
	InRoom int
	Left   int
	Kicked int
}

// LiveRoomReadRepositoryInterface: đọc chỉ-đọc cho tool ngữ cảnh buổi live của giảng viên.
type LiveRoomReadRepositoryInterface interface {
	// ManageableSessions: buổi chưa huỷ mà người hỏi quản trị được (cùng luật EnsureSessionManage: chủ buổi, giảng viên
	// lớp, người tạo lớp, instructor khoá, người dạy thay trong cửa sổ truy cập), mới nhất trước, tối đa Limit. Không xét
	// khoá phí sàn của lớp: danh sách chỉ để tìm mã buổi, đọc chi tiết vẫn đi qua kiểm quyền đầy đủ.
	ManageableSessions(ctx context.Context, f LiveManageableFilter) ([]LiveManageableSession, error)
	// Roster: tối đa limit người (đang trong phòng đứng trước) và số theo trạng thái của TOÀN BỘ phòng.
	Roster(ctx context.Context, sessionID uuid.UUID, limit int) ([]model.Participant, LiveRosterCounts, error)
}

type LiveRoomReadRepository struct{ db *gorm.DB }

func NewLiveRoomReadRepository(db *gorm.DB) *LiveRoomReadRepository {
	return &LiveRoomReadRepository{db: db}
}

// Quyền quản trị buổi, đồng bộ với canManageSession/canManageClass + cửa sổ người dạy thay (substitute_access_window.go):
// chủ buổi; hoặc (lớp còn tồn tại và là) giảng viên lớp / instructor khoá còn tồn tại / người tạo lớp (lớp của tổ chức thì
// người tạo còn phải là thành viên hoạt động của tổ chức); hoặc người dạy thay buổi học gắn với phiên này khi cửa sổ đang mở.
const (
	liveManageHostClause  = `ls.host_id = @actor`
	liveManageClassClause = `c.id IS NOT NULL AND (
		EXISTS (SELECT 1 FROM teacher_classes tc WHERE tc.class_id = c.id AND tc.teacher_id = @actor)
		OR EXISTS (SELECT 1 FROM courses co WHERE co.id = c.course_id AND co.instructor_id = @actor AND co.deleted_at IS NULL)
		OR (c.created_by = @actor AND (c.organization_id IS NULL OR EXISTS (
			SELECT 1 FROM user_organization_roles uor
			JOIN users u ON u.id = uor.user_id AND u.deleted_at IS NULL AND u.is_active
			JOIN roles r ON r.id = uor.role_id AND r.deleted_at IS NULL AND r.status = @roleActive AND r.organization_id = uor.organization_id
			JOIN organizations o ON o.id = uor.organization_id AND o.deleted_at IS NULL AND o.status = @orgActive
			WHERE uor.user_id = @actor AND uor.organization_id = c.organization_id AND uor.status = @uorActive AND uor.deleted_at IS NULL)))
	)`
	// Giờ buổi học lưu theo giờ Việt Nam (UTC+7, không đổi giờ mùa hè).
	liveManageSubstituteClause = `EXISTS (
		SELECT 1 FROM class_sessions cs
		WHERE cs.livestream_session_id = ls.id AND cs.class_id = ls.class_id AND cs.substitute_teacher_id = @actor
			AND cs.deleted_at IS NULL AND cs.status <> @sessionCancelled
			AND ((cs.date + cs.start_time) AT TIME ZONE 'Asia/Ho_Chi_Minh') <= @subStartsBefore
			AND ((cs.date + cs.end_time) AT TIME ZONE 'Asia/Ho_Chi_Minh') > @subEndsAfter)`
)

func (r *LiveRoomReadRepository) ManageableSessions(ctx context.Context, f LiveManageableFilter) ([]LiveManageableSession, error) {
	const startExpr = `COALESCE(ls.scheduled_at, ls.started_at)`
	rows := []LiveManageableSession{}
	q := r.db.WithContext(ctx).Table("livestream_sessions AS ls").
		Select(`ls.id AS id, ls.title AS title, ls.status AS status, ls.class_id AS class_id, c.name AS class_name,
			`+startExpr+` AS start_at, ls.scheduled_end_at AS scheduled_end_at, ls.started_at AS started_at, ls.ended_at AS ended_at`).
		Joins("LEFT JOIN classes c ON c.id = ls.class_id AND c.deleted_at IS NULL").
		Where("ls.deleted_at IS NULL AND ls.status <> ? AND "+startExpr+" IS NOT NULL", model.LivestreamStatusCancelled).
		Where("(ls.status = ? OR "+startExpr+" BETWEEN ? AND ?)", model.LivestreamStatusLive, f.From, f.Until)
	if f.Status != "" {
		q = q.Where("ls.status = ?", f.Status)
	}
	err := q.Where("("+liveManageHostClause+") OR ("+liveManageClassClause+") OR ("+liveManageSubstituteClause+")",
		sql.Named("actor", f.UserID),
		sql.Named("roleActive", model.RoleStatusActive), sql.Named("orgActive", model.OrganizationStatusActive), sql.Named("uorActive", model.UserOrgRoleStatusActive),
		sql.Named("sessionCancelled", model.SessionCancelled),
		sql.Named("subStartsBefore", f.SubstituteStartsBefore), sql.Named("subEndsAfter", f.SubstituteEndsAfter)).
		Order("start_at DESC, ls.id DESC").Limit(f.Limit).Scan(&rows).Error
	return rows, err
}

func (r *LiveRoomReadRepository) Roster(ctx context.Context, sessionID uuid.UUID, limit int) ([]model.Participant, LiveRosterCounts, error) {
	var counts struct {
		Total  int `gorm:"column:n_total"`
		InRoom int `gorm:"column:n_in_room"`
		Left   int `gorm:"column:n_left"`
		Kicked int `gorm:"column:n_kicked"`
	}
	err := r.db.WithContext(ctx).Model(&model.Participant{}).Where("session_id = ?", sessionID).
		Select(`COUNT(*) AS n_total,
			COUNT(*) FILTER (WHERE COALESCE(is_kicked, FALSE)) AS n_kicked,
			COUNT(*) FILTER (WHERE NOT COALESCE(is_kicked, FALSE) AND COALESCE(is_active, FALSE)) AS n_in_room,
			COUNT(*) FILTER (WHERE NOT COALESCE(is_kicked, FALSE) AND NOT COALESCE(is_active, FALSE)) AS n_left`).
		Scan(&counts).Error
	if err != nil {
		return nil, LiveRosterCounts{}, err
	}
	var rows []model.Participant
	err = r.db.WithContext(ctx).Where("session_id = ?", sessionID).Preload("User").
		Order("CASE WHEN COALESCE(is_kicked, FALSE) THEN 2 WHEN COALESCE(is_active, FALSE) THEN 0 ELSE 1 END, joined_at DESC, id").
		Limit(limit).Find(&rows).Error
	return rows, LiveRosterCounts{Total: counts.Total, InRoom: counts.InRoom, Left: counts.Left, Kicked: counts.Kicked}, err
}
