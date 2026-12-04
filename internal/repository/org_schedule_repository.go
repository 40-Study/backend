package repository

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// OrgScheduleRepository: truy vấn đọc cho lịch tổng của tổ chức (ORG-1.7). Mọi hàm ép classes.organization_id = orgID trong
// SQL, nên buổi của lớp tổ chức khác hay lớp cá nhân không bao giờ lọt vào.
type OrgScheduleRepository struct {
	db *gorm.DB
}

func NewOrgScheduleRepository(db *gorm.DB) *OrgScheduleRepository {
	return &OrgScheduleRepository{db: db}
}

// OrgSessionRow: một buổi chưa huỷ của lớp thuộc tổ chức. TeacherID = giảng viên dạy thay của buổi, không có thì giảng viên chính
// của lớp (lớp chưa có giảng viên chính: nil). RoomID = phòng riêng của buổi, không có thì phòng mặc định của lớp.
type OrgSessionRow struct {
	SessionID    uuid.UUID
	ClassID      uuid.UUID
	ClassName    string
	Date         string // YYYY-MM-DD
	StartTime    string // HH:MM
	EndTime      string // HH:MM
	Status       string
	Topic        *string
	TeacherID    *uuid.UUID
	IsSubstitute bool
	RoomID       *uuid.UUID
}

const orgSessionsSQL = `
SELECT cs.id AS session_id, cs.class_id, c.name AS class_name,
       to_char(cs.date, 'YYYY-MM-DD') AS date,
       to_char(cs.start_time, 'HH24:MI') AS start_time, to_char(cs.end_time, 'HH24:MI') AS end_time,
       cs.status, cs.topic,
       COALESCE(cs.substitute_teacher_id, pt.teacher_id) AS teacher_id,
       (cs.substitute_teacher_id IS NOT NULL) AS is_substitute,
       COALESCE(cs.room_id, c.room_id) AS room_id
FROM class_sessions cs
JOIN classes c ON c.id = cs.class_id AND c.deleted_at IS NULL AND c.organization_id = ?
LEFT JOIN LATERAL (
	SELECT tc.teacher_id FROM teacher_classes tc
	WHERE tc.class_id = c.id AND tc.role = 'primary' ORDER BY tc.assigned_at LIMIT 1
) pt ON true
WHERE cs.deleted_at IS NULL AND cs.status <> 'cancelled' AND cs.date BETWEEN ?::date AND ?::date
ORDER BY cs.date, cs.start_time, c.name, cs.id`

// SessionsInRange: buổi chưa huỷ của mọi lớp thuộc tổ chức trong [from, to] (YYYY-MM-DD, gồm hai đầu).
func (r *OrgScheduleRepository) SessionsInRange(ctx context.Context, orgID uuid.UUID, from, to string) ([]OrgSessionRow, error) {
	var rows []OrgSessionRow
	err := r.db.WithContext(ctx).Raw(orgSessionsSQL, orgID, from, to).Scan(&rows).Error
	return rows, err
}

// UserNames: tên hiển thị (họ tên, không có thì tên đăng nhập) của các user.
func (r *OrgScheduleRepository) UserNames(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	out := map[uuid.UUID]string{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []struct {
		ID   uuid.UUID
		Name string
	}
	err := r.db.WithContext(ctx).Raw(
		`SELECT id, COALESCE(NULLIF(trim(full_name), ''), user_name) AS name FROM users WHERE id IN ?`, ids).Scan(&rows).Error
	for _, row := range rows {
		out[row.ID] = row.Name
	}
	return out, err
}

// RoomLabel: tên phòng và chi nhánh của nó.
type RoomLabel struct {
	RoomName   string
	BranchID   uuid.UUID
	BranchName string
}

// RoomLabels: nhãn của mọi phòng thuộc tổ chức (kể cả phòng đã xoá mềm / ngừng hoạt động: buổi cũ vẫn phải hiện tên phòng).
func (r *OrgScheduleRepository) RoomLabels(ctx context.Context, orgID uuid.UUID) (map[uuid.UUID]RoomLabel, error) {
	var rows []struct {
		ID         uuid.UUID
		RoomName   string
		BranchID   uuid.UUID
		BranchName string
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT r.id, r.name AS room_name, b.id AS branch_id, b.name AS branch_name
		FROM org_rooms r JOIN org_branches b ON b.id = r.branch_id
		WHERE r.organization_id = ?`, orgID).Scan(&rows).Error
	out := make(map[uuid.UUID]RoomLabel, len(rows))
	for _, row := range rows {
		out[row.ID] = RoomLabel{RoomName: row.RoomName, BranchID: row.BranchID, BranchName: row.BranchName}
	}
	return out, err
}
