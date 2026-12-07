package service

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
	asynq_queue "study.com/v1/internal/queue/asynq"
	"study.com/v1/internal/socket"
)

// liveRoomCallTimeout: trần thời gian cho việc mở/đóng phòng của MỘT buổi (gồm gọi LiveKit), để LiveKit treo không
// kéo dài cả lượt quét.
const liveRoomCallTimeout = 10 * time.Second

// ClassSessionLiveRoomService: job nền (quét mỗi 30 giây, chạy được trên nhiều instance) mở và đóng phòng live của
// buổi học theo lịch (class_sessions). T-15: tạo phiên live cho buổi (host = người dạy thay nếu có, không thì giảng
// viên chính), gắn vào class_sessions.livestream_session_id, mở phòng LiveKit (StartAsSystem) và báo in-app "phòng đã
// mở". Hết giờ +15 phút: EndAsSystem và chốt buổi completed. Mọi bước chạy lại an toàn: tạo phiên dưới khoá hàng của
// buổi (không bao giờ hai phiên cho một buổi), thông báo có id tất định, LiveKit lỗi thì phiên giữ scheduled để lượt
// quét sau thử lại.
type ClassSessionLiveRoomService struct {
	db       *gorm.DB
	live     *LivestreamService
	notifier *socket.Notifier
	now      func() time.Time
}

func NewClassSessionLiveRoomService(db *gorm.DB, live *LivestreamService, notifier *socket.Notifier) *ClassSessionLiveRoomService {
	return &ClassSessionLiveRoomService{db: db, live: live, notifier: notifier, now: time.Now}
}

// vnClassSessionAt: mốc giờ (timestamptz) của cột giờ trong ngày của buổi, theo giờ Việt Nam.
func vnClassSessionAt(column string) string {
	return "(cs.date + cs." + column + ") AT TIME ZONE 'Asia/Ho_Chi_Minh'"
}

// Sweep mở phòng các buổi trong khung [bắt đầu - 15 phút, kết thúc) và đóng phòng các buổi đã quá giờ kết thúc 15 phút.
// Lỗi của một buổi chỉ ghi log, không chặn các buổi khác; chỉ lỗi đọc danh sách mới trả về.
func (s *ClassSessionLiveRoomService) Sweep(ctx context.Context, now time.Time) error {
	if err := s.openDue(ctx, now); err != nil {
		return err
	}
	return s.closeDue(ctx, now)
}

func (s *ClassSessionLiveRoomService) openDue(ctx context.Context, now time.Time) error {
	var due []struct{ ID, ClassID uuid.UUID }
	err := s.db.WithContext(ctx).Raw(`SELECT cs.id, cs.class_id FROM class_sessions cs JOIN classes c ON c.id = cs.class_id
  WHERE cs.deleted_at IS NULL AND c.deleted_at IS NULL AND c.status = 'active'
   AND cs.status IN ('scheduled','in_progress')
   AND `+vnClassSessionAt("start_time")+` <= ? AND `+vnClassSessionAt("end_time")+` > ?
  ORDER BY cs.date, cs.start_time`, now.Add(asynq_queue.AutoOpenRoomBefore), now).Scan(&due).Error
	if err != nil {
		return fmt.Errorf("read class sessions to open: %w", err)
	}
	for _, d := range due {
		// Phí sàn: lớp của đối tác đang hết hạn thì không tạo phiên, không mở phòng, không báo "phòng đã mở". Gia hạn
		// xong, lượt quét sau (buổi còn trong khung giờ) mở phòng như thường.
		if classPartnerLocked(ctx, d.ClassID) {
			continue
		}
		id := d.ID
		callCtx, cancel := context.WithTimeout(ctx, liveRoomCallTimeout)
		err := s.openRoom(callCtx, id, now)
		cancel()
		if err != nil {
			log.Printf("[LIVE-ROOM] mở phòng cho buổi %s thất bại, thử lại lượt sau: %v", id, err)
		}
	}
	return nil
}

// openRoom: gắn (nếu chưa có) rồi mở phòng của một buổi, và báo "phòng đã mở" khi phòng đang live.
func (s *ClassSessionLiveRoomService) openRoom(ctx context.Context, classSessionID uuid.UUID, now time.Time) error {
	liveID, err := s.attachLivestream(ctx, classSessionID)
	if err != nil || liveID == nil {
		return err
	}
	session, err := s.live.repo.GetByID(ctx, *liveID)
	if err != nil || session == nil {
		return err
	}
	if session.Status == model.LivestreamStatusScheduled {
		// LiveKit không tới được: StartAsSystem chưa ghi DB nên phiên vẫn scheduled, lượt quét sau thử lại.
		if session, err = s.live.startAsSystemAt(ctx, *liveID, now); err != nil {
			return err
		}
	}
	if session.Status != model.LivestreamStatusLive {
		return nil
	}
	return s.notifyOpened(ctx, session, now)
}

// attachLivestream tạo phiên live cho buổi dưới khoá hàng của buổi (SELECT ... FOR UPDATE): worker khác cùng lúc chờ
// khoá rồi thấy buổi đã có phiên, nên mỗi buổi tối đa một phiên dù retry hay nhiều instance. Buổi đã có phiên (tự tạo
// hoặc gắn tay) giữ nguyên; lớp có phiên tạo tay trùng giờ buổi thì gắn phiên đó. Trả nil khi buổi không còn mở được
// hoặc lớp không có giảng viên nào để làm host.
func (s *ClassSessionLiveRoomService) attachLivestream(ctx context.Context, classSessionID uuid.UUID) (*uuid.UUID, error) {
	var liveID *uuid.UUID
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cs model.ClassSession
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("Class").
			Where("id = ? AND status IN ?", classSessionID, []model.ClassSessionStatus{model.SessionScheduled, model.SessionInProgress}).
			Take(&cs).Error; err != nil {
			if err == gorm.ErrRecordNotFound {
				return nil
			}
			return err
		}
		if cs.LivestreamSessionID != nil {
			liveID = cs.LivestreamSessionID
			return nil
		}
		start, err := cs.StartTime.On(cs.Date, sessionDayZone)
		if err != nil {
			return err
		}
		end, err := cs.EndTime.On(cs.Date, sessionDayZone)
		if err != nil {
			return err
		}
		// Lớp đã có phiên live tạo tay trùng giờ buổi (chưa gắn buổi nào): gắn phiên đó, không mở phòng thứ hai.
		var manual []uuid.UUID
		if err := tx.Raw(`SELECT l.id FROM livestream_sessions l
  WHERE l.class_id = ? AND l.deleted_at IS NULL AND l.status IN ('scheduled','live') AND l.scheduled_at IS NOT NULL
   AND l.scheduled_at < ? AND COALESCE(l.scheduled_end_at, l.scheduled_at + interval '1 hour') > ?
   AND NOT EXISTS (SELECT 1 FROM class_sessions o WHERE o.livestream_session_id = l.id AND o.deleted_at IS NULL)
  ORDER BY abs(extract(epoch FROM l.scheduled_at - ?::timestamptz)), l.id LIMIT 1`, cs.ClassID, end, start, start).Scan(&manual).Error; err != nil {
			return err
		}
		host, err := classSessionHost(tx, &cs)
		if err != nil {
			return err
		}
		if len(manual) == 1 {
			// Phiên tạo tay được nhận làm phòng của buổi: giờ và host đi theo buổi (mở đúng T-15 của buổi, người dạy
			// thay làm host nếu có); lớp không có giảng viên nào thì giữ host cũ.
			updates := map[string]interface{}{"scheduled_at": start, "scheduled_end_at": end}
			if host != nil {
				updates["host_id"] = *host
			}
			if err := tx.Model(&model.LivestreamSession{}).Where("id = ?", manual[0]).Updates(updates).Error; err != nil {
				return err
			}
			liveID = &manual[0]
			return tx.Model(&model.ClassSession{}).Where("id = ?", cs.ID).Update("livestream_session_id", manual[0]).Error
		}
		if host == nil {
			log.Printf("[LIVE-ROOM] buổi %s: lớp không có giảng viên để làm host, bỏ qua", cs.ID)
			return nil
		}
		id := uuid.New()
		live := model.LivestreamSession{BaseModel: model.BaseModel{ID: id}, Title: classSessionRoomTitle(&cs), HostID: *host,
			ClassID: cs.ClassID, CourseID: cs.Class.CourseID, RoomName: id.String(), Status: model.LivestreamStatusScheduled,
			ScheduledAt: &start, ScheduledEndAt: &end, MaxViewers: 100, Settings: defaultLivestreamSettings()}
		if err := tx.Create(&live).Error; err != nil {
			return err
		}
		if err := tx.Create(&model.LivestreamAnalytics{SessionID: id}).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.ClassSession{}).Where("id = ?", cs.ID).Update("livestream_session_id", id).Error; err != nil {
			return err
		}
		liveID = &id
		return nil
	})
	return liveID, err
}

// classSessionHost: người dạy thay của buổi nếu có, không thì giảng viên chính của lớp (gán sớm nhất), không có
// giảng viên chính thì giảng viên bất kỳ của lớp (gán sớm nhất). Tài khoản đã xoá/khoá không làm host.
func classSessionHost(tx *gorm.DB, cs *model.ClassSession) (*uuid.UUID, error) {
	if cs.SubstituteTeacherID != nil {
		return cs.SubstituteTeacherID, nil
	}
	var ids []uuid.UUID
	err := tx.Raw(`SELECT tc.teacher_id FROM teacher_classes tc JOIN users u ON u.id = tc.teacher_id
  WHERE tc.class_id = ? AND u.deleted_at IS NULL AND u.is_active
  ORDER BY (tc.role = 'primary') DESC, tc.assigned_at, tc.id LIMIT 1`, cs.ClassID).Scan(&ids).Error
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	return &ids[0], nil
}

// classSessionNumberPrefix: chủ đề đã mở đầu bằng "Buổi N" (dữ liệu nhập tay hoặc seed) thì không thêm tiền tố lần nữa.
var classSessionNumberPrefix = regexp.MustCompile(`(?i)^\s*buổi\s+\d+`)

// classSessionRoomTitle: "Buổi N: chủ đề" (không có chủ đề thì "Buổi N · tên lớp"). Chủ đề đã có "Buổi N" ở đầu thì
// giữ nguyên, tránh "Buổi N: Buổi N: ...".
func classSessionRoomTitle(cs *model.ClassSession) string {
	if cs.Topic != nil && strings.TrimSpace(*cs.Topic) != "" {
		topic := strings.TrimSpace(*cs.Topic)
		if classSessionNumberPrefix.MatchString(topic) {
			return topic
		}
		return fmt.Sprintf("Buổi %d: %s", cs.SessionNumber, topic)
	}
	return fmt.Sprintf("Buổi %d · %s", cs.SessionNumber, cs.Class.Name)
}
