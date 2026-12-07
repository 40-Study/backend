package service

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
	"study.com/v1/internal/socket"
)

// LessonReminderService reads the current schedule, rather than trusting delayed task payloads.
// Rescheduling/cancelling therefore takes effect immediately. Notifications are persisted even
// when recipients are offline; deterministic IDs make concurrent workers and retries idempotent.
type LessonReminderService struct {
	db       *gorm.DB
	notifier *socket.Notifier

	// Bộ nhớ đệm tập phút nhắc đang được cấu hình (xem cachedReminderOffsets). loadOffsets mặc định đọc DB; test thay
	// bằng hàm đếm số lần gọi.
	offsetsMu       sync.Mutex
	offsetsCache    []int
	offsetsLoadedAt time.Time
	loadOffsets     func(ctx context.Context) ([]int, error)
}

func NewLessonReminderService(db *gorm.DB, notifier *socket.Notifier) *LessonReminderService {
	s := &LessonReminderService{db: db, notifier: notifier}
	s.loadOffsets = s.configuredReminderOffsets
	return s
}

type reminderOccurrence struct {
	ID            uuid.UUID
	ClassID       uuid.UUID
	HostID        *uuid.UUID
	Title         string
	StartsAt      time.Time
	ReferenceType string
	Status        string
}

const (
	// reminderGrace: nhắc chỉ phát trong 2 phút sau mốc (T−offset hoặc giờ bắt đầu). Worker chạy mỗi 30 giây nên đủ bù
	// một lần lỡ nhịp, mà không bắn một loạt nhắc muộn khi worker sống lại sau thời gian dài.
	reminderGrace = 2 * time.Minute
	// reminderMaxOffsetMinutes: phút nhắc trước lớn nhất (1 ngày), khớp validate max=1440 của PUT /reminders/settings
	// (UpdateReminderSettingDTO). Cửa sổ quét = offset lớn nhất đang được cấu hình cho MỌI người, nên trần thấp giữ mỗi
	// lượt quét (30 giây) chỉ đọc lịch của tối đa 1 ngày tới. Mobile hiện chỉ cho chọn 10/15/30/60, web chưa có màn này.
	// Dòng cũ có phút vượt trần thì phút đó bị bỏ qua.
	reminderMaxOffsetMinutes = 24 * 60
	// reminderOffsetsTTL: thời gian giữ tập phút nhắc trong bộ nhớ thay vì đọc reminder_settings mỗi 30 giây. Phải nhỏ
	// hơn reminderGrace trừ một nhịp quét (2 phút − 30 giây): người vừa lưu một mốc mới mà mốc đó tới hạn ngay thì lượt
	// nạp lại kế tiếp vẫn còn trong 2 phút ân hạn, không lỡ nhắc.
	reminderOffsetsTTL = time.Minute
)

// reminderPref: cấu hình nhắc HIỆU LỰC của một người cho một loại sự kiện.
type reminderPref struct {
	enabled bool
	offsets map[int]bool // phút nhắc trước hợp lệ (1..reminderMaxOffsetMinutes)
}

// effectiveReminderPref quy dòng reminder_settings (nil = chưa lưu) về cấu hình hiệu lực. Chưa lưu thì dùng đúng mặc
// định GET /reminders/settings trả về (bật, nhắc trước 15 phút) để màn cài đặt và bộ gửi luôn khớp nhau.
func effectiveReminderPref(row *model.ReminderSetting) reminderPref {
	if row == nil {
		offsets := map[int]bool{}
		for _, m := range defaultReminderBeforeMinutes {
			offsets[int(m)] = true
		}
		return reminderPref{enabled: true, offsets: offsets}
	}
	if !row.IsEnabled {
		return reminderPref{}
	}
	offsets := validReminderOffsets(row.RemindBeforeMinutes)
	if len(offsets) == 0 {
		// Dòng bật nhưng danh sách phút rỗng/toàn giá trị không hợp lệ (dòng lưu trước khi PUT có validate): dùng mặc
		// định 15 phút thay vì im lặng không nhắc, vì người dùng vẫn đang BẬT nhắc.
		return effectiveReminderPref(nil)
	}
	return reminderPref{enabled: true, offsets: offsets}
}

// validReminderOffsets bỏ phút <= 0 (giờ bắt đầu đã có nhắc "Đến giờ vào học" riêng) và phút vượt trần, gộp trùng.
func validReminderOffsets(minutes []int32) map[int]bool {
	offsets := map[int]bool{}
	for _, m := range minutes {
		if m > 0 && m <= reminderMaxOffsetMinutes {
			offsets[int(m)] = true
		}
	}
	return offsets
}

// reminderEventTypeOf: loại cấu hình (reminder_settings.event_type) áp cho một lịch. Buổi học và lịch tuần của lớp (kể
// cả buổi có phòng live gắn kèm) là "class"; chỉ buổi live lẻ không gắn buổi học mới theo cấu hình "livestream".
func reminderEventTypeOf(referenceType string) string {
	if referenceType == "livestream" {
		return "livestream"
	}
	return "class"
}

// dueReminderOffsets: trong các phút nhắc trước offsets, những phút có mốc T−phút vừa tới (trong reminderGrace) và
// buổi chưa bắt đầu. Trả tăng dần để thứ tự gửi ổn định.
func dueReminderOffsets(startsAt, now time.Time, offsets []int) []int {
	var due []int
	if !now.Before(startsAt) {
		return nil
	}
	for _, m := range offsets {
		threshold := startsAt.Add(-time.Duration(m) * time.Minute)
		if !now.Before(threshold) && now.Sub(threshold) <= reminderGrace {
			due = append(due, m)
		}
	}
	sort.Ints(due)
	return due
}

// reminderLeadText: "15 phút", "1 giờ", "1 giờ 30 phút", "1 ngày"... cho tiêu đề nhắc trước.
func reminderLeadText(minutes int) string {
	var parts []string
	if d := minutes / (24 * 60); d > 0 {
		parts = append(parts, fmt.Sprintf("%d ngày", d))
	}
	if h := minutes % (24 * 60) / 60; h > 0 {
		parts = append(parts, fmt.Sprintf("%d giờ", h))
	}
	if m := minutes % 60; m > 0 || len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("%d phút", m))
	}
	return strings.Join(parts, " ")
}

// configuredReminderOffsets: mọi phút nhắc trước có thể đến hạn của ai đó (mặc định 15 + phút của mọi cấu hình
// class/livestream đang bật), tăng dần. Cửa sổ quét co theo offset lớn nhất thật sự được dùng thay vì luôn quét tới
// trần. Sweep gọi qua cachedReminderOffsets để không đọc cả bảng mỗi 30 giây.
// cachedReminderOffsets: configuredReminderOffsets có bộ nhớ đệm reminderOffsetsTTL (theo đồng hồ của lượt quét). Lỗi
// đọc DB thì trả lỗi và không ghi đè bản đệm cũ.
func (s *LessonReminderService) cachedReminderOffsets(ctx context.Context, now time.Time) ([]int, error) {
	s.offsetsMu.Lock()
	defer s.offsetsMu.Unlock()
	if s.offsetsCache != nil && !now.Before(s.offsetsLoadedAt) && now.Sub(s.offsetsLoadedAt) < reminderOffsetsTTL {
		return s.offsetsCache, nil
	}
	offsets, err := s.loadOffsets(ctx)
	if err != nil {
		return nil, err
	}
	s.offsetsCache, s.offsetsLoadedAt = offsets, now
	return offsets, nil
}

func (s *LessonReminderService) configuredReminderOffsets(ctx context.Context) ([]int, error) {
	var configured []int32
	if err := s.db.WithContext(ctx).Raw(`SELECT DISTINCT m FROM reminder_settings rs, unnest(rs.remind_before_minutes) m
  WHERE rs.is_enabled AND rs.event_type IN ('class','livestream') AND m > 0 AND m <= ?`, reminderMaxOffsetMinutes).
		Scan(&configured).Error; err != nil {
		return nil, fmt.Errorf("read reminder offsets: %w", err)
	}
	set := validReminderOffsets(append(append([]int32(nil), defaultReminderBeforeMinutes...), configured...))
	offsets := make([]int, 0, len(set))
	for m := range set {
		offsets = append(offsets, m)
	}
	sort.Ints(offsets)
	return offsets, nil
}

// Phiên live gắn với một buổi học (tự tạo lúc T-15) được nhắc qua chính buổi đó (reference class_session), không
// nhắc lần hai qua phiên: id nhắc tất định theo buổi nên tạo phiên giữa chừng không sinh nhắc trùng.
//
// Nhắc theo reminder_settings của TỪNG người nhận: loại "class" cho buổi học/lịch tuần, "livestream" cho buổi live lẻ.
// Chưa lưu cấu hình thì nhắc trước 15 phút (mặc định GET trả về); đã tắt thì không nhận nhắc nào của loại đó (kể cả
// "Đến giờ vào học"); đã lưu phút khác (vd [60] hoặc [15, 1440]) thì nhắc đúng các mốc đó. Trước đây Sweep bỏ qua
// reminder_settings và luôn nhắc T−15 nên tắt nhắc hay đổi phút đều không có tác dụng.
func (s *LessonReminderService) Sweep(ctx context.Context, now time.Time) error {
	offsets, err := s.cachedReminderOffsets(ctx, now)
	if err != nil {
		return err
	}
	occurrences, err := s.dueOccurrences(ctx, now, offsets)
	if err != nil {
		return err
	}
	for _, occurrence := range occurrences {
		// Mốc nhắc của lịch: 0 = "Đến giờ vào học" (đã tới giờ bắt đầu), >0 = các phút nhắc trước vừa tới hạn của
		// ai đó. Người nhận nào thật sự nhận mốc nào do deliver lọc theo cấu hình của chính họ.
		var phases []int
		if !now.Before(occurrence.StartsAt) {
			phases = []int{0}
		} else {
			phases = dueReminderOffsets(occurrence.StartsAt, now, offsets)
		}
		if len(phases) == 0 {
			continue
		}
		// Phí sàn: lớp của đối tác đang hết hạn không nhắc giờ học (lớp đang tạm khoá).
		if classPartnerLocked(ctx, occurrence.ClassID) {
			continue
		}
		if err := s.deliver(ctx, occurrence, phases, now); err != nil {
			return err
		}
	}
	return nil
}

// dueOccurrences: lịch (live lẻ, buổi học, lịch tuần chưa sinh buổi) có giờ bắt đầu hoặc mốc T−offset (offsets tăng
// dần, khác rỗng) vừa tới trong reminderGrace.
func (s *LessonReminderService) dueOccurrences(ctx context.Context, now time.Time, offsets []int) ([]reminderOccurrence, error) {
	// Cửa sổ quét: từ 2 phút trước (bù worker lỡ nhịp) tới offset lớn nhất đang được cấu hình; điều kiện EXISTS cuối câu
	// chỉ giữ lịch có mốc nhắc (giờ bắt đầu hoặc T−offset nào đó) vừa tới, nên lịch xa không kéo về Go mỗi 30 giây.
	// Mọi giờ trong lịch là giờ Việt Nam.
	//
	// Buổi học được tạo khi đã tới giờ bắt đầu ("Dạy ngay" làm tròn giờ bắt đầu xuống phút hiện tại, hoặc tạo tay một buổi vừa
	// bắt đầu) không nhận nhắc nào: mọi mốc nhắc trước đã qua, còn "Đến giờ vào học" sẽ bắn ngay lúc tạo, trùng với thông báo
	// "Phòng học đã mở". Chỉ cần loại buổi tạo trong [giờ bắt đầu, giờ bắt đầu + reminderGrace]: tạo muộn hơn thì giờ bắt đầu đã
	// nằm ngoài cửa sổ quét nên vốn không được nhắc (và dữ liệu cũ/nhập lùi ngày, kể cả created_at NULL, không bị ảnh hưởng).
	from, to := now.Add(-reminderGrace), now.Add(time.Duration(offsets[len(offsets)-1])*time.Minute)
	var occurrences []reminderOccurrence
	err := s.db.WithContext(ctx).Raw(`
 WITH occurrences AS (
  SELECT l.id, l.class_id, l.host_id, l.title, l.scheduled_at AS starts_at, 'livestream' AS reference_type, l.status
  FROM livestream_sessions l JOIN classes c ON c.id = l.class_id
  WHERE l.deleted_at IS NULL AND c.deleted_at IS NULL AND c.status = 'active'
   AND l.status IN ('scheduled','live') AND l.scheduled_at BETWEEN @from AND @to
   AND NOT EXISTS (SELECT 1 FROM class_sessions lcs WHERE lcs.livestream_session_id = l.id AND lcs.deleted_at IS NULL)
   -- Phiên tạo tay trùng giờ một buổi của lớp (chưa gắn, sẽ được buổi nhận làm phòng lúc T-15, xem attachLivestream)
   -- được nhắc qua chính buổi đó, không nhắc lần hai bằng tiêu đề của phiên.
   AND NOT EXISTS (SELECT 1 FROM class_sessions ocs WHERE ocs.class_id = l.class_id AND ocs.deleted_at IS NULL
    AND ocs.livestream_session_id IS NULL AND ocs.status IN ('scheduled','in_progress')
    AND (ocs.date + ocs.start_time) AT TIME ZONE 'Asia/Ho_Chi_Minh' < COALESCE(l.scheduled_end_at, l.scheduled_at + interval '1 hour')
    AND (ocs.date + ocs.end_time) AT TIME ZONE 'Asia/Ho_Chi_Minh' > l.scheduled_at)
  UNION ALL
  SELECT cs.id, cs.class_id, cs.substitute_teacher_id, coalesce(cs.topic, c.name),
   (cs.date + cs.start_time) AT TIME ZONE 'Asia/Ho_Chi_Minh', 'class_session', cs.status
  FROM class_sessions cs JOIN classes c ON c.id = cs.class_id
  WHERE cs.deleted_at IS NULL AND c.deleted_at IS NULL AND c.status = 'active'
   AND cs.status IN ('scheduled','in_progress')
   AND (cs.date + cs.start_time) AT TIME ZONE 'Asia/Ho_Chi_Minh' BETWEEN @from AND @to
   AND (cs.created_at IS NULL OR cs.created_at < (cs.date + cs.start_time) AT TIME ZONE 'Asia/Ho_Chi_Minh'
    OR cs.created_at > (cs.date + cs.start_time) AT TIME ZONE 'Asia/Ho_Chi_Minh' + make_interval(secs => @grace_secs))
  UNION ALL
  SELECT sc.id, sc.class_id, NULL::uuid, c.name,
   (d.day::date + sc.start_time) AT TIME ZONE 'Asia/Ho_Chi_Minh', 'class_schedule', 'scheduled'
  FROM class_schedules sc JOIN classes c ON c.id = sc.class_id
  CROSS JOIN generate_series((CAST(@from AS timestamptz) AT TIME ZONE 'Asia/Ho_Chi_Minh')::date - 1,
    (CAST(@to AS timestamptz) AT TIME ZONE 'Asia/Ho_Chi_Minh')::date + 1, interval '1 day') d(day)
  WHERE sc.deleted_at IS NULL AND c.deleted_at IS NULL AND c.status = 'active' AND sc.is_active
   AND extract(dow FROM d.day) = sc.day_of_week AND d.day::date >= sc.effective_from
   AND (sc.effective_until IS NULL OR d.day::date <= sc.effective_until)
   AND NOT EXISTS (SELECT 1 FROM class_sessions cs WHERE cs.schedule_id = sc.id
    AND cs.deleted_at IS NULL AND cs.date = d.day::date)
   AND (d.day::date + sc.start_time) AT TIME ZONE 'Asia/Ho_Chi_Minh' BETWEEN @from AND @to
 ) SELECT * FROM occurrences o
 WHERE o.starts_at <= @now OR EXISTS (SELECT 1 FROM unnest(CAST(@offsets AS int[])) m
  WHERE o.starts_at - make_interval(mins => m) BETWEEN @from AND @now)`,
		map[string]interface{}{"from": from, "to": to, "now": now, "offsets": reminderOffsetsArray(offsets), "grace_secs": reminderGrace.Seconds()}).Scan(&occurrences).Error
	if err != nil {
		return nil, fmt.Errorf("read lesson reminders: %w", err)
	}
	return occurrences, nil
}

// reminderOffsetsArray đổi phút nhắc sang int[] của Postgres.
func reminderOffsetsArray(offsets []int) pq.Int64Array {
	arr := make(pq.Int64Array, len(offsets))
	for i, m := range offsets {
		arr[i] = int64(m)
	}
	return arr
}

// recipientReminderPrefs đọc cấu hình của loại eventType cho cả danh sách người nhận bằng MỘT câu (không N+1).
func (s *LessonReminderService) recipientReminderPrefs(ctx context.Context, recipients []uuid.UUID, eventType string) (map[uuid.UUID]reminderPref, error) {
	prefs := make(map[uuid.UUID]reminderPref, len(recipients))
	if len(recipients) == 0 {
		return prefs, nil
	}
	var rows []model.ReminderSetting
	if err := s.db.WithContext(ctx).Where("event_type = ? AND user_id IN ?", eventType, recipients).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("read reminder settings: %w", err)
	}
	saved := make(map[uuid.UUID]*model.ReminderSetting, len(rows))
	for i := range rows {
		saved[rows[i].UserID] = &rows[i]
	}
	for _, userID := range recipients {
		prefs[userID] = effectiveReminderPref(saved[userID])
	}
	return prefs, nil
}

// wantedReminderPhases: trong các mốc đang đến hạn của lịch, những mốc người này muốn nhận. Mốc 0 (giờ bắt đầu) theo
// công tắc bật/tắt của loại; mốc >0 phải nằm trong phút nhắc trước người đó đã chọn.
func wantedReminderPhases(pref reminderPref, phases []int) []int {
	if !pref.enabled {
		return nil
	}
	var wanted []int
	for _, phase := range phases {
		if phase == 0 || pref.offsets[phase] {
			wanted = append(wanted, phase)
		}
	}
	return wanted
}

func (s *LessonReminderService) deliver(ctx context.Context, occurrence reminderOccurrence, phases []int, now time.Time) error {
	var recipients []uuid.UUID
	// Class membership is authoritative. Never notify other classes enrolled in the same course.
	err := s.db.WithContext(ctx).Raw(`SELECT DISTINCT u.id FROM users u JOIN (
  SELECT teacher_id AS user_id FROM teacher_classes WHERE class_id = @class
  UNION SELECT student_id FROM student_classes WHERE class_id = @class AND status = 'active'
  UNION SELECT p.parent_user_id FROM parent_student_relations p
   JOIN student_classes sc ON sc.student_id = p.student_user_id AND sc.status = 'active'
   WHERE sc.class_id = @class AND p.status = 'active' AND p.can_view_attendance
  UNION SELECT CAST(@host AS uuid)
 ) r ON r.user_id = u.id WHERE u.deleted_at IS NULL AND u.is_active`,
		map[string]interface{}{"class": occurrence.ClassID, "host": occurrence.HostID}).Scan(&recipients).Error
	if err != nil {
		return fmt.Errorf("read reminder recipients: %w", err)
	}
	prefs, err := s.recipientReminderPrefs(ctx, recipients, reminderEventTypeOf(occurrence.ReferenceType))
	if err != nil {
		return err
	}
	when := occurrence.StartsAt.In(sessionDayZone).Format("15:04 · 02/01")
	// Khoá chống trùng gồm loại lịch (reference type), id lịch, giờ bắt đầu, người nhận và mốc phút: cùng người có
	// nhiều mốc (15 và 60) thì mỗi mốc một thông báo, còn worker chạy song song/thử lại cùng mốc không tạo bản trùng.
	baseKey := fmt.Sprintf("lesson-reminder:%s:%s:%d", occurrence.ReferenceType, occurrence.ID, occurrence.StartsAt.UnixNano())
	for _, userID := range recipients {
		wanted := wantedReminderPhases(prefs[userID], phases)
		if len(wanted) == 0 {
			continue
		}
		// QA4-N10: phụ huynh nhận MỘT nhắc nhở cho MỖI con trong lớp, ghi tên con (2 con cùng lớp thì vẫn phân
		// biệt được), mở màn chi tiết của con; không nhận quyền vào phòng.
		children, err := s.parentChildrenInClass(ctx, userID, occurrence.ClassID)
		if err != nil {
			return err
		}
		if len(children) > 0 {
			for _, mins := range wanted {
				title := reminderTitle(mins)
				for _, child := range children {
					childContent := childReminderContent(child.Name, occurrence.Title, when, mins)
					key := fmt.Sprintf("%s:%s:%d:child:%s", baseKey, userID, mins, child.ID)
					if err := s.save(ctx, key, userID, title, childContent, "child_schedule", child.ID, now); err != nil {
						return err
					}
				}
			}
			continue
		}
		var isTeacher int64
		if err := s.db.WithContext(ctx).Model(&model.TeacherClass{}).Where("class_id = ? AND teacher_id = ?", occurrence.ClassID, userID).Count(&isTeacher).Error; err != nil {
			return err
		}
		if occurrence.HostID != nil && *occurrence.HostID == userID {
			isTeacher = 1 // người dạy thay của buổi nhận nhắc như giảng viên
		}
		roomOpened := -1 // -1: chưa đọc receipt "Phòng học đã mở"
		for _, mins := range wanted {
			// Người đã THẬT SỰ nhận "Phòng học đã mở" của buổi (ClassSessionLiveRoomService) không nhận thêm nhắc "bắt đầu
			// sau N phút"; phòng chưa mở được (LiveKit lỗi, lớp không có giảng viên...) thì vẫn nhắc như cũ. Phụ huynh (nhánh
			// trên) không nhận thông báo phòng nên luôn được nhắc.
			if mins > 0 && occurrence.ReferenceType == "class_session" {
				if roomOpened < 0 {
					var opened int64
					if err := s.db.WithContext(ctx).Raw(`SELECT count(*) FROM live_room_opened_receipts r
  JOIN class_sessions cs ON cs.livestream_session_id = r.livestream_session_id
  WHERE cs.id = ? AND r.user_id = ?`, occurrence.ID, userID).Scan(&opened).Error; err != nil {
						return err
					}
					roomOpened = int(opened)
				}
				if roomOpened > 0 {
					continue
				}
			}
			content := studentReminderContent(occurrence.Title, when, mins)
			if isTeacher > 0 {
				// QA5 Q5-T07: giảng viên nhận câu theo giọng người dạy, không phải "vào lớp đúng giờ" của học viên.
				content = teacherReminderContent(occurrence.Title, when, mins)
			}
			referenceType := occurrence.ReferenceType
			if referenceType != "livestream" || mins > 0 || occurrence.Status != "live" {
				referenceType = "student_schedule"
				if isTeacher > 0 {
					referenceType = "teacher_schedule"
				}
			}
			key := fmt.Sprintf("%s:%s:%d", baseKey, userID, mins)
			if err := s.save(ctx, key, userID, reminderTitle(mins), content, referenceType, occurrence.ID, now); err != nil {
				return err
			}
		}
	}
	return nil
}

// reminderTitle: tiêu đề nhắc (mins > 0: nhắc trước mins phút, 0: đến giờ bắt đầu).
func reminderTitle(mins int) string {
	if mins > 0 {
		return "Lớp học bắt đầu sau " + reminderLeadText(mins)
	}
	return "Đến giờ vào học"
}

// studentReminderContent: câu nhắc học viên (mins > 0: nhắc trước).
func studentReminderContent(title, when string, mins int) string {
	if mins > 0 {
		return fmt.Sprintf("%s · %s. Chuẩn bị vào lớp nhé.", title, when)
	}
	return fmt.Sprintf("%s bắt đầu lúc %s. Hãy vào lớp đúng giờ.", title, when)
}

// childReminderContent là câu nhắc gửi phụ huynh cho một người con (mins > 0: nhắc trước).
func childReminderContent(childName, title, when string, mins int) string {
	subject := childReminderSubject(title)
	if mins > 0 {
		return fmt.Sprintf("%s có %s lúc %s.", childName, subject, when)
	}
	return fmt.Sprintf("%s có %s bắt đầu lúc %s.", childName, subject, when)
}

// childReminderSubject (Q9-PG-08): tiêu đề buổi đã mở đầu bằng "Buổi N: ..." thì giữ nguyên ("có Buổi 21: Pandas"),
// không thêm chữ "buổi" lần nữa; tiêu đề khác ("Python") vẫn đọc thành "buổi Python".
func childReminderSubject(title string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(title)), "buổi") {
		return strings.TrimSpace(title)
	}
	return "buổi " + title
}

// teacherReminderContent: câu nhắc dành cho giảng viên của lớp (mins>0: báo trước).
func teacherReminderContent(title, when string, mins int) string {
	if mins > 0 {
		return fmt.Sprintf("%s · %s. Buổi dạy sắp bắt đầu, hãy chuẩn bị bài giảng.", title, when)
	}
	return fmt.Sprintf("Buổi dạy %s bắt đầu lúc %s. Hãy vào lớp để bắt đầu buổi học.", title, when)
}

type reminderChild struct {
	ID   uuid.UUID
	Name string
}

// parentChildrenInClass: các con (liên kết active, được xem điểm danh, tài khoản còn hoạt động) của userID
// đang học lớp classID.
func (s *LessonReminderService) parentChildrenInClass(ctx context.Context, userID, classID uuid.UUID) ([]reminderChild, error) {
	var children []reminderChild
	err := s.db.WithContext(ctx).Raw(`SELECT DISTINCT u.id, COALESCE(NULLIF(u.full_name, ''), u.user_name) AS name
   FROM parent_student_relations p
   JOIN student_classes sc ON sc.student_id = p.student_user_id AND sc.status = 'active'
   JOIN users u ON u.id = p.student_user_id
   WHERE p.parent_user_id = ? AND p.status = 'active' AND p.can_view_attendance AND sc.class_id = ?
    AND u.deleted_at IS NULL AND u.is_active
   ORDER BY name`, userID, classID).Scan(&children).Error
	return children, err
}

// save ghi thông báo với id tất định từ key (worker chạy song song / thử lại không tạo bản trùng).
func (s *LessonReminderService) save(ctx context.Context, key string, userID uuid.UUID, title, content, referenceType string, referenceID uuid.UUID, now time.Time) error {
	notice := model.Notification{ID: uuid.NewSHA1(uuid.NameSpaceOID, []byte(key)), CreatedAt: now.UTC(), UserID: userID,
		Title: title, Content: content, NotificationType: "lesson_reminder", ReferenceType: &referenceType, ReferenceID: &referenceID}
	result := s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&notice)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 && s.notifier != nil {
		s.notifier.NotifyNewNotification(userID, notice.ID, title, content, notice.NotificationType, notice.ReferenceType, notice.ReferenceID)
	}
	return nil
}
