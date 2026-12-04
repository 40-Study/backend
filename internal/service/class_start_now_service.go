package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// "Dạy ngay": giảng viên mở phòng live của lớp bằng một cú bấm. Đây là một BUỔI HỌC THẬT bắt đầu từ bây giờ nên có mặt trên
// lịch ngay, điểm danh, bản ghi và thông báo chạy như mọi buổi. Không có luồng riêng: buổi được tạo bằng ScheduleService.CreateSession
// (cùng quyền ghi lớp, cùng luật trùng giờ) và phòng được mở bằng ClassSessionLiveRoomService.openRoom (cùng đường gắn phiên, mở
// LiveKit và báo "phòng đã mở" như job quét, chỉ là chạy đồng bộ để giảng viên vào phòng ngay thay vì chờ lượt quét 30 giây).

const (
	startNowDefaultMinutes = 60
	startNowMinMinutes     = 30
	startNowMaxMinutes     = 240
	// startNowMinTail: buổi mở sát nửa đêm bị cắt ở 23:59 (buổi chỉ có một ngày); còn ít hơn số phút này thì từ chối.
	startNowMinTail = 15 * time.Minute
)

var (
	errStartNowClassInactive = apperr.ConflictCode("ERR_CLASS_NOT_ACTIVE", "Lớp chưa hoạt động nên chưa mở phòng được.")
	errStartNowTooLate       = apperr.BadRequestCode("ERR_START_NOW_TOO_LATE", "Sát nửa đêm nên không mở được buổi học ngay. Hãy xếp lịch cho ngày mai.")
	errStartNowNoHost        = apperr.ConflictCode("ERR_CLASS_NO_TEACHER", "Lớp chưa có giảng viên dạy nên chưa mở phòng được. Hãy phân công giảng viên cho lớp.")
	errStartNowRoomNotOpen   = &apperr.KnownError{Status: http.StatusServiceUnavailable, Code: "ERR_ROOM_NOT_OPEN", Message: "Chưa mở được phòng học. Hãy thử lại sau ít giây."}
)

type ClassStartNowService struct {
	db       *gorm.DB
	schedule *ScheduleService
	rooms    *ClassSessionLiveRoomService
	now      func() time.Time
}

func NewClassStartNowService(db *gorm.DB, schedule *ScheduleService, rooms *ClassSessionLiveRoomService) *ClassStartNowService {
	return &ClassStartNowService{db: db, schedule: schedule, rooms: rooms, now: time.Now}
}

// StartNow tạo (hoặc lấy lại) buổi đang diễn ra của lớp rồi mở phòng. Lặp lại an toàn: buổi của lớp đang diễn ra bây giờ được trả
// lại và phòng của nó được mở nếu chưa mở, nên bấm đúp hay hai yêu cầu đồng thời đều ra cùng một buổi, một phòng, một lần báo.
func (s *ClassStartNowService) StartNow(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool, req dto.StartClassNowDTO) (*dto.StartClassNowResponseDTO, error) {
	if err := s.schedule.requireClassWrite(ctx, actorID, isAdmin, classID); err != nil {
		return nil, err
	}
	minutes := req.DurationMinutes
	if minutes == 0 {
		minutes = startNowDefaultMinutes
	}
	if minutes < startNowMinMinutes || minutes > startNowMaxMinutes {
		return nil, apperr.BadRequestCode("ERR_VALIDATION", fmt.Sprintf("Thời lượng phải từ %d đến %d phút.", startNowMinMinutes, startNowMaxMinutes))
	}
	if err := s.requireOpenable(ctx, classID); err != nil {
		return nil, err
	}
	now := s.now()
	sessionID, running, err := s.runningSession(ctx, classID, now)
	if err != nil {
		return nil, err
	}
	if !running {
		// Kiểm host TRƯỚC khi tạo buổi: quản trị tổ chức hay chủ khoá bấm cho lớp chưa có giảng viên thì không để lại buổi không phòng.
		if classSessionHostMissing(s.db.WithContext(ctx), &model.ClassSession{ClassID: classID}) {
			return nil, errStartNowNoHost
		}
		if sessionID, err = s.createSession(ctx, classID, actorID, isAdmin, now, minutes, req.Topic); err != nil {
			if !errors.Is(err, ErrSessionOverlap) {
				return nil, err
			}
			// Yêu cầu đồng thời đã tạo buổi trước ta: lấy buổi đó. Trùng với buổi SẮP diễn ra thì giữ nguyên lỗi trùng giờ.
			if sessionID, running, err = s.runningSession(ctx, classID, now); err != nil || !running {
				return nil, firstErr(err, ErrSessionOverlap)
			}
		}
	}
	if err := s.prepareRoom(ctx, sessionID); err != nil {
		return nil, err
	}
	return s.openRoom(ctx, classID, sessionID, now, running)
}

func classSessionHostMissing(tx *gorm.DB, cs *model.ClassSession) bool {
	host, err := classSessionHost(tx, cs)
	return err == nil && host == nil
}

// prepareRoom chạy dưới khoá hàng của buổi (như attachLivestream): buổi còn mở nhưng phòng gắn với nó đã bị giảng viên kết thúc
// tay (hoặc bị xoá) thì bỏ gắn để openRoom tạo phòng MỚI cho đúng buổi này (giảng viên bấm "Dạy ngay" là muốn dạy tiếp; phòng cũ
// và bản ghi của nó vẫn còn theo mã phiên). Buổi chưa có phòng mà không có ai làm host thì trả 409 thay vì 503 mãi mãi.
func (s *ClassStartNowService) prepareRoom(ctx context.Context, sessionID uuid.UUID) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cs model.ClassSession
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", sessionID).Take(&cs).Error; err != nil {
			return err
		}
		// Kết thúc phòng tay chốt buổi completed; giảng viên bấm "Dạy ngay" lại khi buổi còn trong giờ là muốn dạy tiếp, nên mở lại buổi.
		if cs.Status == model.SessionCompleted {
			if err := tx.Model(&model.ClassSession{}).Where("id = ?", cs.ID).Update("status", model.SessionScheduled).Error; err != nil {
				return err
			}
			cs.Status = model.SessionScheduled
		}
		if cs.LivestreamSessionID != nil {
			var status string
			if err := tx.Raw(`SELECT status FROM livestream_sessions WHERE id = ? AND deleted_at IS NULL`, *cs.LivestreamSessionID).Scan(&status).Error; err != nil {
				return err
			}
			if status != "" && status != string(model.LivestreamStatusEnded) && status != string(model.LivestreamStatusCancelled) {
				return nil // phòng còn scheduled/live: dùng lại
			}
			if err := tx.Model(&model.ClassSession{}).Where("id = ?", cs.ID).Update("livestream_session_id", nil).Error; err != nil {
				return err
			}
			cs.LivestreamSessionID = nil
		}
		if classSessionHostMissing(tx, &cs) {
			return errStartNowNoHost
		}
		return nil
	})
}

func firstErr(err, fallback error) error {
	if err != nil {
		return err
	}
	return fallback
}

// requireOpenable: cùng điều kiện job quét mở phòng (lớp đang hoạt động, đối tác chưa hết hạn phí sàn), để không tạo buổi mà
// phòng không bao giờ mở.
func (s *ClassStartNowService) requireOpenable(ctx context.Context, classID uuid.UUID) error {
	var status string
	if err := s.db.WithContext(ctx).Raw(`SELECT status FROM classes WHERE id = ? AND deleted_at IS NULL`, classID).Scan(&status).Error; err != nil {
		return err
	}
	if status != "active" {
		return errStartNowClassInactive
	}
	if classPartnerLocked(ctx, classID) {
		return ErrPartnerFeeExpiredManage
	}
	return nil
}

// runningSession: buổi của lớp đang diễn ra tại `now` (chưa huỷ, đã tới giờ bắt đầu, chưa hết giờ). Buổi đã chốt completed vì giảng
// viên kết thúc phòng tay vẫn tính khi còn trong giờ: "Dạy ngay" mở lại buổi đó (prepareRoom) thay vì báo trùng giờ với chính nó.
func (s *ClassStartNowService) runningSession(ctx context.Context, classID uuid.UUID, now time.Time) (uuid.UUID, bool, error) {
	var ids []uuid.UUID
	err := s.db.WithContext(ctx).Raw(`SELECT cs.id FROM class_sessions cs
  WHERE cs.class_id = ? AND cs.deleted_at IS NULL AND cs.status IN ('scheduled','in_progress','completed')
   AND `+vnClassSessionAt("start_time")+` <= ? AND `+vnClassSessionAt("end_time")+` > ?
  ORDER BY cs.date, cs.start_time, cs.id LIMIT 1`, classID, now, now).Scan(&ids).Error
	if err != nil || len(ids) == 0 {
		return uuid.Nil, false, err
	}
	return ids[0], true, nil
}

func (s *ClassStartNowService) createSession(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool, now time.Time, minutes int, topic string) (uuid.UUID, error) {
	local := now.In(sessionDayZone)
	start := local.Truncate(time.Minute)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, sessionDayZone)
	end := start.Add(time.Duration(minutes) * time.Minute)
	if end.After(day.AddDate(0, 0, 1).Add(-time.Minute)) { // qua nửa đêm: cắt ở 23:59
		end = day.AddDate(0, 0, 1).Add(-time.Minute)
		if end.Sub(start) < startNowMinTail {
			return uuid.Nil, errStartNowTooLate
		}
	}
	created, err := s.schedule.CreateSession(ctx, classID, actorID, isAdmin, dto.CreateClassSessionDTO{
		Date: day.Format("2006-01-02"), StartTime: start.Format("15:04"), EndTime: end.Format("15:04"), Topic: topic})
	if err != nil {
		return uuid.Nil, err
	}
	return created.ID, nil
}

func (s *ClassStartNowService) openRoom(ctx context.Context, classID, sessionID uuid.UUID, now time.Time, already bool) (*dto.StartClassNowResponseDTO, error) {
	callCtx, cancel := context.WithTimeout(ctx, liveRoomCallTimeout)
	defer cancel()
	openErr := s.rooms.openRoom(callCtx, sessionID, now)
	// Bấm đồng thời: yêu cầu thua cuộc đua có thể nhận lỗi "đã bắt đầu" từ lúc mở phòng dù phòng đã live nhờ yêu cầu thắng. Nên
	// quyết định theo trạng thái thật của phòng, không theo lỗi của lần mở này.
	var cs model.ClassSession
	if err := s.db.WithContext(ctx).Preload("LivestreamSession").Where("id = ?", sessionID).Take(&cs).Error; err != nil {
		return nil, err
	}
	live := cs.LivestreamSession
	if live == nil || live.Status != model.LivestreamStatusLive {
		if openErr != nil {
			log.Printf("[START-NOW] mở phòng của buổi %s thất bại: %v", sessionID, openErr)
		}
		return nil, errStartNowRoomNotOpen // LiveKit lỗi hoặc lớp chưa có giảng viên làm host: buổi vẫn còn, bấm lại sẽ thử mở tiếp
	}
	return &dto.StartClassNowResponseDTO{SessionID: cs.ID, ClassID: classID, LivestreamID: live.ID, RoomName: live.RoomName, JoinURL: "/rooms/" + live.ID.String(),
		Date: cs.Date.Format("2006-01-02"), StartTime: cs.StartTime.String(), EndTime: cs.EndTime.String(), AlreadyRunning: already}, nil
}
