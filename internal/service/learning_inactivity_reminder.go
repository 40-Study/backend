package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// Nhắc học kiểu Duolingo (job mỗi giờ, chỉ gửi trong khung tối giờ VN):
//   - nghỉ 1-2 ngày (hôm nay chưa học): nhắc nhẹ cho học viên, nêu chuỗi ngày học sắp mất;
//   - nghỉ từ 3 ngày: nhắc mạnh hơn; tối đa 1 nhắc/ngày cho mỗi học viên (gộp mọi loại), dừng sau inactivityStudentMaxDays;
//   - nghỉ đủ 7 ngày: báo phụ huynh đang liên kết (được xem tiến độ) MỘT lần cho mỗi đợt nghỉ. Giảng viên thấy học viên ở
//     danh sách "Học viên cần chú ý" qua tín hiệu inactive của job cảnh báo (ngưỡng mặc định 7 ngày, sửa được).
//
// "Số ngày nghỉ" = hôm nay − ngày học hiệu lực (ngày học gần nhất, không sớm hơn ngày vào lớp gần nhất). Chỉ xét học
// viên đang học ít nhất một lớp active. Học viên tắt "push_streak_reminders" không nhận nhắc (bản ghi lẫn realtime);
// thông báo phụ huynh không tắt được (như mọi thông báo child_*).
//
// Idempotent + an toàn nhiều instance: khoá Redis theo giờ, và sổ learning_inactivity_notices có notice_key duy nhất
// ("student:<id>:<ngày VN>", "parent:<học viên>:<phụ huynh>:<ngày học gần nhất>") ghi CÙNG transaction với thông báo (id
// thông báo tất định theo khoá); chạy lại/hai instance cùng lúc không gửi trùng.

const (
	// inactivityReminderHour: giờ VN bắt đầu gửi trong ngày (buổi tối, như Duolingo: còn kịp học trước nửa đêm). Các lượt
	// sau trong tối bù lượt lỗi; cap 1/ngày giữ chỉ một nhắc.
	inactivityReminderHour = 18
	// inactivityStudentMaxDays: sau ngần này ngày nghỉ thì thôi nhắc học viên (tránh spam người đã bỏ học hẳn).
	inactivityStudentMaxDays = 30
	// inactivityParentDay / inactivityParentWindowEnd: báo phụ huynh khi nghỉ đủ 7 ngày; job lỡ vài ngày vẫn bù tới ngày
	// 10, quá nữa thì bỏ (không báo dồn cho các đợt nghỉ rất cũ lúc mới bật tính năng).
	inactivityParentDay       = 7
	inactivityParentWindowEnd = 10
	inactivityStudentBatch    = 500
	InactivityReminderEvery   = time.Hour
	// InactivityReminderTimeout: asynq.Timeout của task nhắc học (ngắn hơn chu kỳ).
	InactivityReminderTimeout = 50 * time.Minute
)

// InactivityReminderResult: số liệu một lượt (log + test).
type InactivityReminderResult struct {
	Students, StudentNotices, ParentNotices, Errors int
	Skipped                                         bool // ngoài khung giờ, hoặc instance khác đã chạy khung giờ này
}

// inactivityStudentNotice (hàm thuần): loại + nội dung nhắc học viên theo số ngày nghỉ; ok=false khi không nhắc.
func inactivityStudentNotice(inactiveDays, streak int) (kind, title, content string, ok bool) {
	switch {
	case inactiveDays <= 0 || inactiveDays > inactivityStudentMaxDays:
		return "", "", "", false
	case inactiveDays == 1 && streak > 0:
		return model.InactivityNoticeStudentGentle, fmt.Sprintf("Chuỗi %d ngày học sắp mất!", streak),
			"Hôm nay bạn chưa học. Học một bài ngắn trước nửa đêm để giữ chuỗi nhé.", true
	case inactiveDays == 1:
		return model.InactivityNoticeStudentGentle, "Hôm nay mình học gì nhỉ?",
			"Học một bài ngắn hôm nay để bắt đầu chuỗi ngày học nhé.", true
	case inactiveDays == 2:
		return model.InactivityNoticeStudentGentle, "Chuỗi ngày học của bạn sắp mất",
			"Bạn đã nghỉ 2 ngày. Quay lại học một bài ngắn hôm nay để không mất nhịp nhé.", true
	default:
		return model.InactivityNoticeStudentStrong, fmt.Sprintf("Bạn đã nghỉ học %d ngày", inactiveDays),
			"Lớp học đang chờ bạn! Chỉ cần 10 phút hôm nay để bắt đầu lại chuỗi ngày học.", true
	}
}

type inactivityStudentRow struct {
	StudentID      uuid.UUID
	LatestEnrolled time.Time
	FullName       *string
	UserName       string
}

// RunInactivityReminders: một lượt job nhắc học tại now.
func (s *StudentInsightService) RunInactivityReminders(ctx context.Context, now time.Time) (InactivityReminderResult, error) {
	var res InactivityReminderResult
	if now.In(vnZone).Hour() < inactivityReminderHour {
		res.Skipped = true
		return res, nil
	}
	if ok, err := s.tryWindowLock(ctx, "lock:learning-inactivity-reminders:"+now.UTC().Truncate(InactivityReminderEvery).Format(time.RFC3339),
		InactivityReminderEvery); err != nil || !ok {
		res.Skipped = !ok
		return res, err
	}
	today := learningDayOf(now)
	var after uuid.UUID
	for {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		var batch []inactivityStudentRow
		if err := s.db.WithContext(ctx).Raw(`SELECT sc.student_id, MAX(sc.enrolled_at) AS latest_enrolled, u.full_name, u.user_name
  FROM student_classes sc JOIN classes c ON c.id = sc.class_id AND c.deleted_at IS NULL AND c.status = 'active'
  JOIN users u ON u.id = sc.student_id AND u.deleted_at IS NULL AND u.is_active
  WHERE `+insightActiveMembership+` AND sc.student_id > ?
  GROUP BY sc.student_id, u.full_name, u.user_name ORDER BY sc.student_id LIMIT ?`, after, inactivityStudentBatch).Scan(&batch).Error; err != nil {
			return res, fmt.Errorf("list students for reminders: %w", err)
		}
		if len(batch) == 0 {
			return res, nil
		}
		nextAfter := batch[len(batch)-1].StudentID
		full := len(batch) == inactivityStudentBatch
		// Học viên đã có lượt nhắc hôm nay (lượt chạy trước trong ngày đã xử lý cả học viên lẫn phụ huynh): bỏ qua trước
		// khi tính hoạt động học, để các lượt 19h-23h không đọc lại hoạt động của họ.
		batch, err := s.dropRemindedToday(ctx, batch, today)
		if err != nil {
			return res, err
		}
		ids := make([]uuid.UUID, len(batch))
		for i, b := range batch {
			ids[i] = b.StudentID
		}
		days, err := learningActivityDays(ctx, s.db, ids, today, inactivityLookbackDays)
		if err != nil {
			return res, err
		}
		muted, err := s.streakRemindersMuted(ctx, ids)
		if err != nil {
			return res, err
		}
		type parentDue struct {
			studentID      uuid.UUID
			name           string
			days           int
			last           string
			fromEnrollment bool // chưa có hoạt động học nào kể từ khi vào lớp (last = ngày vào lớp)
		}
		var parentsDue []parentDue
		for _, b := range batch {
			res.Students++
			st := streakFromDays(days[b.StudentID], today)
			last := effectiveLastActive(st.last, b.LatestEnrolled)
			inactive := inactiveDaysSince(last, today)
			// Học viên tắt push_streak_reminders: vẫn lưu thông báo trong hộp thư nhưng không đẩy realtime (cùng quy ước
			// notification_push_preferences.go).
			if kind, title, content, ok := inactivityStudentNotice(inactive, st.current); ok {
				data := map[string]any{"inactive_days": inactive, "last_active_date": last, "current_streak": st.current,
					"stage": reminderStageFor(inactive)}
				sent, err := s.sendInactivityNotice(ctx, fmt.Sprintf("student:%s:%s", b.StudentID, today), b.StudentID, b.StudentID, kind,
					inactive, last, "streak", "learning_streak", title, content, data, now, !muted[b.StudentID])
				if err != nil {
					res.Errors++
					log.Printf("[INACTIVITY] nhắc học viên %s lỗi: %v", b.StudentID, err)
				} else if sent {
					res.StudentNotices++
				}
			}
			if inactive >= inactivityParentDay && inactive <= inactivityParentWindowEnd {
				parentsDue = append(parentsDue, parentDue{b.StudentID, insightName(b.FullName, b.UserName), inactive, last, st.last != last})
			}
		}
		if len(parentsDue) > 0 {
			dueIDs := make([]uuid.UUID, len(parentsDue))
			for i, p := range parentsDue {
				dueIDs[i] = p.studentID
			}
			parents, err := s.progressParentsOf(ctx, dueIDs)
			if err != nil {
				return res, err
			}
			for _, p := range parentsDue {
				for _, parentID := range parents[p.studentID] {
					title := fmt.Sprintf("%s đã nghỉ học %d ngày", p.name, p.days)
					content := fmt.Sprintf("%s chưa học bài nào trên 40Study từ ngày %s. Bạn hãy nhắc con quay lại học nhé.", p.name, viDate(p.last))
					if p.fromEnrollment {
						title = fmt.Sprintf("%s chưa học %d ngày", p.name, p.days)
						content = fmt.Sprintf("%s chưa có hoạt động học kể từ khi vào lớp ngày %s. Bạn hãy nhắc con bắt đầu học nhé.", p.name, viDate(p.last))
					}
					data := map[string]any{"child_id": p.studentID, "child_name": p.name, "inactive_days": p.days, "last_active_date": p.last,
						"since_enrollment": p.fromEnrollment}
					sent, err := s.sendInactivityNotice(ctx, fmt.Sprintf("parent:%s:%s:%s", p.studentID, parentID, p.last), p.studentID, parentID,
						model.InactivityNoticeParent, p.days, p.last, model.NotificationTypeChildInactive, "user", title, content, data, now, true)
					if err != nil {
						res.Errors++
						log.Printf("[INACTIVITY] báo phụ huynh %s của %s lỗi: %v", parentID, p.studentID, err)
					} else if sent {
						res.ParentNotices++
					}
				}
			}
		}
		if !full {
			return res, nil
		}
		after = nextAfter
	}
}

// dropRemindedToday bỏ khỏi batch học viên đã có dòng sổ nhắc học của hôm nay (một câu cho cả batch).
func (s *StudentInsightService) dropRemindedToday(ctx context.Context, batch []inactivityStudentRow, today string) ([]inactivityStudentRow, error) {
	keys := make([]string, len(batch))
	for i, b := range batch {
		keys[i] = fmt.Sprintf("student:%s:%s", b.StudentID, today)
	}
	var done []uuid.UUID
	if err := s.db.WithContext(ctx).Model(&model.LearningInactivityNotice{}).Where("notice_key IN ?", keys).
		Pluck("student_id", &done).Error; err != nil {
		return nil, fmt.Errorf("load today's reminders: %w", err)
	}
	if len(done) == 0 {
		return batch, nil
	}
	skip := make(map[uuid.UUID]bool, len(done))
	for _, id := range done {
		skip[id] = true
	}
	out := batch[:0]
	for _, b := range batch {
		if !skip[b.StudentID] {
			out = append(out, b)
		}
	}
	return out, nil
}

// streakRemindersMuted: học viên đã tắt push_streak_reminders (chưa lưu cài đặt = bật, như mặc định).
func (s *StudentInsightService) streakRemindersMuted(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	var rows []uuid.UUID
	if err := s.db.WithContext(ctx).Model(&model.NotificationSettings{}).
		Where("user_id IN ? AND push_streak_reminders = false", ids).Pluck("user_id", &rows).Error; err != nil {
		return nil, fmt.Errorf("load streak reminder settings: %w", err)
	}
	out := make(map[uuid.UUID]bool, len(rows))
	for _, id := range rows {
		out[id] = true
	}
	return out, nil
}

// progressParentsOf: phụ huynh có liên kết active ĐƯỢC XEM TIẾN ĐỘ (can_view_progress), tài khoản còn hoạt động.
func (s *StudentInsightService) progressParentsOf(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error) {
	var rows []struct{ StudentUserID, ParentUserID uuid.UUID }
	if err := s.db.WithContext(ctx).Raw(`SELECT DISTINCT p.student_user_id, p.parent_user_id FROM parent_student_relations p
  JOIN users u ON u.id = p.parent_user_id AND u.deleted_at IS NULL AND u.is_active
  WHERE p.student_user_id IN ? AND p.status = ? AND p.can_view_progress ORDER BY p.student_user_id, p.parent_user_id`,
		ids, model.ParentStudentStatusActive).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("load parents for reminders: %w", err)
	}
	out := map[uuid.UUID][]uuid.UUID{}
	for _, r := range rows {
		out[r.StudentUserID] = append(out[r.StudentUserID], r.ParentUserID)
	}
	return out, nil
}

// sendInactivityNotice ghi sổ + thông báo trong MỘT transaction; notice_key đã có -> không làm gì (sent=false). Đẩy
// realtime sau khi commit nếu realtime=true.
func (s *StudentInsightService) sendInactivityNotice(ctx context.Context, key string, studentID, recipientID uuid.UUID, kind string,
	inactive int, last, notificationType, referenceType, title, content string, data map[string]any, now time.Time, realtime bool) (bool, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return false, err
	}
	notice := model.Notification{ID: uuid.NewSHA1(uuid.NameSpaceOID, []byte("learning-inactivity:"+key)), CreatedAt: now.UTC(),
		UserID: recipientID, Title: title, Content: content, NotificationType: notificationType, ReferenceType: &referenceType,
		ReferenceID: &studentID, Data: datatypes.JSON(raw)}
	var lastPtr *string
	if last != "" {
		lastPtr = &last
	}
	sent := false
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "notice_key"}}, DoNothing: true}).
			Create(&model.LearningInactivityNotice{NoticeKey: key, StudentID: studentID, RecipientID: recipientID, Kind: kind,
				InactiveDays: inactive, LastActiveDate: lastPtr, NotificationID: notice.ID, SentAt: now})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&notice).Error; err != nil {
			return err
		}
		sent = true
		return nil
	})
	if err != nil {
		return false, err
	}
	if sent && realtime && s.notifier != nil {
		s.notifier.NotifyNewNotification(recipientID, notice.ID, title, content, notificationType, notice.ReferenceType, notice.ReferenceID)
	}
	return sent, nil
}
