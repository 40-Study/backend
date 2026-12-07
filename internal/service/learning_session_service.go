package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

const (
	// LearningEventsPerRequest: tối đa 200 sự kiện một lô (contract).
	LearningEventsPerRequest = 200
	// LearningSessionMaxEvents: trần tổng sự kiện một phiên. Client chuẩn bắn vài sự kiện mỗi phút; 5000 đủ cho phiên vài
	// giờ mà vẫn chặn một client lỗi/cố ý ghi vô hạn vào DB.
	LearningSessionMaxEvents = 5000
	// learningMaxEventAtMs: at_ms tối đa 24 giờ từ lúc bắt đầu — một phiên không thể dài hơn, số lớn hơn là client sai đồng hồ.
	learningMaxEventAtMs = 24 * 60 * 60 * 1000
	// learningClientClockSkew: client_started_at lệch quá 24 giờ so với server thì coi là sai, dùng giờ server.
	learningClientClockSkew = 24 * time.Hour
	// LearningEndedGrace: lô sự kiện tới trong 60 giây sau end vẫn nhận (contract C1 bổ sung 29/11): web gửi lô cuối bằng
	// sendBeacon và end bằng fetch keepalive, hai request có thể tới đảo thứ tự. Ngoài ân hạn mới 409 SESSION_ENDED.
	LearningEndedGrace = 60 * time.Second
)

var (
	errLearningSessionNotFound = apperr.NotFound("Không tìm thấy phiên học.")
	errLearningSessionEnded    = apperr.ConflictCode("SESSION_ENDED", "Phiên học đã kết thúc.")
	errLearningLessonLocked    = apperr.ForbiddenCode("LESSON_LOCKED", "LESSON_LOCKED")
	errLearningLessonNotFound  = apperr.NotFound("Không tìm thấy bài học.")
)

// lessonDurationResolver: độ dài video thật của bài (EnrollmentService.resolveServerVideoDuration) — một nguồn duy nhất
// cho cả tiến độ xem lẫn nhãn abandoned/heatmap.
type lessonDurationResolver interface {
	resolveServerVideoDuration(ctx context.Context, lessonID uuid.UUID) (int, bool, error)
}

// Reuse the exact enrollment, visibility and sequential-lock checks of the lesson player.
func (s *LearningSessionService) AuthorizeStudyLesson(ctx context.Context, lessonID, userID uuid.UUID, admin bool) (bool, error) {
	course, err := s.lessonCourse(ctx, lessonID, userID, admin)
	if err != nil {
		return false, err
	}
	return admin || course.InstructorID == userID, nil
}

type LearningSessionService struct {
	repo           *repository.LearningSessionRepository
	lessonRepo     repository.LessonRepositoryInterface
	enrollmentRepo repository.EnrollmentRepositoryInterface
	courseRepo     repository.CourseRepositoryInterface
	duration       lessonDurationResolver
	parent         *ParentChildService // series focus + ai-report dùng chung kiểm liên kết PH–con và insight
	onSessionEnded func(sessionID uuid.UUID)
	focusAlerts    focusAlertNotifier // nil = không báo phụ huynh khi con mất tập trung
	goAsync        func(fn func())    // chạy nền việc phụ sau khi chốt phiên; test thay bằng chạy đồng bộ
	now            func() time.Time
}

// focusAlertNotifier: phần ParentActivityNotifier dùng để báo phụ huynh con mất tập trung (child_distracted).
type focusAlertNotifier interface {
	NotifyFocusAlert(ctx context.Context, childID uuid.UUID, a focusAlert)
}

// SetFocusAlertNotifier bật cảnh báo phụ huynh khi một phiên vừa chốt bị chấm distracted/superficial.
func (s *LearningSessionService) SetFocusAlertNotifier(n focusAlertNotifier) {
	s.focusAlerts = n
}

// SetOnSessionEnded đăng ký callback chạy một lần khi một phiên học video vừa chốt (UC-G8).
func (s *LearningSessionService) SetOnSessionEnded(fn func(sessionID uuid.UUID)) {
	s.onSessionEnded = fn
}

func NewLearningSessionService(repo *repository.LearningSessionRepository, lessonRepo repository.LessonRepositoryInterface,
	enrollmentRepo repository.EnrollmentRepositoryInterface, courseRepo repository.CourseRepositoryInterface,
	duration *EnrollmentService, parent *ParentChildService) *LearningSessionService {
	svc := &LearningSessionService{repo: repo, lessonRepo: lessonRepo, enrollmentRepo: enrollmentRepo, courseRepo: courseRepo,
		parent: parent, now: time.Now, goAsync: utils.SafeGo}
	if duration != nil { // tránh interface chứa con trỏ nil (gọi method sẽ panic)
		svc.duration = duration
	}
	return svc
}

// lessonCourse: bài + khoá của bài, áp CÙNG luật xem bài với LessonContentService.GetContentsByLessonID (không thấy khoá -> 404,
// khoá tuần tự/chưa ghi danh -> 403 LESSON_LOCKED; chủ khoá/admin bypass).
func (s *LearningSessionService) lessonCourse(ctx context.Context, lessonID, userID uuid.UUID, isAdmin bool) (*model.Course, error) {
	lesson, err := s.lessonRepo.GetByID(ctx, lessonID)
	if err != nil {
		return nil, err
	}
	if lesson == nil {
		return nil, errLearningLessonNotFound
	}
	courseID, err := s.enrollmentRepo.GetCourseIDByLessonID(ctx, lessonID)
	if err != nil {
		return nil, err
	}
	course, err := s.courseRepo.GetByID(ctx, courseID)
	if err != nil {
		return nil, err
	}
	if course == nil {
		return nil, errLearningLessonNotFound
	}
	bypass := isAdmin || course.InstructorID == userID
	lockInput, err := gatherLessonLockInput(ctx, s.enrollmentRepo, userID, courseID, course.Sequential, bypass)
	if err != nil {
		return nil, err
	}
	if !canViewCourse(course, userID, isAdmin, lockInput.Enrolled) {
		return nil, errLearningLessonNotFound
	}
	if !lesson.IsPreview {
		if err := EnsureLessonInCourse(lessonID, lockInput.LessonOrder); err != nil {
			return nil, errLearningLessonNotFound
		}
		if locked, _, _ := ResolveLessonLock(lessonID, lockInput); locked {
			return nil, errLearningLessonLocked
		}
	}
	return course, nil
}

func (s *LearningSessionService) Create(ctx context.Context, userID uuid.UUID, isAdmin bool, req dto.CreateLearningSessionDTO) (*dto.CreateLearningSessionResponseDTO, error) {
	lessonID, err := uuid.Parse(req.LessonID)
	if err != nil {
		return nil, apperr.BadRequestCode("ERR_INVALID_ID", "lesson_id không hợp lệ.")
	}
	if _, err := s.lessonCourse(ctx, lessonID, userID, isAdmin); err != nil {
		return nil, err
	}
	started := req.ClientStartedAt.UTC()
	if d := s.now().Sub(started); d > learningClientClockSkew || d < -learningClientClockSkew {
		started = s.now().UTC()
	}
	// Mở phiên mới là lúc tự nhiên để đóng các phiên cũ bỏ treo của chính học viên (cùng luật với series phụ huynh).
	if err := s.settleSessions(ctx, userID, time.Time{}, s.now()); err != nil {
		return nil, err
	}
	sess := &model.LearningSession{UserID: userID, LessonID: lessonID, ClientStartedAt: started}
	if err := s.repo.Create(ctx, sess); err != nil {
		return nil, fmt.Errorf("create learning session: %w", err)
	}
	return &dto.CreateLearningSessionResponseDTO{SessionID: sess.ID}, nil
}

// ownSession: phiên không tồn tại HOẶC của người khác đều 404 (contract) — không để lộ id phiên của ai tồn tại.
func (s *LearningSessionService) ownSession(ctx context.Context, sessionID, userID uuid.UUID) (*model.LearningSession, error) {
	sess, err := s.repo.GetByID(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil || sess.UserID != userID {
		return nil, errLearningSessionNotFound
	}
	return sess, nil
}

func (s *LearningSessionService) AddEvents(ctx context.Context, sessionID, userID uuid.UUID, req dto.LearningEventsDTO) error {
	sess, err := s.ownSession(ctx, sessionID, userID)
	if err != nil {
		return err
	}
	if sess.EndedAt != nil && s.now().Sub(*sess.EndedAt) > LearningEndedGrace {
		return errLearningSessionEnded
	}
	events, err := toLearningEvents(sessionID, req.Events)
	if err != nil {
		return err
	}
	if len(events) == 0 {
		return nil
	}
	err = s.repo.AppendEvents(ctx, sessionID, events, LearningSessionMaxEvents, LearningEndedGrace)
	switch {
	case errors.Is(err, repository.ErrLearningSessionEnded):
		return errLearningSessionEnded
	case errors.Is(err, repository.ErrLearningEventLimit):
		return apperr.ConflictCode("SESSION_EVENT_LIMIT", fmt.Sprintf("Phiên học đã đạt tối đa %d sự kiện.", LearningSessionMaxEvents))
	}
	return err
}

func toLearningEvents(sessionID uuid.UUID, in []dto.LearningEventDTO) ([]model.LearningSessionEvent, error) {
	if len(in) > LearningEventsPerRequest {
		return nil, apperr.BadRequestCode("TOO_MANY_EVENTS", fmt.Sprintf("Tối đa %d sự kiện mỗi lần gửi.", LearningEventsPerRequest))
	}
	allowed := map[string]bool{}
	for _, t := range model.LearningEventTypes {
		allowed[t] = true
	}
	out := make([]model.LearningSessionEvent, 0, len(in))
	for i, e := range in {
		if !allowed[e.Type] {
			return nil, apperr.BadRequestCode("ERR_INVALID_EVENT", fmt.Sprintf("Sự kiện #%d: type %q không hợp lệ.", i, e.Type))
		}
		if e.AtMs == nil || *e.AtMs < 0 || *e.AtMs > learningMaxEventAtMs {
			return nil, apperr.BadRequestCode("ERR_INVALID_EVENT", fmt.Sprintf("Sự kiện #%d: at_ms phải trong [0, %d].", i, learningMaxEventAtMs))
		}
		for _, v := range []*float64{e.PositionSeconds, e.FromSeconds, e.ToSeconds, e.Rate} {
			if v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0) || *v < 0) {
				return nil, apperr.BadRequestCode("ERR_INVALID_EVENT", fmt.Sprintf("Sự kiện #%d: giá trị số không hợp lệ.", i))
			}
		}
		out = append(out, model.LearningSessionEvent{SessionID: sessionID, EventType: e.Type, AtMs: *e.AtMs,
			PositionSeconds: e.PositionSeconds, FromSeconds: e.FromSeconds, ToSeconds: e.ToSeconds, Rate: e.Rate})
	}
	return out, nil
}

// End chốt phiên. Gọi lại trả kết quả đã lưu (idempotent); chỉ khi có lô sự kiện tới muộn trong ân hạn thì lần gọi kế
// tiếp tính lại MỘT lần (cùng ended_at), sau đó lại ổn định.
func (s *LearningSessionService) End(ctx context.Context, sessionID, userID uuid.UUID) (*dto.LearningSessionResultDTO, error) {
	sess, err := s.ownSession(ctx, sessionID, userID)
	if err != nil {
		return nil, err
	}
	if sess.EndedAt == nil || sess.RecomputePending {
		if err := s.finalize(ctx, sess, s.now()); err != nil {
			return nil, err
		}
		if sess, err = s.repo.GetByID(ctx, sessionID); err != nil {
			return nil, err
		}
	}
	return toLearningResultDTO(sess), nil
}

// finalize tính kết quả rồi ghi. Phiên chưa chốt: ghi một lần (Finalize chỉ ghi khi ended_at còn NULL nên hai request end
// song song không ghi đè nhau), endAt là lúc kết thúc theo giờ server, độ dài phiên = endAt − created_at. Phiên đã chốt có
// recompute_pending: giữ ended_at cũ, tính lại với cả lô tới muộn (Refinalize).
func (s *LearningSessionService) finalize(ctx context.Context, sess *model.LearningSession, endAt time.Time) error {
	alreadyEnded := sess.EndedAt != nil
	if alreadyEnded {
		endAt = *sess.EndedAt
	}
	events, err := s.repo.ListEvents(ctx, sess.ID)
	if err != nil {
		return err
	}
	videoSeconds := 0
	if s.duration != nil {
		if videoSeconds, _, err = s.duration.resolveServerVideoDuration(ctx, sess.LessonID); err != nil {
			return err
		}
	}
	reviewing, err := s.lessonCompletedBefore(ctx, sess)
	if err != nil {
		return err
	}
	res := evaluateFocus(events, endAt.Sub(sess.CreatedAt).Milliseconds(), videoSeconds, reviewing)
	raw, err := json.Marshal(res.suggestions)
	if err != nil {
		return err
	}
	sess.EndedAt, sess.FocusScore, sess.Label = &endAt, res.score, res.label
	sess.ActiveSeconds, sess.Suggestions = res.activeSeconds, datatypes.JSON(raw)
	if alreadyEnded {
		if err := s.repo.Refinalize(ctx, sess); err != nil {
			return err
		}
		// Lô cuối tới sau lệnh end có thể đổi nhãn thành distracted/superficial; ClaimFocusAlert chặn báo trùng.
		s.alertParentsIfDistracted(sess, res)
		return nil
	}
	finalized, err := s.repo.Finalize(ctx, sess)
	if err == nil && finalized {
		if s.onSessionEnded != nil {
			s.onSessionEnded(sess.ID)
		}
		s.alertParentsIfDistracted(sess, res)
	}
	return err
}

// lessonCompletedBefore: bài đã hoàn thành TRƯỚC khi mở phiên này (học viên ôn lại) — luật nhãn superficial bỏ qua phiên ôn.
func (s *LearningSessionService) lessonCompletedBefore(ctx context.Context, sess *model.LearningSession) (bool, error) {
	if s.enrollmentRepo == nil {
		return false, nil
	}
	lp, err := s.enrollmentRepo.GetLessonProgress(ctx, sess.UserID, sess.LessonID)
	if err != nil || lp == nil {
		return false, err
	}
	return lp.CompletedAt != nil && lp.CompletedAt.Before(sess.CreatedAt), nil
}

// alertParentsIfDistracted chạy nền (không chặn response /end): báo phụ huynh khi phiên vừa chốt (lần đầu hoặc tính lại do
// lô sự kiện tới muộn) đạt điều kiện decideFocusAlert. Mỗi phiên báo tối đa một lần nhờ ClaimFocusAlert.
func (s *LearningSessionService) alertParentsIfDistracted(sess *model.LearningSession, res focusResult) {
	if s.focusAlerts == nil {
		return
	}
	alert, ok := decideFocusAlert(sess, res, s.now())
	if !ok {
		return
	}
	childID := sess.UserID
	s.goAsync(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if claimed, err := s.repo.ClaimFocusAlert(ctx, alert.LearningSessionID, s.now()); err != nil || !claimed {
			return
		}
		if lesson, err := s.lessonRepo.GetByID(ctx, alert.LessonID); err == nil && lesson != nil {
			alert.LessonTitle = lesson.Title
		}
		s.focusAlerts.NotifyFocusAlert(ctx, childID, alert)
	})
}

func toLearningResultDTO(sess *model.LearningSession) *dto.LearningSessionResultDTO {
	suggestions := []dto.LearningSuggestionDTO{}
	if len(sess.Suggestions) > 0 {
		_ = json.Unmarshal(sess.Suggestions, &suggestions) // chính backend ghi cột này; JSON hỏng thì trả danh sách rỗng
	}
	return &dto.LearningSessionResultDTO{SessionID: sess.ID, FocusScore: sess.FocusScore, Label: sess.Label,
		ActiveSeconds: sess.ActiveSeconds, Suggestions: suggestions, Source: LearningSourceRuleBased}
}
