package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"reflect"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Job cảnh báo học viên (lịch đã chốt 04/12: mỗi sáng + sau mỗi buổi học kết thúc):
//   - RunAlertSweep (06:00 giờ VN mỗi ngày): duyệt mọi lớp active theo trang khoá (id);
//   - RunRecentSessionAlerts (mỗi 10 phút): chỉ tính lại các lớp có buổi học vừa kết thúc (giờ kết thúc trong 30 phút
//     qua) hoặc vừa được sửa điểm danh — hệ thống không có sự kiện "buổi học kết thúc" (trạng thái completed không được
//     ghi tự động), nên job quét theo giờ kết thúc. Mỗi buổi được tính lại vài lần trong 30 phút đó, bắt kịp điểm danh
//     nhập muộn; tính lại là idempotent.
// Với mỗi lớp: đọc dữ liệu của mọi học viên bằng vài câu gộp (không N+1), tính tín hiệu theo ngưỡng hiệu lực rồi đối chiếu
// với cảnh báo đã lưu: mở mới, cập nhật lý do, tự đóng, hoặc đánh dấu cảnh báo đã bỏ qua là "đã đạt lại" (cleared). An
// toàn khi nhiều instance cùng chạy: khoá Redis theo khung lịch (một lượt mỗi khung) và hai unique index của
// student_alerts (không bao giờ có hai cảnh báo mở cho cùng tín hiệu, không tạo lại cùng một lần xuất hiện).

const (
	// StudentAlertDailyCron: lịch quét toàn bộ (asynq scheduler chạy theo giờ VN).
	StudentAlertDailyCron = "0 6 * * *"
	// StudentAlertRecentInterval: chu kỳ quét lớp có buổi vừa kết thúc; recentSessionWindow: độ dài cửa sổ nhìn lại.
	StudentAlertRecentInterval = 10 * time.Minute
	// StudentAlertDailyTimeout / StudentAlertRecentTimeout: asynq.Timeout của hai task (đăng ký ở app).
	StudentAlertDailyTimeout  = 2 * time.Hour
	StudentAlertRecentTimeout = 9 * time.Minute
	recentSessionWindow       = 30 * time.Minute
	studentAlertClassBatch    = 200
	// Lý do tự đóng (student_alerts.resolution_reason).
	alertResolutionRecovered = "signal_recovered"
	alertResolutionDisabled  = "signal_disabled"
	alertResolutionLeft      = "left_class"
	// alertResolutionThreshold: giảng viên đổi ngưỡng, cảnh báo đang mở không còn đạt ngưỡng mới (nhưng chưa đạt lại).
	alertResolutionThreshold = "threshold_changed"
)

// StudentAlertSweepResult: số liệu một lượt (log + test).
type StudentAlertSweepResult struct {
	Classes, Opened, Updated, Closed, Errors int
	Skipped                                  bool // khung giờ này instance khác đã chạy
}

// tryWindowLock: khoá phân tán cho một khung lịch; không nhả khoá — hết khung khoá tự hết hạn, nên task trùng (mỗi
// instance có scheduler riêng) không chạy lại trong cùng khung. ok=true khi không có locker.
func (s *StudentInsightService) tryWindowLock(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	_, ok, err := s.tryLock(ctx, key, ttl)
	return ok, err
}

// tryLock: như tryWindowLock nhưng trả hàm nhả khoá (không bao giờ nil).
func (s *StudentInsightService) tryLock(ctx context.Context, key string, ttl time.Duration) (func(), bool, error) {
	noop := func() {}
	if s.locker == nil {
		return noop, true, nil
	}
	release, ok, err := s.locker.TryLock(ctx, key, ttl)
	if err != nil {
		return noop, false, fmt.Errorf("lock %s: %w", key, err)
	}
	if release == nil {
		release = noop
	}
	return release, ok, nil
}

// RunAlertSweep: lượt quét toàn bộ (mỗi sáng) tại now. Hai khoá Redis:
//   - khoá chạy (TTL = StudentAlertDailyTimeout + dư) giữ trong lúc quét, LUÔN nhả khi kết thúc (kể cả lỗi/huỷ), nên
//     task retry của asynq (hoặc instance khác) chạy được ngay sau khi lượt lỗi dừng; tiến trình chết giữa chừng thì
//     khoá tự hết hạn sau timeout;
//   - dấu "đã xong" theo ngày VN (20 giờ) chỉ đặt khi lượt chạy HẾT mà không lớp nào lỗi; các task trùng/lượt sau trong
//     ngày thấy dấu này thì bỏ qua.
//
// Duyệt lớp theo trang khoá (id) studentAlertClassBatch lớp một trang; tính lại là idempotent nên retry quét lại từ đầu.
func (s *StudentInsightService) RunAlertSweep(ctx context.Context, now time.Time) (StudentAlertSweepResult, error) {
	var res StudentAlertSweepResult
	day := learningDayOf(now)
	release, ok, err := s.tryLock(ctx, "lock:student-alert-sweep:run:"+day, StudentAlertDailyTimeout+5*time.Minute)
	if err != nil || !ok {
		res.Skipped = !ok
		return res, err
	}
	defer release()
	doneKey := "lock:student-alert-sweep:done:" + day
	// Kiểm tra dấu "đã xong" (SweepLocker chỉ có SET NX): lấy được thì chưa ai xong, nhả ngay; đang giữ khoá chạy nên
	// không instance nào chen vào giữa.
	releaseDone, free, err := s.tryLock(ctx, doneKey, time.Minute)
	if err != nil {
		return res, err
	}
	if !free {
		res.Skipped = true
		return res, nil
	}
	releaseDone()
	var after uuid.UUID
	for {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		var ids []uuid.UUID
		if err := s.db.WithContext(ctx).Raw(`SELECT id FROM classes WHERE deleted_at IS NULL AND status = 'active' AND id > ?
  ORDER BY id LIMIT ?`, after, studentAlertClassBatch).Scan(&ids).Error; err != nil {
			return res, fmt.Errorf("list classes for alert sweep: %w", err)
		}
		s.evaluateClasses(ctx, ids, now, &res)
		if len(ids) < studentAlertClassBatch {
			break
		}
		after = ids[len(ids)-1]
	}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	if res.Errors > 0 {
		return res, fmt.Errorf("student alert sweep: %d class(es) failed", res.Errors)
	}
	if _, _, err := s.tryLock(ctx, doneKey, 20*time.Hour); err != nil {
		log.Printf("[STUDENT-ALERT] đặt dấu đã quét ngày %s: %v", day, err)
	}
	return res, nil
}

func (s *StudentInsightService) evaluateClasses(ctx context.Context, ids []uuid.UUID, now time.Time, res *StudentAlertSweepResult) {
	locked := classesPartnerLocked(ctx, ids)
	for _, id := range ids {
		if ctx.Err() != nil || locked[id] {
			continue
		}
		counts, err := s.evaluateClass(ctx, id, now)
		if err != nil {
			res.Errors++
			log.Printf("[STUDENT-ALERT] lớp %s: %v", id, err)
			continue
		}
		res.Classes++
		res.Opened += counts.Opened
		res.Updated += counts.Updated
		res.Closed += counts.Closed
	}
}

// RunRecentSessionAlerts: tính lại các lớp active có buổi (chưa huỷ) kết thúc trong recentSessionWindow trước now, hoặc
// có điểm danh được ghi/sửa trong cửa sổ đó.
func (s *StudentInsightService) RunRecentSessionAlerts(ctx context.Context, now time.Time) (StudentAlertSweepResult, error) {
	var res StudentAlertSweepResult
	if ok, err := s.tryWindowLock(ctx, "lock:student-alert-recent:"+now.UTC().Truncate(StudentAlertRecentInterval).Format(time.RFC3339),
		StudentAlertRecentInterval); err != nil || !ok {
		res.Skipped = !ok
		return res, err
	}
	from := now.Add(-recentSessionWindow)
	// Hai nhánh, mỗi nhánh đi index riêng: buổi kết thúc trong cửa sổ chỉ có thể thuộc hôm nay/hôm qua (index
	// class_sessions.date), điểm danh vừa ghi/sửa đi idx_session_attendances_updated_at.
	var ids []uuid.UUID
	if err := s.db.WithContext(ctx).Raw(`SELECT DISTINCT c.id FROM classes c WHERE c.deleted_at IS NULL AND c.status = 'active' AND c.id IN (
   SELECT cs.class_id FROM class_sessions cs
    WHERE cs.deleted_at IS NULL AND cs.status <> 'cancelled' AND cs.date BETWEEN CAST(@yesterday AS date) AND CAST(@today AS date)
     AND ((cs.date + cs.end_time) AT TIME ZONE 'Asia/Ho_Chi_Minh') BETWEEN @from AND @now
   UNION
   SELECT cs.class_id FROM session_attendances sa JOIN class_sessions cs ON cs.id = sa.session_id AND cs.deleted_at IS NULL
    WHERE sa.updated_at >= @from AND sa.updated_at <= @now)
  ORDER BY c.id`, map[string]interface{}{"from": from, "now": now, "today": learningDayOf(now),
		"yesterday": learningDayOf(now.AddDate(0, 0, -1))}).Scan(&ids).Error; err != nil {
		return res, fmt.Errorf("list classes with recent sessions: %w", err)
	}
	s.evaluateClasses(ctx, ids, now, &res)
	return res, nil
}

// RecomputeClassAlerts: POST /teachers/me/student-alerts/recompute — tính lại ngay cho một lớp người gọi quản lý (sau khi
// đổi ngưỡng, hoặc khi không muốn chờ job).
func (s *StudentInsightService) RecomputeClassAlerts(ctx context.Context, actorID, classID uuid.UUID) (*dto.StudentAlertRecomputeDTO, error) {
	if err := s.ensureCanWriteClass(ctx, actorID, classID); err != nil {
		return nil, err
	}
	// Mỗi lớp tối đa 1 lần/phút (khoá Redis tự hết hạn, không nhả): tính lại đọc nhiều bảng cho cả lớp.
	if ok, err := s.tryWindowLock(ctx, "lock:student-alert-recompute:"+classID.String(), time.Minute); err != nil {
		return nil, err
	} else if !ok {
		return nil, errInsightRecomputeRateLimited
	}
	counts, err := s.evaluateClass(ctx, classID, s.now())
	if err != nil {
		return nil, err
	}
	return &counts, nil
}

type classStudentRef struct {
	StudentID  uuid.UUID
	EnrolledAt time.Time
}

// classSignalData: dữ liệu gộp của mọi học viên trong một lớp.
type classSignalData struct {
	students    []classStudentRef
	attendance  map[uuid.UUID][]attendanceSignalRow
	assignments map[uuid.UUID][]assignmentSignalRow
	scores      map[uuid.UUID][]scoreSignalRow
	evals       map[uuid.UUID]*evaluationSignalRow
	parents     map[uuid.UUID]bool
	activity    map[uuid.UUID][]string
}

// classAssignmentsCTE: bài tập của lớp — homework/project gắn thẳng lớp (assignments.class_id) và bài live của phiên live
// thuộc lớp (assignments.session_id -> livestream_sessions.class_id). Chỉ bài đã công bố, chưa xoá. ord = mốc sắp xếp
// (hạn nộp; bài không hạn lùi về lúc công bố/tạo).
const classAssignmentsCTE = `ca AS (
  SELECT a.id, a.title, a.type, a.end_time, COALESCE(a.end_time, a.published_at, a.created_at) AS ord,
   COALESCE(a.class_id, l.class_id) AS class_id
  FROM assignments a LEFT JOIN livestream_sessions l ON l.id = a.session_id AND a.class_id IS NULL
  WHERE a.deleted_at IS NULL AND a.is_published AND COALESCE(a.class_id, l.class_id) IN @classes
 )`

func (s *StudentInsightService) loadClassSignalData(ctx context.Context, classID uuid.UUID, courseID *uuid.UUID, now time.Time, today string) (*classSignalData, error) {
	db := s.db.WithContext(ctx)
	d := &classSignalData{attendance: map[uuid.UUID][]attendanceSignalRow{}, assignments: map[uuid.UUID][]assignmentSignalRow{},
		scores: map[uuid.UUID][]scoreSignalRow{}, evals: map[uuid.UUID]*evaluationSignalRow{}, parents: map[uuid.UUID]bool{}}
	if err := db.Raw(`SELECT sc.student_id, sc.enrolled_at FROM student_classes sc JOIN users u ON u.id = sc.student_id AND u.deleted_at IS NULL
  WHERE sc.class_id = ? AND `+insightActiveMembership+` ORDER BY sc.student_id`, classID).Scan(&d.students).Error; err != nil {
		return nil, fmt.Errorf("load class students: %w", err)
	}
	if len(d.students) == 0 {
		return d, nil
	}
	ids := make([]uuid.UUID, len(d.students))
	for i, st := range d.students {
		ids[i] = st.StudentID
	}

	// Struct quét phẳng (GORM không gán vào struct nhúng kiểu chưa export).
	var att []struct {
		StudentID uuid.UUID
		SessionID uuid.UUID
		Date      string
		Status    string
	}
	if err := db.Raw(`SELECT student_id, session_id, date, status FROM (
  SELECT sa.student_id, cs.id AS session_id, to_char(cs.date, 'YYYY-MM-DD') AS date, sa.status,
   row_number() OVER (PARTITION BY sa.student_id ORDER BY cs.date DESC, cs.start_time DESC, cs.id DESC) AS rn
  FROM session_attendances sa JOIN class_sessions cs ON cs.id = sa.session_id
  WHERE cs.class_id = @class AND cs.deleted_at IS NULL AND cs.status <> 'cancelled' AND sa.student_id IN @ids
 ) x WHERE rn <= @limit ORDER BY student_id, rn`,
		map[string]interface{}{"class": classID, "ids": ids, "limit": signalHistoryLimit}).Scan(&att).Error; err != nil {
		return nil, fmt.Errorf("load attendance: %w", err)
	}
	for _, r := range att {
		d.attendance[r.StudentID] = append(d.attendance[r.StudentID], attendanceSignalRow{SessionID: r.SessionID, Date: r.Date, Status: r.Status})
	}

	var due []struct {
		StudentID    uuid.UUID
		AssignmentID uuid.UUID
		Title        string
		Deadline     time.Time
		Submitted    bool
	}
	if err := db.Raw(`WITH `+classAssignmentsCTE+`
 SELECT student_id, assignment_id, title, deadline, submitted FROM (
  SELECT sc.student_id, ca.id AS assignment_id, ca.title, ca.end_time AS deadline,
   EXISTS (SELECT 1 FROM submissions sb WHERE sb.assignment_id = ca.id AND sb.user_id = sc.student_id AND sb.deleted_at IS NULL) AS submitted,
   row_number() OVER (PARTITION BY sc.student_id ORDER BY ca.end_time DESC, ca.id DESC) AS rn
  FROM student_classes sc JOIN ca ON ca.end_time IS NOT NULL AND ca.end_time < @now AND ca.end_time > sc.enrolled_at
  WHERE sc.class_id = @class AND sc.student_id IN @ids
 ) x WHERE rn <= @limit ORDER BY student_id, rn`,
		map[string]interface{}{"classes": []uuid.UUID{classID}, "class": classID, "ids": ids, "now": now, "limit": signalHistoryLimit}).
		Scan(&due).Error; err != nil {
		return nil, fmt.Errorf("load due assignments: %w", err)
	}
	for _, r := range due {
		d.assignments[r.StudentID] = append(d.assignments[r.StudentID], assignmentSignalRow{AssignmentID: r.AssignmentID, Title: r.Title,
			Deadline: r.Deadline, Submitted: r.Submitted})
	}

	var scores []struct {
		StudentID    uuid.UUID
		AssignmentID uuid.UUID
		Title        string
		Score        float64
	}
	if err := db.Raw(`WITH `+classAssignmentsCTE+`
 SELECT student_id, assignment_id, title, score FROM (
  SELECT sb.user_id AS student_id, ca.id AS assignment_id, ca.title, MAX(sb.score)::float8 AS score,
   row_number() OVER (PARTITION BY sb.user_id ORDER BY ca.ord DESC, ca.id DESC) AS rn
  FROM submissions sb JOIN ca ON ca.id = sb.assignment_id
  WHERE sb.user_id IN @ids AND sb.deleted_at IS NULL AND sb.verdict <> 'pending'
  GROUP BY sb.user_id, ca.id, ca.title, ca.ord
 ) x WHERE rn <= 20 ORDER BY student_id, rn`,
		map[string]interface{}{"classes": []uuid.UUID{classID}, "ids": ids}).Scan(&scores).Error; err != nil {
		return nil, fmt.Errorf("load graded scores: %w", err)
	}
	for _, r := range scores {
		d.scores[r.StudentID] = append(d.scores[r.StudentID], scoreSignalRow{AssignmentID: r.AssignmentID, Title: r.Title, Score: r.Score})
	}

	var evals []struct {
		StudentID       uuid.UUID
		ID              uuid.UUID
		SessionTitle    string
		OverallScore    int
		PerformanceBand string
		CreatedAt       time.Time
	}
	if err := db.Raw(`SELECT DISTINCT ON (se.student_id) se.student_id, se.id, se.session_title, se.overall_score, se.performance_band, se.created_at
  FROM session_evaluations se
  WHERE se.student_id IN @ids AND (se.class_id = @class OR (se.class_id IS NULL AND se.course_id = CAST(@course AS uuid)))
  ORDER BY se.student_id, se.created_at DESC, se.id DESC`,
		map[string]interface{}{"ids": ids, "class": classID, "course": courseID}).Scan(&evals).Error; err != nil {
		return nil, fmt.Errorf("load latest evaluations: %w", err)
	}
	for i := range evals {
		r := evals[i]
		d.evals[r.StudentID] = &evaluationSignalRow{ID: r.ID, SessionTitle: r.SessionTitle, OverallScore: r.OverallScore,
			PerformanceBand: r.PerformanceBand, CreatedAt: r.CreatedAt}
	}

	withParent, err := studentsWithParent(ctx, s.db, ids)
	if err != nil {
		return nil, err
	}
	d.parents = withParent

	if d.activity, err = learningActivityDays(ctx, s.db, ids, today, inactivityLookbackDays); err != nil {
		return nil, err
	}
	return d, nil
}

// studentsWithParent: học viên có ít nhất một liên kết phụ huynh ACTIVE (tài khoản phụ huynh còn hoạt động).
func studentsWithParent(ctx context.Context, db *gorm.DB, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := map[uuid.UUID]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []uuid.UUID
	if err := db.WithContext(ctx).Raw(`SELECT DISTINCT p.student_user_id FROM parent_student_relations p
  JOIN users u ON u.id = p.parent_user_id AND u.deleted_at IS NULL AND u.is_active
  WHERE p.student_user_id IN ? AND p.status = ?`, ids, model.ParentStudentStatusActive).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("load parent links: %w", err)
	}
	for _, id := range rows {
		out[id] = true
	}
	return out, nil
}

// effectiveLastActive: ngày học gần nhất, nhưng không sớm hơn ngày vào lớp (học viên mới vào lớp chưa học không bị coi là
// "nghỉ" từ trước khi vào lớp). "" khi không có cả hai.
func effectiveLastActive(last string, enrolledAt time.Time) string {
	enrolled := ""
	if !enrolledAt.IsZero() {
		enrolled = learningDayOf(enrolledAt)
	}
	if last == "" || (enrolled != "" && enrolled > last) {
		return enrolled
	}
	return last
}

// evaluateClass tính và đối chiếu cảnh báo của một lớp.
func (s *StudentInsightService) evaluateClass(ctx context.Context, classID uuid.UUID, now time.Time) (dto.StudentAlertRecomputeDTO, error) {
	counts := dto.StudentAlertRecomputeDTO{ClassID: classID}
	var class model.Class
	if err := s.db.WithContext(ctx).Select("id", "course_id", "status").Take(&class, "id = ?", classID).Error; err != nil {
		return counts, fmt.Errorf("load class: %w", err)
	}
	today := learningDayOf(now)
	data, err := s.loadClassSignalData(ctx, classID, class.CourseID, now, today)
	if err != nil {
		return counts, err
	}
	layers, err := s.classThresholdLayers(ctx, classID)
	if err != nil {
		return counts, err
	}
	overrides, err := s.studentThresholdRowsOfClass(ctx, classID)
	if err != nil {
		return counts, err
	}
	var existing []model.StudentAlert
	if err := s.db.WithContext(ctx).Where("class_id = ? AND (status = ? OR (status = ? AND cleared_at IS NULL))",
		classID, model.StudentAlertOpen, model.StudentAlertDismissed).Find(&existing).Error; err != nil {
		return counts, fmt.Errorf("load existing alerts: %w", err)
	}
	type key struct {
		student uuid.UUID
		signal  string
	}
	open, dismissed := map[key]*model.StudentAlert{}, map[key][]*model.StudentAlert{}
	for i := range existing {
		a := &existing[i]
		k := key{a.StudentID, a.Signal}
		if a.Status == model.StudentAlertOpen {
			open[k] = a
		} else {
			dismissed[k] = append(dismissed[k], a)
		}
	}

	members := map[uuid.UUID]bool{}
	for _, st := range data.students {
		members[st.StudentID] = true
		th, _ := resolveAlertThresholds(append(append([]thresholdLayer(nil), layers...),
			thresholdLayer{source: thresholdSourceStudent, row: overrides[st.StudentID]})...)
		days := data.activity[st.StudentID]
		streak := streakFromDays(days, today)
		in := studentSignalInput{attendance: data.attendance[st.StudentID], assignments: data.assignments[st.StudentID],
			scores: data.scores[st.StudentID], latestEval: data.evals[st.StudentID], hasParent: data.parents[st.StudentID],
			lastActive: effectiveLastActive(streak.last, st.EnrolledAt), streak: streak.current}
		for _, ev := range evaluateStudentSignals(in, th, today) {
			k := key{st.StudentID, ev.signal}
			if a := open[k]; a != nil && ev.enabled && !ev.active && !ev.isRecovered(json.RawMessage(a.Metadata)) &&
				activeUnderStoredThreshold(ev.signal, in, th, today, json.RawMessage(a.Metadata)) {
				// Còn đúng theo ngưỡng lúc mở nhưng không đạt ngưỡng hiện tại: ngưỡng đã đổi.
				if err := s.closeAlert(ctx, a, alertResolutionThreshold, now, &counts); err != nil {
					return counts, err
				}
				continue
			}
			if err := s.applySignal(ctx, classID, st.StudentID, ev, open[k], dismissed[k], now, &counts); err != nil {
				return counts, err
			}
		}
	}
	// Học viên không còn học lớp: đóng cảnh báo đang mở của họ.
	for k, a := range open {
		if !members[k.student] {
			if err := s.closeAlert(ctx, a, alertResolutionLeft, now, &counts); err != nil {
				return counts, err
			}
		}
	}
	return counts, nil
}

func (s *StudentInsightService) applySignal(ctx context.Context, classID, studentID uuid.UUID, ev signalEval, open *model.StudentAlert,
	dismissed []*model.StudentAlert, now time.Time, counts *dto.StudentAlertRecomputeDTO) error {
	db := s.db.WithContext(ctx)
	switch {
	case !ev.enabled:
		if open != nil {
			return s.closeAlert(ctx, open, alertResolutionDisabled, now, counts)
		}
		return nil
	case ev.active:
		meta, err := json.Marshal(ev.meta)
		if err != nil {
			return err
		}
		if open != nil {
			// Giữ occurrence_key, detected_at và mốc so sánh lúc phát hiện (score_drop: previous_avg); chỉ cập nhật lý
			// do/metadata theo dữ liệu mới nhất, và chỉ khi có thay đổi (lượt quét không đổi gì thì không ghi).
			if meta, err = keepAlertBaseline(ev.signal, json.RawMessage(open.Metadata), meta); err != nil {
				return err
			}
			if open.Reason == ev.reason && sameJSON(json.RawMessage(open.Metadata), meta) {
				return nil
			}
			if err := db.Model(&model.StudentAlert{}).Where("id = ? AND status = ?", open.ID, model.StudentAlertOpen).
				Updates(map[string]interface{}{"reason": ev.reason, "metadata": datatypes.JSON(meta), "evaluated_at": now}).Error; err != nil {
				return fmt.Errorf("update alert: %w", err)
			}
			counts.Updated++
			return nil
		}
		if episodeSignals[ev.signal] && len(dismissed) > 0 {
			return nil // đợt đã bị bỏ qua và chưa đạt lại
		}
		row := model.StudentAlert{ClassID: classID, StudentID: studentID, Signal: ev.signal, OccurrenceKey: ev.key,
			Status: model.StudentAlertOpen, Reason: ev.reason, Metadata: datatypes.JSON(meta),
			DetectedAt: now, EvaluatedAt: now}
		// ON CONFLICT DO NOTHING trên cả hai unique index: cùng lần xuất hiện đã có dòng (đã bỏ qua / đã tự đóng), hoặc
		// instance khác vừa mở — không tạo thêm.
		res := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
		if res.Error != nil {
			return fmt.Errorf("open alert: %w", res.Error)
		}
		if res.RowsAffected == 1 {
			counts.Opened++
		}
		return nil
	default:
		if open != nil && ev.isRecovered(json.RawMessage(open.Metadata)) {
			if err := s.closeAlert(ctx, open, alertResolutionRecovered, now, counts); err != nil {
				return err
			}
		}
		for _, d := range dismissed {
			if ev.isRecovered(json.RawMessage(d.Metadata)) {
				if err := db.Model(&model.StudentAlert{}).Where("id = ? AND cleared_at IS NULL", d.ID).
					Update("cleared_at", now).Error; err != nil {
					return fmt.Errorf("clear dismissed alert: %w", err)
				}
			}
		}
		return nil
	}
}

// closeAlert tự đóng một cảnh báo đang mở. occurrence_key được đổi thành "<key>#closed:<id>": chỉ cảnh báo ĐÃ BỎ QUA
// mới chặn tạo lại cùng lần xuất hiện; cảnh báo tự đóng (đạt lại, tắt tín hiệu, rời lớp, đổi ngưỡng) không chặn — bật lại
// tín hiệu, vào lại lớp, hay cùng điều kiện quay lại (vd gỡ phụ huynh trong ngày) thì cảnh báo mới được mở.
func (s *StudentInsightService) closeAlert(ctx context.Context, a *model.StudentAlert, reason string, now time.Time, counts *dto.StudentAlertRecomputeDTO) error {
	res := s.db.WithContext(ctx).Model(&model.StudentAlert{}).Where("id = ? AND status = ?", a.ID, model.StudentAlertOpen).
		Updates(map[string]interface{}{"status": model.StudentAlertAutoResolved, "resolved_at": now, "resolution_reason": reason,
			"evaluated_at": now, "occurrence_key": gorm.Expr("occurrence_key || '#closed:' || id::text")})
	if res.Error != nil {
		return fmt.Errorf("resolve alert: %w", res.Error)
	}
	if res.RowsAffected == 1 {
		counts.Closed++
	}
	return nil
}

// keepAlertBaseline: score_drop giữ previous_avg của lúc phát hiện (mốc tự đóng), không ghi đè bằng TB trước mới.
func keepAlertBaseline(signal string, stored json.RawMessage, fresh []byte) ([]byte, error) {
	if signal != model.StudentAlertSignalScoreDrop {
		return fresh, nil
	}
	var old, cur map[string]any
	if json.Unmarshal(stored, &old) != nil || old["previous_avg"] == nil {
		return fresh, nil
	}
	if err := json.Unmarshal(fresh, &cur); err != nil {
		return nil, err
	}
	cur["previous_avg"] = old["previous_avg"]
	return json.Marshal(cur)
}

// sameJSON: hai JSON cùng giá trị (jsonb trả về đã chuẩn hoá thứ tự/khoảng trắng nên không so chuỗi).
func sameJSON(a json.RawMessage, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}
