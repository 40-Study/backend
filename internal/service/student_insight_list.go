package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

// ===== Danh sách cảnh báo ("Học viên cần chú ý") =====

// StudentAlertFilter: bộ lọc GET /teachers/me/student-alerts.
type StudentAlertFilter struct {
	ClassID   *uuid.UUID
	CourseID  *uuid.UUID
	StudentID *uuid.UUID
	Signal    string
	Level     string // high | medium: lọc theo mức của học viên trong lớp
	Status    string // open (mặc định) | dismissed | auto_resolved | all
	Page      int
	PageSize  int
}

// scopeClasses: lớp trong phạm vi danh sách; classID != nil phải nằm trong phạm vi, không thì 404.
func (s *StudentInsightService) scopeClasses(ctx context.Context, actorID uuid.UUID, classID *uuid.UUID) ([]uuid.UUID, error) {
	managed, err := s.managedClassIDs(ctx, actorID, insightListClassStatuses)
	if err != nil {
		return nil, err
	}
	if classID == nil {
		return managed, nil
	}
	for _, id := range managed {
		if id == *classID {
			return []uuid.UUID{id}, nil
		}
	}
	return nil, errInsightClassNotFound
}

type alertQueryRow struct {
	model.StudentAlert
	OpenCount       int
	StudentName     *string
	StudentUserName string
	StudentAvatar   *string
	ClassName       string
	CourseID        *uuid.UUID
	CourseTitle     *string
}

// ListAlerts: cảnh báo của học viên (đang học) trong các lớp người gọi quản lý, mức cao trước, mới trước.
func (s *StudentInsightService) ListAlerts(ctx context.Context, actorID uuid.UUID, f StudentAlertFilter) (*dto.StudentAlertListDTO, error) {
	if f.Signal != "" && !containsString(model.StudentAlertSignals, f.Signal) {
		return nil, errInsightBadFilter("signal không hợp lệ.")
	}
	if f.Level != "" && f.Level != model.StudentAlertLevelHigh && f.Level != model.StudentAlertLevelMedium {
		return nil, errInsightBadFilter("level không hợp lệ (high | medium).")
	}
	statuses := []string{model.StudentAlertOpen}
	switch f.Status {
	case "", model.StudentAlertOpen:
	case "all":
		statuses = model.StudentAlertStatuses
	case model.StudentAlertDismissed, model.StudentAlertAutoResolved:
		statuses = []string{f.Status}
	default:
		return nil, errInsightBadFilter("status không hợp lệ (open | dismissed | auto_resolved | all).")
	}
	page, pageSize := utils.NormalizePagination(f.Page, f.PageSize)
	out := &dto.StudentAlertListDTO{Items: []dto.StudentAlertDTO{}, Page: page, PageSize: pageSize,
		BySignal: map[string]int64{}, ByLevel: map[string]int64{}}
	classes, err := s.scopeClasses(ctx, actorID, f.ClassID)
	if err != nil {
		return nil, err
	}
	if len(classes) == 0 {
		return out, nil
	}
	// open_count: số cảnh báo đang mở của học viên trong lớp -> mức của học viên (alertLevelForCount).
	base := `FROM (SELECT a0.*, (SELECT COUNT(*) FROM student_alerts o WHERE o.class_id = a0.class_id AND o.student_id = a0.student_id
    AND o.status = 'open') AS open_count FROM student_alerts a0) a JOIN classes c ON c.id = a.class_id JOIN users u ON u.id = a.student_id AND u.deleted_at IS NULL
  LEFT JOIN courses co ON co.id = c.course_id
  WHERE a.class_id IN @classes AND a.status IN @statuses
   AND EXISTS (SELECT 1 FROM student_classes sc WHERE sc.class_id = a.class_id AND sc.student_id = a.student_id AND ` + insightActiveMembership + `)`
	args := map[string]interface{}{"classes": classes, "statuses": statuses}
	if f.CourseID != nil {
		base += ` AND c.course_id = @course`
		args["course"] = *f.CourseID
	}
	if f.StudentID != nil {
		base += ` AND a.student_id = @student`
		args["student"] = *f.StudentID
	}
	db := s.db.WithContext(ctx)
	// Đếm theo tín hiệu / mức trên bộ lọc chung (chưa áp signal/level) để client hiện số trên tab lọc.
	var groups []struct {
		Signal string
		Level  string
		N      int64
	}
	if err := db.Raw(`SELECT a.signal, CASE WHEN a.open_count >= 2 THEN 'high' WHEN a.open_count = 1 THEN 'medium' ELSE 'none' END AS level,
   COUNT(*) AS n `+base+` GROUP BY 1, 2`, args).Scan(&groups).Error; err != nil {
		return nil, fmt.Errorf("count alerts: %w", err)
	}
	for _, g := range groups {
		out.BySignal[g.Signal] += g.N
		out.ByLevel[g.Level] += g.N
		if (f.Signal == "" || f.Signal == g.Signal) && (f.Level == "" || f.Level == g.Level) {
			out.Total += g.N
		}
	}
	if f.Signal != "" {
		base += ` AND a.signal = @signal`
		args["signal"] = f.Signal
	}
	switch f.Level {
	case model.StudentAlertLevelHigh:
		base += ` AND a.open_count >= 2`
	case model.StudentAlertLevelMedium:
		base += ` AND a.open_count = 1`
	}
	args["limit"], args["offset"] = pageSize, (page-1)*pageSize
	var rows []alertQueryRow
	if err := db.Raw(`SELECT a.*, u.full_name AS student_name, u.user_name AS student_user_name, u.avatar_url AS student_avatar,
   c.name AS class_name, c.course_id, co.title AS course_title `+base+`
  ORDER BY a.open_count DESC, a.detected_at DESC, a.id
  LIMIT @limit OFFSET @offset`, args).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("list alerts: %w", err)
	}
	items, err := s.alertDTOs(ctx, rows)
	if err != nil {
		return nil, err
	}
	out.Items = items
	return out, nil
}

func insightName(fullName *string, userName string) string {
	if fullName != nil && strings.TrimSpace(*fullName) != "" {
		return strings.TrimSpace(*fullName)
	}
	return userName
}

// alertDTOs dựng DTO, kèm danh sách phụ huynh đang liên kết của từng học viên (một câu cho cả trang) để client làm
// nút "Nhắn phụ huynh".
func (s *StudentInsightService) alertDTOs(ctx context.Context, rows []alertQueryRow) ([]dto.StudentAlertDTO, error) {
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.StudentID)
	}
	parents, err := s.parentsOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]dto.StudentAlertDTO, 0, len(rows))
	for _, r := range rows {
		ps := parents[r.StudentID]
		if ps == nil {
			ps = []dto.InsightParentDTO{}
		}
		meta := json.RawMessage(r.Metadata)
		if len(meta) == 0 {
			meta = json.RawMessage("{}")
		}
		out = append(out, dto.StudentAlertDTO{ID: r.ID, Signal: r.Signal, StudentAlertLevel: alertLevelForCount(r.OpenCount), StudentOpenAlerts: r.OpenCount, Status: r.Status, Reason: r.Reason,
			Metadata: meta, DetectedAt: r.DetectedAt, EvaluatedAt: r.EvaluatedAt, ResolvedAt: r.ResolvedAt,
			ResolutionReason: r.ResolutionReason, DismissedAt: r.DismissedAt, DismissedBy: r.DismissedBy, DismissNote: r.DismissNote,
			Student: dto.InsightUserDTO{ID: r.StudentID, Name: insightName(r.StudentName, r.StudentUserName), UserName: r.StudentUserName, AvatarURL: r.StudentAvatar},
			Class:   dto.InsightClassDTO{ID: r.ClassID, Name: r.ClassName, CourseID: r.CourseID, CourseTitle: r.CourseTitle},
			Parents: ps})
	}
	return out, nil
}

// parentsOf: phụ huynh có liên kết ACTIVE của từng học viên (tài khoản phụ huynh còn hoạt động).
func (s *StudentInsightService) parentsOf(ctx context.Context, studentIDs []uuid.UUID) (map[uuid.UUID][]dto.InsightParentDTO, error) {
	out := map[uuid.UUID][]dto.InsightParentDTO{}
	if len(studentIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		StudentUserID uuid.UUID
		ParentUserID  uuid.UUID
		FullName      *string
		UserName      string
		AvatarURL     *string
		Relationship  string
	}
	if err := s.db.WithContext(ctx).Raw(`SELECT DISTINCT ON (p.student_user_id, p.parent_user_id) p.student_user_id, p.parent_user_id,
   u.full_name, u.user_name, u.avatar_url, p.relationship
  FROM parent_student_relations p JOIN users u ON u.id = p.parent_user_id AND u.deleted_at IS NULL AND u.is_active
  WHERE p.student_user_id IN ? AND p.status = ? ORDER BY p.student_user_id, p.parent_user_id, p.created_at`,
		studentIDs, model.ParentStudentStatusActive).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("load parents: %w", err)
	}
	for _, r := range rows {
		out[r.StudentUserID] = append(out[r.StudentUserID], dto.InsightParentDTO{ID: r.ParentUserID,
			Name: insightName(r.FullName, r.UserName), AvatarURL: r.AvatarURL, Relationship: r.Relationship})
	}
	return out, nil
}

// DismissAlert: POST /teachers/me/student-alerts/:id/dismiss — giảng viên bỏ qua một cảnh báo đang mở. Cảnh báo không
// thuộc lớp người gọi quản lý (hoặc học viên đã rời lớp) -> 404; đã đóng -> 409 STUDENT_ALERT_NOT_OPEN.
func (s *StudentInsightService) DismissAlert(ctx context.Context, actorID, alertID uuid.UUID, note *string) (*dto.StudentAlertDTO, error) {
	var a model.StudentAlert
	if err := s.db.WithContext(ctx).Take(&a, "id = ?", alertID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errInsightAlertNotFound
		}
		return nil, fmt.Errorf("load alert: %w", err)
	}
	// Thứ tự: quyền (404) -> học viên còn học lớp (404, như danh sách không hiện) -> lớp chưa lưu trữ (409) -> còn mở (409).
	if err := s.ensureManagesClass(ctx, actorID, a.ClassID, orgAlertWritePerms); err != nil {
		if errors.Is(err, errInsightClassNotFound) {
			return nil, errInsightAlertNotFound
		}
		return nil, err
	}
	if err := s.ensureStudentInClass(ctx, a.ClassID, a.StudentID); err != nil {
		if errors.Is(err, errInsightStudentNotFound) {
			return nil, errInsightAlertNotFound
		}
		return nil, err
	}
	if err := ensureClassWritable(ctx, s.classRepo, a.ClassID); err != nil {
		switch {
		case errors.Is(err, ErrClassArchived):
			return nil, errInsightClassArchived
		case errors.Is(err, ErrClassNotFound):
			return nil, errInsightAlertNotFound
		}
		return nil, err
	}
	if a.Status != model.StudentAlertOpen {
		return nil, ErrStudentAlertNotOpen
	}
	var trimmed *string
	if note != nil && strings.TrimSpace(*note) != "" {
		t := strings.TrimSpace(*note)
		trimmed = &t
	}
	now := s.now()
	res := s.db.WithContext(ctx).Model(&model.StudentAlert{}).Where("id = ? AND status = ?", a.ID, model.StudentAlertOpen).
		Updates(map[string]interface{}{"status": model.StudentAlertDismissed, "dismissed_at": now, "dismissed_by": actorID, "dismiss_note": trimmed})
	if res.Error != nil {
		return nil, fmt.Errorf("dismiss alert: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, ErrStudentAlertNotOpen
	}
	var rows []alertQueryRow
	if err := s.db.WithContext(ctx).Raw(`SELECT a.*, u.full_name AS student_name, u.user_name AS student_user_name, u.avatar_url AS student_avatar,
   c.name AS class_name, c.course_id, co.title AS course_title,
   (SELECT COUNT(*) FROM student_alerts o WHERE o.class_id = a.class_id AND o.student_id = a.student_id AND o.status = 'open') AS open_count
  FROM student_alerts a JOIN classes c ON c.id = a.class_id JOIN users u ON u.id = a.student_id LEFT JOIN courses co ON co.id = c.course_id
  WHERE a.id = ?`, a.ID).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("reload alert: %w", err)
	}
	if len(rows) == 0 {
		// Lớp/học viên bị xoá cứng giữa chừng: cảnh báo đã bỏ qua nhưng không còn gì để trả.
		return nil, errInsightAlertNotFound
	}
	items, err := s.alertDTOs(ctx, rows)
	if err != nil {
		return nil, err
	}
	return &items[0], nil
}

// ===== Danh sách học viên kèm chỉ số =====

// StudentInsightFilter: bộ lọc GET /teachers/me/student-insights.
type StudentInsightFilter struct {
	ClassID    *uuid.UUID
	CourseID   *uuid.UUID
	AlertLevel string // high (>= 2 cảnh báo mở) | medium (1) | none | any (có ít nhất một)
	Signal     string
	Query      string
	Sort       string
	Order      string
	Page       int
	PageSize   int
}

// insightSortColumns: khoá sắp xếp hợp lệ -> biểu thức SQL (danh sách trắng, không nối chuỗi người dùng vào SQL). Giá
// trị NULL (chưa có dữ liệu) luôn xếp cuối.
var insightSortColumns = map[string]string{
	"name":            "lower(COALESCE(NULLIF(u.full_name, ''), u.user_name))",
	"class":           "lower(c.name)",
	"attendance_rate": "attendance_rate",
	"submission_rate": "submission_rate",
	"avg_score":       "avg_score",
	"alert_level":     "open_alerts",
	"open_alerts":     "open_alerts",
	"last_active":     "m.last_active",
	"enrolled_at":     "s.enrolled_at",
}

type insightRow struct {
	StudentID      uuid.UUID
	FullName       *string
	UserName       string
	AvatarURL      *string
	ClassID        uuid.UUID
	ClassName      string
	ClassStatus    string // chỉ hồ sơ đọc cột này
	CourseID       *uuid.UUID
	CourseTitle    *string
	EnrolledAt     time.Time
	Attended       int
	Absent         int
	Excused        int
	AttendanceRate *float64
	DueCount       int
	SubmittedCount int
	SubmissionRate *float64
	AvgScore       *float64
	GradedCount    int
	OpenAlerts     int
	Signals        string
	LastActive     *time.Time
	HasParent      bool
	Total          int64
}

// metricsCTE: chỉ số của từng cặp (học viên, lớp) trong scope — dùng chung cho danh sách và hồ sơ. Cần tham số
// @classes, @now; CTE "s" (student_id, class_id, enrolled_at) do nơi gọi định nghĩa trước.
const metricsCTE = classAssignmentsCTE + `,
 att AS (
  SELECT s.student_id, s.class_id,
   COUNT(*) FILTER (WHERE sa.status IN ('present', 'late')) AS attended,
   COUNT(*) FILTER (WHERE sa.status = 'absent') AS absent,
   COUNT(*) FILTER (WHERE sa.status = 'excused') AS excused
  FROM s JOIN class_sessions cs ON cs.class_id = s.class_id AND cs.deleted_at IS NULL AND cs.status <> 'cancelled'
  JOIN session_attendances sa ON sa.session_id = cs.id AND sa.student_id = s.student_id
  GROUP BY s.student_id, s.class_id
 ),
 due AS (
  SELECT s.student_id, s.class_id, COUNT(*) AS due_count,
   COUNT(*) FILTER (WHERE EXISTS (SELECT 1 FROM submissions sb WHERE sb.assignment_id = ca.id AND sb.user_id = s.student_id AND sb.deleted_at IS NULL)) AS submitted_count
  FROM s JOIN ca ON ca.class_id = s.class_id AND ca.end_time IS NOT NULL AND ca.end_time < @now AND ca.end_time > s.enrolled_at
  GROUP BY s.student_id, s.class_id
 ),
 best AS (
  SELECT s.student_id, s.class_id, ca.id AS assignment_id, MAX(sb.score) AS score
  FROM s JOIN ca ON ca.class_id = s.class_id
  JOIN submissions sb ON sb.assignment_id = ca.id AND sb.user_id = s.student_id AND sb.deleted_at IS NULL AND sb.verdict <> 'pending'
  GROUP BY s.student_id, s.class_id, ca.id
 ),
 sc_avg AS (
  SELECT student_id, class_id, AVG(score)::float8 AS avg_score, COUNT(*) AS graded_count FROM best GROUP BY student_id, class_id
 ),
 al AS (
  SELECT a.student_id, a.class_id, COUNT(*) AS open_alerts,
   string_agg(DISTINCT a.signal, ',') AS signals
  FROM student_alerts a JOIN s ON s.student_id = a.student_id AND s.class_id = a.class_id
  WHERE a.status = 'open' GROUP BY a.student_id, a.class_id
 ),
 m AS (
  SELECT s.student_id, s.class_id, s.enrolled_at,
   COALESCE(att.attended, 0) AS attended, COALESCE(att.absent, 0) AS absent, COALESCE(att.excused, 0) AS excused,
   CASE WHEN COALESCE(att.attended, 0) + COALESCE(att.absent, 0) > 0
    THEN round(att.attended * 1000.0 / (att.attended + att.absent)) / 10 END::float8 AS attendance_rate,
   COALESCE(due.due_count, 0) AS due_count, COALESCE(due.submitted_count, 0) AS submitted_count,
   CASE WHEN COALESCE(due.due_count, 0) > 0 THEN round(due.submitted_count * 1000.0 / due.due_count) / 10 END::float8 AS submission_rate,
   round(sc_avg.avg_score::numeric, 1)::float8 AS avg_score, COALESCE(sc_avg.graded_count, 0) AS graded_count,
   COALESCE(al.open_alerts, 0) AS open_alerts, COALESCE(al.signals, '') AS signals
  FROM s LEFT JOIN att ON att.student_id = s.student_id AND att.class_id = s.class_id
  LEFT JOIN due ON due.student_id = s.student_id AND due.class_id = s.class_id
  LEFT JOIN sc_avg ON sc_avg.student_id = s.student_id AND sc_avg.class_id = s.class_id
  LEFT JOIN al ON al.student_id = s.student_id AND al.class_id = s.class_id
 )`

// lastActiveSQL: ngày học gần nhất (cửa sổ 90 ngày) của học viên — cùng định nghĩa "học" với learningActivityDays.
const lastActiveSQL = `(SELECT MAX(x.at) FROM (
   SELECT MAX(lp.last_accessed_at) AS at FROM lesson_progress lp WHERE lp.user_id = m.student_id AND lp.deleted_at IS NULL AND lp.status <> 'not_started' AND lp.last_accessed_at >= @since
   UNION ALL SELECT MAX(lp.completed_at) FROM lesson_progress lp WHERE lp.user_id = m.student_id AND lp.deleted_at IS NULL AND lp.completed_at >= @since
   UNION ALL SELECT MAX(ls.created_at) FROM learning_sessions ls WHERE ls.user_id = m.student_id AND ls.created_at >= @since
   UNION ALL SELECT MAX(sb.created_at) FROM submissions sb WHERE sb.user_id = m.student_id AND sb.deleted_at IS NULL AND sb.created_at >= @since
   UNION ALL SELECT MAX(pt.joined_at) FROM participants pt WHERE pt.user_id = m.student_id AND pt.deleted_at IS NULL AND pt.joined_at >= @since
   UNION ALL SELECT MAX(cs.date::timestamp AT TIME ZONE 'Asia/Ho_Chi_Minh') FROM session_attendances sa JOIN class_sessions cs ON cs.id = sa.session_id AND cs.deleted_at IS NULL
    WHERE sa.student_id = m.student_id AND sa.status IN ('present', 'late') AND cs.date >= CAST(@sinceDay AS date)
  ) x)`

// ListStudents: học viên (đang học) của các lớp người gọi quản lý, MỖI DÒNG một cặp (học viên, lớp) vì chỉ số tính theo
// lớp. Một câu SQL gộp (CTE) cho lọc + sắp xếp + phân trang + tổng; chuỗi ngày học chỉ tính cho các dòng của trang.
func (s *StudentInsightService) ListStudents(ctx context.Context, actorID uuid.UUID, f StudentInsightFilter) (*dto.StudentInsightListDTO, error) {
	page, pageSize := utils.NormalizePagination(f.Page, f.PageSize)
	out := &dto.StudentInsightListDTO{Items: []dto.StudentInsightRowDTO{}, Page: page, PageSize: pageSize}
	sortKey := f.Sort
	if sortKey == "" {
		sortKey = "alert_level"
	}
	sortExpr, ok := insightSortColumns[sortKey]
	if !ok {
		return nil, errInsightBadFilter("sort không hợp lệ.")
	}
	order := strings.ToLower(f.Order)
	switch order {
	case "":
		order = "asc"
		if sortKey == "alert_level" || sortKey == "open_alerts" {
			order = "desc"
		}
	case "asc", "desc":
	default:
		return nil, errInsightBadFilter("order không hợp lệ (asc | desc).")
	}
	switch f.AlertLevel {
	case "", "none", "any", model.StudentAlertLevelHigh, model.StudentAlertLevelMedium:
	default:
		return nil, errInsightBadFilter("alert_level không hợp lệ (high | medium | none | any).")
	}
	if f.Signal != "" && !containsString(model.StudentAlertSignals, f.Signal) {
		return nil, errInsightBadFilter("signal không hợp lệ.")
	}
	classes, err := s.scopeClasses(ctx, actorID, f.ClassID)
	if err != nil {
		return nil, err
	}
	if len(classes) == 0 {
		return out, nil
	}
	now := s.now()
	today := learningDayOf(now)
	sinceDay := addDays(today, -inactivityLookbackDays)
	args := map[string]interface{}{"classes": classes, "now": now, "since": vnDayStart(sinceDay), "sinceDay": sinceDay,
		"limit": pageSize, "offset": (page - 1) * pageSize}
	scope := `s AS (
  SELECT sc.student_id, sc.class_id, sc.enrolled_at FROM student_classes sc
  JOIN users su ON su.id = sc.student_id AND su.deleted_at IS NULL
  JOIN classes scl ON scl.id = sc.class_id
  WHERE sc.class_id IN @classes AND ` + insightActiveMembership
	if f.CourseID != nil {
		scope += ` AND scl.course_id = @course`
		args["course"] = *f.CourseID
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		// Tìm theo tên không phân biệt hoa/thường và dấu, cùng cách khớp với mọi ô tìm kiếm khác (utils.ApplyKeywordSearch).
		var matched []uuid.UUID
		query := s.db.WithContext(ctx).Model(&model.User{}).
			Where("users.id IN (SELECT student_id FROM student_classes WHERE class_id IN ?)", classes)
		if err := utils.ApplyKeywordSearch(query, q, "users.full_name", "users.user_name").Pluck("users.id", &matched).Error; err != nil {
			return nil, fmt.Errorf("search students: %w", err)
		}
		if len(matched) == 0 {
			return out, nil
		}
		scope += ` AND sc.student_id IN @matched`
		args["matched"] = matched
	}
	scope += `)`
	where := []string{"TRUE"}
	switch f.AlertLevel {
	case "":
	case "none":
		where = append(where, "m.open_alerts = 0")
	case "any":
		where = append(where, "m.open_alerts > 0")
	default:
		if f.AlertLevel == model.StudentAlertLevelHigh {
			where = append(where, "m.open_alerts >= 2")
		} else {
			where = append(where, "m.open_alerts = 1")
		}
	}
	if f.Signal != "" {
		where = append(where, "@signal = ANY(string_to_array(m.signals, ','))")
		args["signal"] = f.Signal
	}
	nulls := "NULLS LAST"
	// Ngày học gần nhất chỉ tính trong SQL khi sắp xếp theo nó (đắt: 6 nhánh mỗi dòng); khi đó dùng đúng giá trị hiển thị
	// (effectiveLastActive: ngày VN, không sớm hơn ngày vào lớp). Không thì chỉ tính cho các dòng của trang (bên dưới).
	lastActiveCol := "NULL::date"
	if sortKey == "last_active" {
		lastActiveCol = `GREATEST((` + lastActiveSQL + ` AT TIME ZONE 'Asia/Ho_Chi_Minh')::date, (m.enrolled_at AT TIME ZONE 'Asia/Ho_Chi_Minh')::date)`
	}
	filtered := `r AS (SELECT m.*, ` + lastActiveCol + ` AS last_active FROM m WHERE ` + strings.Join(where, " AND ") + `)`
	sql := `WITH ` + scope + `, ` + metricsCTE + `,
 ` + filtered + `
 SELECT m.*, u.full_name, u.user_name, u.avatar_url, c.name AS class_name, c.course_id, co.title AS course_title,
  EXISTS (SELECT 1 FROM parent_student_relations p JOIN users pu ON pu.id = p.parent_user_id AND pu.deleted_at IS NULL AND pu.is_active
   WHERE p.student_user_id = m.student_id AND p.status = 'active') AS has_parent,
  COUNT(*) OVER () AS total
 FROM r m JOIN users u ON u.id = m.student_id JOIN classes c ON c.id = m.class_id LEFT JOIN courses co ON co.id = c.course_id
 JOIN s ON s.student_id = m.student_id AND s.class_id = m.class_id
 ORDER BY ` + sortExpr + ` ` + order + ` ` + nulls + `, lower(COALESCE(NULLIF(u.full_name, ''), u.user_name)), m.student_id, m.class_id
 LIMIT @limit OFFSET @offset`
	var rows []insightRow
	if err := s.db.WithContext(ctx).Raw(sql, args).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("list student insights: %w", err)
	}
	if len(rows) == 0 {
		if page > 1 {
			// Trang vượt quá cuối: COUNT(*) OVER () không có dòng nào để mang tổng, đếm riêng.
			if err := s.db.WithContext(ctx).Raw(`WITH `+scope+`, `+metricsCTE+`, `+filtered+` SELECT COUNT(*) FROM r`, args).
				Scan(&out.Total).Error; err != nil {
				return nil, fmt.Errorf("count student insights: %w", err)
			}
		}
		return out, nil
	}
	out.Total = rows[0].Total
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.StudentID)
	}
	days, err := learningActivityDays(ctx, s.db, ids, today, inactivityLookbackDays)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		st := streakFromDays(days[r.StudentID], today)
		item := dto.StudentInsightRowDTO{
			Student:    dto.InsightUserDTO{ID: r.StudentID, Name: insightName(r.FullName, r.UserName), UserName: r.UserName, AvatarURL: r.AvatarURL},
			Class:      dto.InsightClassDTO{ID: r.ClassID, Name: r.ClassName, CourseID: r.CourseID, CourseTitle: r.CourseTitle},
			EnrolledAt: r.EnrolledAt, Metrics: metricsOf(r), AlertLevel: alertLevelForCount(r.OpenAlerts), OpenAlerts: r.OpenAlerts,
			Signals: splitSignals(r.Signals), CurrentStreak: st.current, HasParent: r.HasParent}
		if last := effectiveLastActive(st.last, r.EnrolledAt); last != "" {
			inactive := inactiveDaysSince(last, today)
			item.LastActiveDate, item.InactiveDays = &last, &inactive
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

func metricsOf(r insightRow) dto.StudentMetricsDTO {
	return dto.StudentMetricsDTO{AttendanceRate: r.AttendanceRate, Attended: r.Attended, Absent: r.Absent, Excused: r.Excused,
		SubmissionRate: r.SubmissionRate, DueAssignments: r.DueCount, Submitted: r.SubmittedCount, AvgScore: r.AvgScore, GradedCount: r.GradedCount}
}

func splitSignals(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// percent1: tỉ lệ phần trăm 1 chữ số thập phân (nil khi mẫu số 0).
func percent1(num, den int) *float64 {
	if den <= 0 {
		return nil
	}
	v := math.Round(float64(num)*1000/float64(den)) / 10
	return &v
}
