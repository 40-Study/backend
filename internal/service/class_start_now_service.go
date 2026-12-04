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
	"study.com/v1/internal/repository"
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
	// errStartNowSessionGone: thử mở lại phòng (session_id) cho buổi không còn diễn ra (đã hết giờ, bị huỷ, đã xong, không thuộc lớp).
	errStartNowSessionGone = apperr.ConflictCode("ERR_START_NOW_SESSION_GONE", "Buổi học này không còn diễn ra nên không mở lại phòng được. Hãy bấm Dạy ngay để mở buổi mới.")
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
	if req.SessionID != nil {
		// "Thử mở lại" sau 503 ERR_ROOM_NOT_OPEN: chỉ mở phòng của đúng buổi đã tạo (session_id trong body lỗi), không bao giờ tạo buổi mới.
		return s.retryOpen(ctx, classID, *req.SessionID, now)
	}
	sessionID, running, err := s.runningSession(ctx, classID, now)
	if err != nil {
		return nil, err
	}
	if !running {
		// Kiểm host TRƯỚC khi tạo buổi: quản trị tổ chức hay chủ khoá bấm cho lớp chưa có giảng viên thì không để lại buổi không phòng.
		if classSessionHostMissing(s.db.WithContext(ctx), &model.ClassSession{ClassID: classID}) {
			return nil, errStartNowNoHost
		}
		var createErr error
		if sessionID, createErr = s.createSession(ctx, classID, actorID, isAdmin, now, minutes, req.Topic); createErr != nil {
			if !errors.Is(createErr, ErrSessionOverlap) {
				return nil, createErr
			}
			// Yêu cầu đồng thời đã tạo buổi trước ta: lấy buổi đó. Trùng với buổi SẮP diễn ra (của lớp hoặc của giảng viên ở lớp khác)
			// thì trả lỗi trùng giờ có mã phân biệt hai nguyên nhân.
			if sessionID, running, err = s.runningSession(ctx, classID, now); err != nil || !running {
				return nil, firstErr(err, createErr)
			}
		}
	}
	if err := s.prepareRoom(ctx, sessionID); err != nil {
		return nil, err
	}
	return s.openRoom(ctx, classID, sessionID, now, running)
}

// retryOpen mở lại phòng cho một buổi cụ thể của lớp. Buổi phải còn đang diễn ra (cùng điều kiện runningSession), không thì 409
// ERR_START_NOW_SESSION_GONE để web mời bấm Dạy ngay lại thay vì thử mãi.
func (s *ClassStartNowService) retryOpen(ctx context.Context, classID, sessionID uuid.UUID, now time.Time) (*dto.StartClassNowResponseDTO, error) {
	var ids []uuid.UUID
	if err := s.db.WithContext(ctx).Raw(`SELECT cs.id FROM class_sessions cs
  WHERE cs.id = ? AND cs.class_id = ? AND cs.deleted_at IS NULL AND cs.status IN ('scheduled','in_progress')
   AND `+vnClassSessionAt("start_time")+` <= ? AND `+vnClassSessionAt("end_time")+` > ?`, sessionID, classID, now, now).Scan(&ids).Error; err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, errStartNowSessionGone
	}
	if err := s.prepareRoom(ctx, sessionID); err != nil {
		return nil, err
	}
	return s.openRoom(ctx, classID, sessionID, now, true)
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

// runningSession: buổi của lớp đang diễn ra tại `now` (chưa huỷ/xong, đã tới giờ bắt đầu, chưa hết giờ).
func (s *ClassStartNowService) runningSession(ctx context.Context, classID uuid.UUID, now time.Time) (uuid.UUID, bool, error) {
	var ids []uuid.UUID
	err := s.db.WithContext(ctx).Raw(`SELECT cs.id FROM class_sessions cs
  WHERE cs.class_id = ? AND cs.deleted_at IS NULL AND cs.status IN ('scheduled','in_progress')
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
	if errors.Is(err, ErrSessionOverlap) {
		return uuid.Nil, s.overlapError(ctx, classID, actorID, isAdmin, day, start.Format("15:04"), end.Format("15:04"))
	}
	if err != nil {
		return uuid.Nil, err
	}
	return created.ID, nil
}

// startNowOverlap: lỗi trùng giờ có mã (class hay giảng viên) mà vẫn là ErrSessionOverlap để StartNow nhận ra cuộc đua tạo buổi.
type startNowOverlap struct{ *apperr.KnownError }

func (e startNowOverlap) Unwrap() error        { return e.KnownError }
func (e startNowOverlap) Is(target error) bool { return target == ErrSessionOverlap }

const (
	startNowClassOverlapCode   = "ERR_START_NOW_CLASS_OVERLAP"
	startNowTeacherOverlapCode = "ERR_START_NOW_TEACHER_OVERLAP"
)

// overlapError: ErrSessionOverlap gộp hai nguyên nhân (buổi/lịch tuần của CHÍNH lớp, hoặc buổi của giảng viên ở lớp khác). Dạy ngay chỉ
// rút ngắn thời lượng để tránh buổi của lớp mình, nên tách hai mã và nêu rõ giờ của mục đang chiếm để web gợi ý đúng việc cần làm.
// Mục chiếm giờ được tìm bằng đúng truy vấn của kiểm tra trùng giờ lúc tạo buổi (ScheduleRepository.FirstOverlap).
func (s *ClassStartNowService) overlapError(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool, day time.Time, start, end string) error {
	c, err := repository.NewScheduleRepository(s.db).FirstOverlap(ctx, classID, day, model.TimeOfDay(start), model.TimeOfDay(end))
	if err != nil {
		log.Printf("[START-NOW] tra mục trùng giờ của lớp %s lỗi: %v", classID, err)
	}
	if c == nil { // mục chiếm giờ vừa biến mất (đồng thời) hoặc tra lỗi: báo chung về lớp, không kèm giờ
		return startNowOverlap{apperr.ConflictCode(startNowClassOverlapCode, "Lớp đã có buổi học trong khung giờ này nên chưa mở được buổi dạy ngay. Hãy chọn thời lượng ngắn hơn.")}
	}
	slot := string(c.StartTime) + "–" + string(c.EndTime)
	if c.ClassID == classID {
		return startNowOverlap{apperr.ConflictCode(startNowClassOverlapCode,
			fmt.Sprintf("Lớp đã có buổi học lúc %s nên chưa mở được buổi dạy ngay từ %s đến %s. Hãy chọn thời lượng ngắn hơn.", slot, start, end))}
	}
	// Chỉ nêu tên lớp khác với người xem được lớp đó; còn lại nói "một lớp khác" để không lộ tên lớp.
	where := "một lớp khác"
	if s.schedule.requireClassRead(ctx, actorID, isAdmin, c.ClassID) == nil {
		where = aiClassLabel(c.ClassName)
	}
	return startNowOverlap{apperr.ConflictCode(startNowTeacherOverlapCode,
		fmt.Sprintf("Giảng viên của lớp đang có buổi dạy %s lúc %s nên chưa mở được buổi dạy ngay từ %s đến %s.", where, slot, start, end))}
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
		// LiveKit lỗi hoặc lớp chưa có giảng viên làm host: buổi vẫn còn, body lỗi mang session_id để web "Thử mở lại" đúng buổi này.
		return nil, startNowRoomNotOpenErr(openErr, classID, &cs)
	}
	return &dto.StartClassNowResponseDTO{SessionID: cs.ID, ClassID: classID, LivestreamID: live.ID, RoomName: live.RoomName, JoinURL: "/rooms/" + live.ID.String(),
		Date: cs.Date.Format("2006-01-02"), StartTime: cs.StartTime.String(), EndTime: cs.EndTime.String(), AlreadyRunning: already}, nil
}

// startNowRoomNotOpenErr: lỗi ERR_ROOM_NOT_OPEN (503) kèm thông tin buổi đã tạo (session_id, class_id, livestream_id nếu đã gắn
// phòng) để web thử mở lại đúng buổi đó (POST start-now với session_id) thay vì tạo buổi mới, và kèm reason đã phân loại khi phòng
// không mở được vì LiveKit (LIVEKIT_UNREACHABLE, LIVEKIT_AUTH_FAILED, ...) để web và người vận hành biết vì sao.
func startNowRoomNotOpenErr(openErr error, classID uuid.UUID, cs *model.ClassSession) error {
	fields := map[string]any{"session_id": cs.ID.String(), "class_id": classID.String()}
	if cs.LivestreamSessionID != nil {
		fields["livestream_id"] = cs.LivestreamSessionID.String()
	}
	if reason := LivekitFailureReason(openErr); reason != "" {
		fields["reason"] = reason
	}
	return errStartNowRoomNotOpen.WithFields(fields)
}
