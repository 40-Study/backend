package repository

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// OrgTimesheetSessionRow: một buổi học đã dạy của lớp tổ chức, kèm người dạy THẬT (người đã được ghi lúc dạy, buổi cũ thì người
// dạy thay hoặc giảng viên chính của lớp). TeacherID nil = buổi không có ai dạy (lớp chưa gán giảng viên chính): không tính cho ai.
type OrgTimesheetSessionRow struct {
	SessionID          uuid.UUID
	ClassID            uuid.UUID
	ClassName          string
	Date               time.Time
	StartTime          string
	EndTime            string
	Minutes            int
	TeacherID          *uuid.UUID
	IsSubstitute       bool
	AttendanceRecorded bool
}

// OrgTimesheetLiveRow: tổng livestream đã kết thúc của một người host trong tháng.
type OrgTimesheetLiveRow struct {
	HostID   uuid.UUID
	Sessions int
	Minutes  int
}

// OrgTimesheetItem: dòng bảng công kèm tên giảng viên.
type OrgTimesheetItem struct {
	model.OrgTimesheet
	TeacherName string
}

// orgTimesheetTeacherSQL: người được tính công của buổi. Ưu tiên người đã được ghi lúc dạy (class_sessions.taught_by, còn tài khoản),
// buổi cũ chưa ghi thì người dạy thay, rồi giảng viên chính HIỆN TẠI của lớp. Nhờ cột taught_by, đổi giảng viên chính giữa tháng
// không chuyển công của buổi đã dạy sang người chính mới.
const orgTimesheetTeacherSQL = `COALESCE(tb.id, cs.substitute_teacher_id, pt.teacher_id)`

// Buổi đã dạy = chưa huỷ và (đã hoàn tất, hoặc đã qua giờ kết thúc theo giờ Việt Nam). Cột status của buổi chỉ đổi khi ai đó
// bấm hoàn tất bằng tay nên không đủ; cùng luật với effectiveSessionStatus ở tầng service.
const orgTimesheetSessionSourceSQL = `
FROM class_sessions cs
JOIN classes c ON c.id = cs.class_id AND c.deleted_at IS NULL
LEFT JOIN users tb ON tb.id = cs.taught_by
LEFT JOIN LATERAL (
    SELECT tc.teacher_id FROM teacher_classes tc
    WHERE tc.class_id = cs.class_id AND tc.role = 'primary' ORDER BY tc.assigned_at, tc.id LIMIT 1
) pt ON TRUE
WHERE cs.deleted_at IS NULL AND cs.status <> 'cancelled'
  AND cs.date >= ? AND cs.date < ?
  AND (cs.status = 'completed' OR ((cs.date + cs.end_time) AT TIME ZONE 'Asia/Ho_Chi_Minh') <= ?)`

const orgTimesheetSessionsSQL = `
SELECT cs.id AS session_id, cs.class_id AS class_id, c.name AS class_name, cs.date AS date,
       to_char(cs.start_time, 'HH24:MI') AS start_time, to_char(cs.end_time, 'HH24:MI') AS end_time,
       GREATEST(0, (EXTRACT(EPOCH FROM (cs.end_time - cs.start_time)) / 60)::int) AS minutes,
       ` + orgTimesheetTeacherSQL + ` AS teacher_id,
       (cs.substitute_teacher_id IS NOT NULL AND cs.substitute_teacher_id = ` + orgTimesheetTeacherSQL + `
         AND cs.substitute_teacher_id IS DISTINCT FROM pt.teacher_id) AS is_substitute,
       EXISTS (SELECT 1 FROM session_attendances sa WHERE sa.session_id = cs.id) AS attendance_recorded
` + orgTimesheetSessionSourceSQL + `
  AND c.organization_id = ?
  %s
ORDER BY cs.date, cs.start_time, cs.id`

const orgTimesheetLiveSourceSQL = `
FROM livestream_sessions ls
JOIN classes c ON c.id = ls.class_id AND c.deleted_at IS NULL
WHERE ls.deleted_at IS NULL AND ls.status = 'ended' AND ls.started_at IS NOT NULL AND ls.ended_at IS NOT NULL
  AND (ls.started_at AT TIME ZONE 'Asia/Ho_Chi_Minh')::date >= ?
  AND (ls.started_at AT TIME ZONE 'Asia/Ho_Chi_Minh')::date < ?`

const orgTimesheetLiveSQL = `
SELECT ls.host_id AS host_id, COUNT(*)::int AS sessions,
       COALESCE(SUM(GREATEST(0, ROUND(EXTRACT(EPOCH FROM (ls.ended_at - ls.started_at)) / 60))), 0)::int AS minutes
` + orgTimesheetLiveSourceSQL + `
  AND c.organization_id = ?
  %s
GROUP BY ls.host_id`

// OrgTimesheetRepository: org_timesheets / org_timesheet_months và truy vấn sinh số liệu công.
type OrgTimesheetRepository struct{ db *gorm.DB }

func NewOrgTimesheetRepository(db *gorm.DB) *OrgTimesheetRepository {
	return &OrgTimesheetRepository{db: db}
}

func monthLockKey(orgID uuid.UUID, month time.Time) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("org_timesheet_month:"))
	_, _ = h.Write(orgID[:])
	_, _ = h.Write([]byte(month.Format("2006-01")))
	return int64(h.Sum64())
}

// InMonthLock chạy fn trong MỘT giao dịch giữ khoá advisory của (tổ chức, tháng): sinh lại, xác nhận, duyệt và khoá tháng
// của cùng tháng nối đuôi nhau, nên "khoá tháng" không lọt giữa lúc đang sinh lại.
func (r *OrgTimesheetRepository) InMonthLock(ctx context.Context, orgID uuid.UUID, month time.Time, fn func(tx *OrgTimesheetRepository) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", monthLockKey(orgID, month)).Error; err != nil {
			return err
		}
		return fn(&OrgTimesheetRepository{db: tx})
	})
}

// Sessions: các buổi đã dạy của lớp tổ chức trong [from, to) tính tại thời điểm now; teacher != nil chỉ lấy buổi của người đó.
func (r *OrgTimesheetRepository) Sessions(ctx context.Context, orgID uuid.UUID, from, to, now time.Time, teacher *uuid.UUID) ([]OrgTimesheetSessionRow, error) {
	filter, args := "", []any{from, to, now, orgID}
	if teacher != nil {
		filter, args = "AND "+orgTimesheetTeacherSQL+" = ?", append(args, *teacher)
	}
	var rows []OrgTimesheetSessionRow
	err := r.db.WithContext(ctx).Raw(fmt.Sprintf(orgTimesheetSessionsSQL, filter), args...).Scan(&rows).Error
	return rows, err
}

// LiveByHost: livestream đã kết thúc do từng người host trong tháng (giờ VN) ở lớp của tổ chức.
func (r *OrgTimesheetRepository) LiveByHost(ctx context.Context, orgID uuid.UUID, from, to time.Time, teacher *uuid.UUID) ([]OrgTimesheetLiveRow, error) {
	filter, args := "", []any{from, to, orgID}
	if teacher != nil {
		filter, args = "AND ls.host_id = ?", append(args, *teacher)
	}
	var rows []OrgTimesheetLiveRow
	err := r.db.WithContext(ctx).Raw(fmt.Sprintf(orgTimesheetLiveSQL, filter), args...).Scan(&rows).Error
	return rows, err
}

// Rows: các dòng bảng công của tổ chức trong tháng, theo tên giảng viên.
func (r *OrgTimesheetRepository) Rows(ctx context.Context, orgID uuid.UUID, month time.Time, teacher *uuid.UUID) ([]OrgTimesheetItem, error) {
	var items []OrgTimesheetItem
	q := r.db.WithContext(ctx).Table("org_timesheets").
		Select("org_timesheets.*, COALESCE(NULLIF(u.full_name, ''), u.user_name) AS teacher_name").
		Joins("JOIN users u ON u.id = org_timesheets.teacher_id").
		Where("org_timesheets.organization_id = ? AND org_timesheets.month = ?", orgID, month)
	if teacher != nil {
		q = q.Where("org_timesheets.teacher_id = ?", *teacher)
	}
	err := q.Order("teacher_name ASC, org_timesheets.teacher_id").Scan(&items).Error
	return items, err
}

// Get: dòng bảng công của một giảng viên trong tháng; nil khi chưa có.
func (r *OrgTimesheetRepository) Get(ctx context.Context, orgID, teacherID uuid.UUID, month time.Time) (*model.OrgTimesheet, error) {
	var t model.OrgTimesheet
	err := r.db.WithContext(ctx).Where("organization_id = ? AND teacher_id = ? AND month = ?", orgID, teacherID, month).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &t, err
}

func (r *OrgTimesheetRepository) Create(ctx context.Context, t *model.OrgTimesheet) error {
	return r.db.WithContext(ctx).Create(t).Error
}

func (r *OrgTimesheetRepository) Save(ctx context.Context, t *model.OrgTimesheet) error {
	return r.db.WithContext(ctx).Save(t).Error
}

// ApproveAll: duyệt mọi dòng chưa duyệt của tháng (khoá tháng), trả số dòng vừa duyệt.
func (r *OrgTimesheetRepository) ApproveAll(ctx context.Context, orgID uuid.UUID, month time.Time, by uuid.UUID, at time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Model(&model.OrgTimesheet{}).
		Where("organization_id = ? AND month = ? AND status <> ?", orgID, month, model.OrgTimesheetApproved).
		Updates(map[string]any{"status": model.OrgTimesheetApproved, "approved_at": at, "approved_by": by})
	return res.RowsAffected, res.Error
}

// LockedMonth: dòng khoá của tháng; nil khi tháng chưa khoá.
func (r *OrgTimesheetRepository) LockedMonth(ctx context.Context, orgID uuid.UUID, month time.Time) (*model.OrgTimesheetMonth, error) {
	var m model.OrgTimesheetMonth
	err := r.db.WithContext(ctx).Where("organization_id = ? AND month = ?", orgID, month).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &m, err
}

// LockMonth ghi dòng khoá (idempotent: đã khoá thì giữ nguyên người và giờ khoá đầu tiên).
func (r *OrgTimesheetRepository) LockMonth(ctx context.Context, orgID uuid.UUID, month time.Time, by uuid.UUID, at time.Time) error {
	m := model.OrgTimesheetMonth{OrganizationID: orgID, Month: month, LockedAt: at, LockedBy: &by}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&m).Error
}

// UserDisplayName: tên hiển thị (họ tên, không có thì user_name); rỗng khi không tìm thấy hoặc lỗi.
func (r *OrgTimesheetRepository) UserDisplayName(ctx context.Context, userID uuid.UUID) string {
	var names []string
	if err := r.db.WithContext(ctx).Raw("SELECT COALESCE(NULLIF(full_name, ''), user_name) FROM users WHERE id = ?", userID).Scan(&names).Error; err != nil || len(names) == 0 {
		return ""
	}
	return names[0]
}
