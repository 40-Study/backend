package repository

// org_branch_repository.go (GD1 B1d): chi nhánh, phòng học của tổ chức và các truy vấn phòng/lịch dùng chung:
//   - phòng "đang dùng" (không xoá được), phòng "bận" (trùng giờ, chặn khi tạo/sửa buổi);
//   - lịch tổng của tổ chức (buổi của các lớp thuộc tổ chức) kèm cờ trùng giảng viên / trùng phòng.
// Phòng của một buổi (phòng hiệu lực) = class_sessions.room_id, không có thì classes.room_id.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

type OrgBranchRepository struct {
	db *gorm.DB
}

func NewOrgBranchRepository(db *gorm.DB) *OrgBranchRepository {
	return &OrgBranchRepository{db: db}
}

// OrgBranchWithCount: chi nhánh kèm số phòng chưa xoá. Trường tường minh (không nhúng model): Scan từ Table("... AS b") không
// được để GORM tự chèn bộ lọc xoá mềm theo schema của đích.
type OrgBranchWithCount struct {
	ID             uuid.UUID
	OrganizationID uuid.UUID
	Name           string
	Address        *string
	Status         string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	RoomCount      int64
}

// OrgRoomWithBranch: phòng kèm tên chi nhánh (trường tường minh, cùng lý do).
type OrgRoomWithBranch struct {
	ID             uuid.UUID
	OrganizationID uuid.UUID
	BranchID       uuid.UUID
	Name           string
	Capacity       *int
	Status         string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	BranchName     string
}

// ---------------------------------------------------------------------------- branches

func (r *OrgBranchRepository) ListBranches(ctx context.Context, orgID uuid.UUID, status, keyword string) ([]OrgBranchWithCount, error) {
	q := r.db.WithContext(ctx).Table("org_branches AS b").
		Select("b.id, b.organization_id, b.name, b.address, b.status, b.created_at, b.updated_at, (SELECT COUNT(*) FROM org_rooms r WHERE r.branch_id = b.id AND r.deleted_at IS NULL) AS room_count").
		Where("b.organization_id = ? AND b.deleted_at IS NULL", orgID)
	if status != "" {
		q = q.Where("b.status = ?", status)
	}
	if kw := strings.TrimSpace(keyword); kw != "" {
		q = q.Where("b.name ILIKE ?", "%"+escapeLike(kw)+"%")
	}
	var out []OrgBranchWithCount
	err := q.Order("lower(b.name), b.id").Scan(&out).Error
	return out, err
}

// GetBranch: chi nhánh chưa xoá của đúng tổ chức; nil nếu không có (khác tổ chức cũng là không có).
func (r *OrgBranchRepository) GetBranch(ctx context.Context, orgID, id uuid.UUID) (*model.OrgBranch, error) {
	var b model.OrgBranch
	err := r.db.WithContext(ctx).Where("id = ? AND organization_id = ?", id, orgID).First(&b).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func (r *OrgBranchRepository) CountRooms(ctx context.Context, branchID uuid.UUID) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.OrgRoom{}).Where("branch_id = ?", branchID).Count(&n).Error
	return n, err
}

func (r *OrgBranchRepository) BranchNameTaken(ctx context.Context, orgID uuid.UUID, name string, exclude *uuid.UUID) (bool, error) {
	q := r.db.WithContext(ctx).Model(&model.OrgBranch{}).Where("organization_id = ? AND lower(name) = lower(?)", orgID, name)
	if exclude != nil {
		q = q.Where("id <> ?", *exclude)
	}
	var n int64
	err := q.Count(&n).Error
	return n > 0, err
}

func (r *OrgBranchRepository) CreateBranch(ctx context.Context, b *model.OrgBranch) error {
	return r.db.WithContext(ctx).Create(b).Error
}

func (r *OrgBranchRepository) UpdateBranch(ctx context.Context, b *model.OrgBranch) error {
	return r.db.WithContext(ctx).Model(b).Select("name", "address", "status", "updated_at").Updates(b).Error
}

// DeleteBranch xoá mềm chi nhánh nếu nó không còn phòng chưa xoá (kiểm và xoá trong một transaction, khoá dòng chi nhánh để
// không có phòng mới chen vào giữa). hasRooms = true: không xoá.
func (r *OrgBranchRepository) DeleteBranch(ctx context.Context, orgID, id uuid.UUID) (found, hasRooms bool, err error) {
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ids []uuid.UUID
		if err := tx.Raw("SELECT id FROM org_branches WHERE id = ? AND organization_id = ? AND deleted_at IS NULL FOR UPDATE", id, orgID).
			Scan(&ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		found = true
		var n int64
		if err := tx.Model(&model.OrgRoom{}).Where("branch_id = ?", id).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			hasRooms = true
			return nil
		}
		return tx.Delete(&model.OrgBranch{}, "id = ?", id).Error
	})
	return found, hasRooms, err
}

// LockBranchShared: khoá chia sẻ dòng chi nhánh tới hết transaction tx (tạo/chuyển phòng vào chi nhánh không chen được với
// xoá chi nhánh). Trả false nếu chi nhánh không còn.
func lockBranchShared(tx *gorm.DB, orgID, branchID uuid.UUID) (bool, error) {
	var ids []uuid.UUID
	if err := tx.Raw("SELECT id FROM org_branches WHERE id = ? AND organization_id = ? AND deleted_at IS NULL FOR SHARE", branchID, orgID).
		Scan(&ids).Error; err != nil {
		return false, err
	}
	return len(ids) > 0, nil
}

// ---------------------------------------------------------------------------- rooms

func (r *OrgBranchRepository) ListRooms(ctx context.Context, orgID uuid.UUID, branchID *uuid.UUID, status, keyword string) ([]OrgRoomWithBranch, error) {
	q := r.db.WithContext(ctx).Table("org_rooms AS r").
		Select("r.id, r.organization_id, r.branch_id, r.name, r.capacity, r.status, r.created_at, r.updated_at, b.name AS branch_name").
		Joins("JOIN org_branches b ON b.id = r.branch_id").
		Where("r.organization_id = ? AND r.deleted_at IS NULL", orgID)
	if branchID != nil {
		q = q.Where("r.branch_id = ?", *branchID)
	}
	if status != "" {
		q = q.Where("r.status = ?", status)
	}
	if kw := strings.TrimSpace(keyword); kw != "" {
		q = q.Where("r.name ILIKE ?", "%"+escapeLike(kw)+"%")
	}
	var out []OrgRoomWithBranch
	err := q.Order("lower(b.name), lower(r.name), r.id").Scan(&out).Error
	return out, err
}

// GetRoom: phòng chưa xoá của đúng tổ chức kèm tên chi nhánh; nil nếu không có.
func (r *OrgBranchRepository) GetRoom(ctx context.Context, orgID, id uuid.UUID) (*OrgRoomWithBranch, error) {
	var out []OrgRoomWithBranch
	err := r.db.WithContext(ctx).Table("org_rooms AS r").
		Select("r.id, r.organization_id, r.branch_id, r.name, r.capacity, r.status, r.created_at, r.updated_at, b.name AS branch_name").
		Joins("JOIN org_branches b ON b.id = r.branch_id").
		Where("r.id = ? AND r.organization_id = ? AND r.deleted_at IS NULL", id, orgID).
		Limit(1).Scan(&out).Error
	if err != nil || len(out) == 0 {
		return nil, err
	}
	return &out[0], nil
}

// RoomAssignable: phòng (chưa xoá, của tổ chức nào) và chi nhánh của nó còn hoạt động. Dùng khi gắn phòng vào lớp/buổi.
type RoomAssignable struct {
	RoomID         uuid.UUID
	RoomName       string
	OrganizationID uuid.UUID
	RoomStatus     string
	BranchStatus   string
	BranchDeleted  bool
}

// conn: kết nối của transaction trong ctx (RunInClassSessionLock / CreateSessionSerialized / RunInTx gắn txContextKey), không
// thì pool. Nhờ đó kiểm phòng chạy trên CHÍNH transaction đang giữ khoá tạo buổi.
func (r *OrgBranchRepository) conn(ctx context.Context) *gorm.DB {
	if tx, ok := ctx.Value(txContextKey{}).(*gorm.DB); ok {
		return tx.WithContext(ctx)
	}
	return r.db.WithContext(ctx)
}

// RunInTx chạy fn trong một transaction; ctx truyền cho fn mang transaction đó (các hàm của repository này dùng nó).
func (r *OrgBranchRepository) RunInTx(ctx context.Context, fn func(txCtx context.Context) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(context.WithValue(ctx, txContextKey{}, tx))
	})
}

// FindRoomForAssign: phòng chưa xoá theo id (không giới hạn tổ chức, caller so tổ chức); nil nếu không có. Trong transaction:
// giữ khoá FOR SHARE trên dòng phòng tới hết transaction, nên xoá phòng (FOR UPDATE) không chen giữa lúc gắn phòng.
func (r *OrgBranchRepository) FindRoomForAssign(ctx context.Context, id uuid.UUID) (*RoomAssignable, error) {
	var out []RoomAssignable
	err := r.conn(ctx).Raw(`
		SELECT r.id AS room_id, r.name AS room_name, r.organization_id, r.status AS room_status, b.status AS branch_status,
			(b.deleted_at IS NOT NULL) AS branch_deleted
		FROM org_rooms r JOIN org_branches b ON b.id = r.branch_id
		WHERE r.id = ? AND r.deleted_at IS NULL
		FOR SHARE OF r`, id).Scan(&out).Error
	if err != nil || len(out) == 0 {
		return nil, err
	}
	return &out[0], nil
}

// LockRoomDay: khoá tư vấn theo (phòng, ngày) tới hết transaction trong ctx, chung cho mọi đường kiểm-rồi-ghi phòng của buổi, nên
// hai lớp đặt cùng phòng cùng lúc không cùng lọt. Ngoài transaction thì khoá nhả ngay (vô hại).
func (r *OrgBranchRepository) LockRoomDay(ctx context.Context, roomID uuid.UUID, date time.Time) error {
	return r.conn(ctx).Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))",
		"org-room-day|"+roomID.String()+"|"+date.Format("2006-01-02")).Error
}

// SetClassRoom ghi riêng cột room_id của lớp (không Save cả dòng).
func (r *OrgBranchRepository) SetClassRoom(ctx context.Context, classID uuid.UUID, roomID *uuid.UUID) error {
	return r.conn(ctx).Model(&model.Class{}).Where("id = ?", classID).UpdateColumn("room_id", roomID).Error
}

func (r *OrgBranchRepository) RoomNameTaken(ctx context.Context, branchID uuid.UUID, name string, exclude *uuid.UUID) (bool, error) {
	q := r.db.WithContext(ctx).Model(&model.OrgRoom{}).Where("branch_id = ? AND lower(name) = lower(?)", branchID, name)
	if exclude != nil {
		q = q.Where("id <> ?", *exclude)
	}
	var n int64
	err := q.Count(&n).Error
	return n > 0, err
}

// CreateRoom tạo phòng khi chi nhánh còn (khoá chia sẻ chi nhánh). branchFound = false: không tạo.
func (r *OrgBranchRepository) CreateRoom(ctx context.Context, room *model.OrgRoom) (branchFound bool, err error) {
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		ok, err := lockBranchShared(tx, room.OrganizationID, room.BranchID)
		if err != nil || !ok {
			return err
		}
		branchFound = true
		return tx.Create(room).Error
	})
	return branchFound, err
}

// UpdateRoom ghi phòng (khoá chia sẻ chi nhánh của phòng, chi nhánh mới nếu đổi). branchFound = false: không ghi.
func (r *OrgBranchRepository) UpdateRoom(ctx context.Context, room *model.OrgRoom) (branchFound bool, err error) {
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		ok, err := lockBranchShared(tx, room.OrganizationID, room.BranchID)
		if err != nil || !ok {
			return err
		}
		branchFound = true
		return tx.Model(room).Select("branch_id", "name", "capacity", "status", "updated_at").Updates(room).Error
	})
	return branchFound, err
}

// RoomInUse: phòng đang được dùng: là phòng của một lớp chưa xoá và chưa lưu trữ, hoặc là phòng hiệu lực của một buổi chưa
// huỷ từ hôm nay (today, YYYY-MM-DD giờ VN) trở đi.
const roomInUseSQL = `
	SELECT EXISTS (
		SELECT 1 FROM classes c WHERE c.room_id = @room AND c.deleted_at IS NULL AND c.status <> 'archived'
	) OR EXISTS (
		SELECT 1 FROM class_sessions cs JOIN classes c ON c.id = cs.class_id AND c.deleted_at IS NULL
		WHERE cs.deleted_at IS NULL AND cs.status <> 'cancelled' AND cs.date >= CAST(@today AS date)
			AND COALESCE(cs.room_id, c.room_id) = @room
	)`

// DeleteRoom xoá mềm phòng nếu không đang dùng (kiểm và xoá trong một transaction, khoá dòng phòng).
func (r *OrgBranchRepository) DeleteRoom(ctx context.Context, orgID, id uuid.UUID, today string) (found, inUse bool, err error) {
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ids []uuid.UUID
		if err := tx.Raw("SELECT id FROM org_rooms WHERE id = ? AND organization_id = ? AND deleted_at IS NULL FOR UPDATE", id, orgID).
			Scan(&ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		found = true
		if err := tx.Raw(roomInUseSQL, map[string]any{"room": id, "today": today}).Scan(&inUse).Error; err != nil {
			return err
		}
		if inUse {
			return nil
		}
		return tx.Delete(&model.OrgRoom{}, "id = ?", id).Error
	})
	return found, inUse, err
}

// FirstRoomConflict: một buổi chưa huỷ của LỚP KHÁC (lớp chưa xoá, cùng tổ chức orgID) có phòng hiệu lực là roomID, cùng ngày,
// giao [start, end). Trùng với buổi của chính lớp là việc của kiểm trùng giờ lớp/giảng viên (ErrSessionOverlap), không phải phòng.
// excludeID: bỏ chính buổi đang sửa. Trả uuid.Nil nếu phòng trống.
func (r *OrgBranchRepository) FirstRoomConflict(ctx context.Context, orgID, classID, roomID uuid.UUID, date time.Time, start, end model.TimeOfDay, excludeID *uuid.UUID) (uuid.UUID, error) {
	q := r.conn(ctx).Table("class_sessions AS cs").
		Select("cs.id").
		Joins("JOIN classes c ON c.id = cs.class_id AND c.deleted_at IS NULL").
		Where("c.organization_id = ? AND cs.class_id <> ?", orgID, classID).
		Where("cs.deleted_at IS NULL AND cs.status <> ?", model.SessionCancelled).
		Where("cs.date = ?::date AND cs.start_time < ?::time AND cs.end_time > ?::time", date.Format("2006-01-02"), string(end), string(start)).
		Where("COALESCE(cs.room_id, c.room_id) = ?", roomID)
	if excludeID != nil {
		q = q.Where("cs.id <> ?", *excludeID)
	}
	var ids []uuid.UUID
	if err := q.Order("cs.date, cs.start_time, cs.id").Limit(1).Scan(&ids).Error; err != nil {
		return uuid.Nil, err
	}
	if len(ids) == 0 {
		return uuid.Nil, nil
	}
	return ids[0], nil
}

// RoomBusySlot: khung giờ một buổi của lớp khác đang chiếm phòng.
type RoomBusySlot struct {
	SessionID uuid.UUID
	Date      time.Time
	StartTime string
	EndTime   string
}

// RoomBusySlots: mọi buổi chưa huỷ của lớp khác (cùng tổ chức) dùng phòng roomID trong [from, to] — MỘT truy vấn cho cả khoảng,
// để sinh buổi hàng loạt / xác nhận lịch bỏ qua ngày trùng phòng mà không hỏi từng buổi.
func (r *OrgBranchRepository) RoomBusySlots(ctx context.Context, orgID, classID, roomID uuid.UUID, from, to time.Time) ([]RoomBusySlot, error) {
	var out []RoomBusySlot
	err := r.conn(ctx).Raw(`
		SELECT cs.id AS session_id, cs.date, to_char(cs.start_time, 'HH24:MI') AS start_time, to_char(cs.end_time, 'HH24:MI') AS end_time
		FROM class_sessions cs JOIN classes c ON c.id = cs.class_id AND c.deleted_at IS NULL
		WHERE c.organization_id = ? AND cs.class_id <> ? AND cs.deleted_at IS NULL AND cs.status <> 'cancelled'
			AND cs.date BETWEEN ?::date AND ?::date AND COALESCE(cs.room_id, c.room_id) = ?
		ORDER BY cs.date, cs.start_time, cs.id`, orgID, classID, from.Format("2006-01-02"), to.Format("2006-01-02"), roomID).Scan(&out).Error
	return out, err
}

// FirstClassRoomConflict: đổi phòng mặc định của lớp classID (tổ chức orgID) thành roomID thì buổi chưa huỷ từ hôm nay của lớp
// (không có phòng riêng) có trùng giờ với buổi chưa huỷ của lớp khác cùng tổ chức đang dùng roomID không. Trả id buổi của lớp
// khác, uuid.Nil nếu không. Không xét buổi "ma" của lịch tuần chưa sinh.
func (r *OrgBranchRepository) FirstClassRoomConflict(ctx context.Context, orgID, classID, roomID uuid.UUID, today string) (uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.conn(ctx).Raw(`
		SELECT o.id FROM class_sessions a
		JOIN class_sessions o ON o.date = a.date AND o.start_time < a.end_time AND o.end_time > a.start_time
			AND o.class_id <> a.class_id AND o.deleted_at IS NULL AND o.status <> 'cancelled'
		JOIN classes oc ON oc.id = o.class_id AND oc.deleted_at IS NULL AND oc.organization_id = ?
		WHERE a.class_id = ? AND a.room_id IS NULL AND a.deleted_at IS NULL AND a.status <> 'cancelled' AND a.date >= ?::date
			AND COALESCE(o.room_id, oc.room_id) = ?
		ORDER BY o.date, o.start_time, o.id
		LIMIT 1`, orgID, classID, today, roomID).Scan(&ids).Error
	if err != nil || len(ids) == 0 {
		return uuid.Nil, err
	}
	return ids[0], nil
}

// ---------------------------------------------------------------------------- lịch tổng

// OrgScheduleFilter: lọc lịch tổng. Ngày dạng YYYY-MM-DD (đã kiểm ở service).
type OrgScheduleFilter struct {
	From, To  string
	BranchID  *uuid.UUID
	RoomID    *uuid.UUID
	TeacherID *uuid.UUID
}

// OrgScheduleRow: một buổi chưa huỷ của lớp thuộc tổ chức.
type OrgScheduleRow struct {
	SessionID           uuid.UUID
	ClassID             uuid.UUID
	ClassName           string
	CourseName          *string
	SessionNumber       int
	Date                time.Time
	StartTime           string
	EndTime             string
	Status              string
	Topic               *string
	SubstituteTeacherID *uuid.UUID
	SessionRoomID       *uuid.UUID
	ClassRoomID         *uuid.UUID
	RoomID              *uuid.UUID
	RoomName            *string
	RoomCapacity        *int
	RoomDeleted         bool
	BranchID            *uuid.UUID
	BranchName          *string
}

// sessionTeachersCTE: giảng viên của buổi = người dạy thay nếu có, không thì giảng viên của lớp (teacher_classes).
const sessionTeachersSQL = `
	SELECT cs.id AS session_id, cs.substitute_teacher_id AS teacher_id FROM class_sessions cs
	WHERE cs.substitute_teacher_id IS NOT NULL AND cs.id = ANY(CAST(@ids AS uuid[]))
	UNION
	SELECT cs.id, tc.teacher_id FROM class_sessions cs JOIN teacher_classes tc ON tc.class_id = cs.class_id
	WHERE cs.substitute_teacher_id IS NULL AND cs.id = ANY(CAST(@ids AS uuid[]))`

// OrgScheduleSessions: buổi chưa huỷ, chưa xoá của lớp chưa xoá thuộc orgID trong [From, To], lọc theo chi nhánh/phòng hiệu
// lực và giảng viên (người dạy thay của buổi, hoặc giảng viên lớp khi buổi không có người dạy thay).
func (r *OrgBranchRepository) OrgScheduleSessions(ctx context.Context, orgID uuid.UUID, f OrgScheduleFilter) ([]OrgScheduleRow, error) {
	q := r.db.WithContext(ctx).Table("class_sessions AS cs").
		Select(`cs.id AS session_id, cs.class_id, c.name AS class_name, co.title AS course_name, cs.session_number, cs.date,
			to_char(cs.start_time, 'HH24:MI') AS start_time, to_char(cs.end_time, 'HH24:MI') AS end_time, cs.status, cs.topic,
			cs.substitute_teacher_id, cs.room_id AS session_room_id, c.room_id AS class_room_id,
			COALESCE(cs.room_id, c.room_id) AS room_id, rm.name AS room_name, rm.capacity AS room_capacity,
			COALESCE(rm.deleted_at IS NOT NULL, false) AS room_deleted, rm.branch_id, br.name AS branch_name`).
		Joins("JOIN classes c ON c.id = cs.class_id AND c.deleted_at IS NULL").
		Joins("LEFT JOIN courses co ON co.id = c.course_id AND co.deleted_at IS NULL").
		Joins("LEFT JOIN org_rooms rm ON rm.id = COALESCE(cs.room_id, c.room_id)").
		Joins("LEFT JOIN org_branches br ON br.id = rm.branch_id").
		Where("c.organization_id = ? AND cs.deleted_at IS NULL AND cs.status <> ?", orgID, model.SessionCancelled).
		Where("cs.date BETWEEN ?::date AND ?::date", f.From, f.To)
	if f.RoomID != nil {
		q = q.Where("COALESCE(cs.room_id, c.room_id) = ?", *f.RoomID)
	}
	if f.BranchID != nil {
		q = q.Where("rm.branch_id = ?", *f.BranchID)
	}
	if f.TeacherID != nil {
		q = q.Where(`(cs.substitute_teacher_id = ? OR (cs.substitute_teacher_id IS NULL AND EXISTS (
			SELECT 1 FROM teacher_classes tc WHERE tc.class_id = cs.class_id AND tc.teacher_id = ?)))`, *f.TeacherID, *f.TeacherID)
	}
	var rows []OrgScheduleRow
	err := q.Order("cs.date, cs.start_time, c.name, cs.id").Scan(&rows).Error
	return rows, err
}

// OrgScheduleTeacher: giảng viên của buổi (xem sessionTeachersSQL) kèm tên và vai trong lớp.
type OrgScheduleTeacher struct {
	SessionID uuid.UUID
	TeacherID uuid.UUID
	Name      string
	// Role: primary | assistant (teacher_classes), substitute (người dạy thay của buổi).
	Role string
}

func (r *OrgBranchRepository) SessionTeachers(ctx context.Context, sessionIDs []uuid.UUID) ([]OrgScheduleTeacher, error) {
	if len(sessionIDs) == 0 {
		return nil, nil
	}
	var out []OrgScheduleTeacher
	err := r.db.WithContext(ctx).Raw(`
		SELECT st.session_id, st.teacher_id, COALESCE(NULLIF(u.full_name, ''), u.user_name) AS name,
			CASE WHEN cs.substitute_teacher_id IS NOT NULL THEN 'substitute' ELSE COALESCE(tc.role, 'primary') END AS role
		FROM (`+sessionTeachersSQL+`) st
		JOIN class_sessions cs ON cs.id = st.session_id
		JOIN users u ON u.id = st.teacher_id
		LEFT JOIN teacher_classes tc ON tc.class_id = cs.class_id AND tc.teacher_id = st.teacher_id
		ORDER BY st.session_id, CASE WHEN tc.role = 'primary' THEN 0 ELSE 1 END, name`,
		map[string]any{"ids": uuidArray(sessionIDs)}).Scan(&out).Error
	return out, err
}

// OrgScheduleLeave: giảng viên đã được duyệt nghỉ buổi này và buổi chưa có người dạy thay.
type OrgScheduleLeave struct {
	SessionID uuid.UUID
	TeacherID uuid.UUID
}

// UncoveredApprovedLeaves: đơn nghỉ đã duyệt của các buổi chưa có người dạy thay (substitute_teacher_id rỗng). Buổi đã có người
// dạy thay thì không còn "trống người dạy" nên không trả.
func (r *OrgBranchRepository) UncoveredApprovedLeaves(ctx context.Context, sessionIDs []uuid.UUID) ([]OrgScheduleLeave, error) {
	if len(sessionIDs) == 0 {
		return nil, nil
	}
	var out []OrgScheduleLeave
	err := r.db.WithContext(ctx).Raw(`
		SELECT l.session_id, l.teacher_id
		FROM teacher_leave_requests l
		JOIN class_sessions cs ON cs.id = l.session_id
		WHERE l.status = 'approved' AND cs.substitute_teacher_id IS NULL AND l.session_id = ANY(CAST(@ids AS uuid[]))`,
		map[string]any{"ids": uuidArray(sessionIDs)}).Scan(&out).Error
	return out, err
}

// OrgScheduleTeacherConflict: buổi other (mọi tổ chức, cả lớp cá nhân) chưa huỷ, trùng giờ với buổi session và có chung
// giảng viên teacher. OtherOrgID: tổ chức của lớp chứa buổi other (nil = lớp cá nhân).
type OrgScheduleTeacherConflict struct {
	SessionID  uuid.UUID
	TeacherID  uuid.UUID
	OtherID    uuid.UUID
	OtherOrgID *uuid.UUID
}

func (r *OrgBranchRepository) TeacherConflicts(ctx context.Context, sessionIDs []uuid.UUID) ([]OrgScheduleTeacherConflict, error) {
	if len(sessionIDs) == 0 {
		return nil, nil
	}
	var out []OrgScheduleTeacherConflict
	err := r.db.WithContext(ctx).Raw(`
		SELECT st.session_id, st.teacher_id, o.id AS other_id, oc.organization_id AS other_org_id
		FROM (`+sessionTeachersSQL+`) st
		JOIN class_sessions b ON b.id = st.session_id
		JOIN class_sessions o ON o.date = b.date AND o.start_time < b.end_time AND o.end_time > b.start_time
			AND o.id <> b.id AND o.deleted_at IS NULL AND o.status <> 'cancelled'
		JOIN classes oc ON oc.id = o.class_id AND oc.deleted_at IS NULL AND oc.status <> 'archived'
		WHERE o.substitute_teacher_id = st.teacher_id
			OR (o.substitute_teacher_id IS NULL AND EXISTS (
				SELECT 1 FROM teacher_classes tc WHERE tc.class_id = o.class_id AND tc.teacher_id = st.teacher_id))
		ORDER BY st.session_id, st.teacher_id, o.date, o.start_time, o.id`,
		map[string]any{"ids": uuidArray(sessionIDs)}).Scan(&out).Error
	return out, err
}

// OrgScheduleRoomConflict: buổi other chưa huỷ có cùng phòng hiệu lực với buổi session, trùng giờ.
type OrgScheduleRoomConflict struct {
	SessionID  uuid.UUID
	OtherID    uuid.UUID
	OtherOrgID *uuid.UUID
}

func (r *OrgBranchRepository) RoomConflicts(ctx context.Context, sessionIDs []uuid.UUID) ([]OrgScheduleRoomConflict, error) {
	if len(sessionIDs) == 0 {
		return nil, nil
	}
	var out []OrgScheduleRoomConflict
	err := r.db.WithContext(ctx).Raw(`
		SELECT b.id AS session_id, o.id AS other_id, oc.organization_id AS other_org_id
		FROM class_sessions b
		JOIN classes bc ON bc.id = b.class_id
		JOIN class_sessions o ON o.date = b.date AND o.start_time < b.end_time AND o.end_time > b.start_time
			AND o.id <> b.id AND o.deleted_at IS NULL AND o.status <> 'cancelled'
		JOIN classes oc ON oc.id = o.class_id AND oc.deleted_at IS NULL AND oc.status <> 'archived'
		WHERE b.id = ANY(CAST(? AS uuid[])) AND COALESCE(b.room_id, bc.room_id) IS NOT NULL
			AND COALESCE(o.room_id, oc.room_id) = COALESCE(b.room_id, bc.room_id)
		ORDER BY b.id, o.date, o.start_time, o.id`, uuidArray(sessionIDs)).Scan(&out).Error
	return out, err
}

// uuidArray: MỘT tham số mảng (= ANY(CAST(? AS uuid[]))) thay vì IN với một placeholder mỗi id.
func uuidArray(ids []uuid.UUID) pq.StringArray {
	out := make(pq.StringArray, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}
