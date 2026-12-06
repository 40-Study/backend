package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

const (
	sessionEvalRegenerateCooldown = 60 * time.Second
	sessionEvalParentNoteMaxRunes = 500
	// Ngưỡng tự tạo phiếu (UC-G8 A2): phiên video phải có >= 2 phút học thực (bài ngắn đã hoàn thành: >= 1 phút);
	// học sinh phải có mặt >= 5 phút VÀ >= 10% thời lượng buổi live. Dưới ngưỡng thì không tạo phiếu, không báo phụ huynh.
	sessionEvalMinAutoActiveSec          = 120
	sessionEvalMinAutoActiveCompletedSec = 60
	sessionEvalMinLivePresenceSec        = 5 * 60
	sessionEvalMinLivePresenceRatio      = 0.10
)

var (
	errSessionEvaluationNotFound = apperr.NotFound("Không tìm thấy báo cáo đánh giá buổi học.")
	errLiveNotEnded              = apperr.ConflictCode("ERR_LIVE_NOT_ENDED", "Buổi học trực tuyến chưa kết thúc. Báo cáo sẽ có sau khi giảng viên kết thúc buổi.")
	errLivePresenceTooShort      = apperr.BadRequestCode("ERR_PRESENCE_TOO_SHORT", "Thời gian tham gia buổi học quá ngắn để đánh giá.")
)

type SessionEvaluationService struct {
	db           *gorm.DB
	repo         *repository.SessionEvaluationRepository
	learningRepo *repository.LearningSessionRepository
	learningSvc  *LearningSessionService
	livestream   *LivestreamService
	parent       *ParentChildService
	parentNotice *ParentActivityNotifier
	studyAssist  *StudyAssistService
	rdb          *redis.Client
	llm          sessionEvalLLM
	evalLocks    sync.Map // key -> *sync.Mutex: chống gọi AI & gửi thông báo trùng khi /end nền và /evaluate chạy đồng thời
	now          func() time.Time
}

func (s *SessionEvaluationService) lockSessionKey(sourceType string, sourceSessionID, studentID uuid.UUID) func() {
	key := fmt.Sprintf("%s:%s:%s", sourceType, sourceSessionID.String(), studentID.String())
	v, _ := s.evalLocks.LoadOrStore(key, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func NewSessionEvaluationService(
	db *gorm.DB,
	cfg *config.Config,
	rdb *redis.Client,
	learningRepo *repository.LearningSessionRepository,
	learningSvc *LearningSessionService,
	livestream *LivestreamService,
	parent *ParentChildService,
	parentNotice *ParentActivityNotifier,
) *SessionEvaluationService {
	var assist *StudyAssistService
	if cfg != nil && rdb != nil {
		assist = NewStudyAssistService(cfg, rdb)
	}
	return &SessionEvaluationService{
		db:           db,
		repo:         repository.NewSessionEvaluationRepository(db),
		learningRepo: learningRepo,
		learningSvc:  learningSvc,
		livestream:   livestream,
		parent:       parent,
		parentNotice: parentNotice,
		studyAssist:  assist,
		rdb:          rdb,
		llm:          newSessionEvalLLM(cfg), // AI harness khi cờ "session-evaluation" bật, không thì Viettel như cũ
		now:          time.Now,
	}
}

// WithLLM dùng cho test để tiêm mock LLM.
func (s *SessionEvaluationService) WithLLM(llm sessionEvalLLM) *SessionEvaluationService {
	s.llm = llm
	return s
}

// TriggerVideoSessionAsync được gắn vào callback kết thúc phiên video (chạy nền, không chặn response /end).
func (s *SessionEvaluationService) TriggerVideoSessionAsync(sessionID uuid.UUID) {
	if s == nil || sessionID == uuid.Nil {
		return
	}
	utils.SafeGo(func() {
		if sess, err := s.learningRepo.GetByID(context.Background(), sessionID); err == nil && sess != nil {
			s.archiveStudyContext(StudyScope{LessonID: sess.LessonID.String()}, sess.UserID)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if _, err := s.EvaluateVideoSession(ctx, sessionID, false, true); err != nil {
			log.Printf("[SessionEvaluation] async video evaluation failed for session %s: %v", sessionID, err)
		}
	})
}

// TriggerLiveSessionAsync được gắn vào callback kết thúc phòng live (chạy nền cho toàn bộ học sinh đã tham gia).
func (s *SessionEvaluationService) TriggerLiveSessionAsync(liveSessionID uuid.UUID) {
	if s == nil || liveSessionID == uuid.Nil {
		return
	}
	utils.SafeGo(func() {
		s.archiveStudyContext(StudyScope{SessionID: liveSessionID.String()}, uuid.Nil)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if _, err := s.EvaluateLiveSessionAll(ctx, liveSessionID, false); err != nil {
			log.Printf("[SessionEvaluation] async live evaluation failed for session %s: %v", liveSessionID, err)
		}
	})
}

// EvaluateVideoSession đánh giá một phiên học video.
// checkAutoThreshold=true (dùng cho hook nền): bỏ qua các phiên quá ngắn do bấm nhầm/thoát ngay.
func (s *SessionEvaluationService) EvaluateVideoSession(ctx context.Context, sessionID uuid.UUID, forceRegenerate bool, checkAutoThreshold bool) (*dto.SessionEvaluationDetailDTO, error) {
	sess, err := s.learningRepo.GetByID(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, errLearningSessionNotFound
	}
	// Nếu phiên chưa chốt (vd học sinh gọi thẳng /evaluate) thì chốt trước.
	if sess.EndedAt == nil && s.learningSvc != nil {
		if _, err := s.learningSvc.End(ctx, sessionID, sess.UserID); err != nil {
			return nil, err
		}
		if sess, err = s.learningRepo.GetByID(ctx, sessionID); err != nil {
			return nil, err
		}
	}

	unlock := s.lockSessionKey(model.SessionEvalSourceVideo, sessionID, sess.UserID)
	defer unlock()

	existing, err := s.repo.GetBySource(ctx, model.SessionEvalSourceVideo, sessionID, sess.UserID)
	if err != nil {
		return nil, err
	}
	if existing != nil && !forceRegenerate {
		return s.toDetailDTO(ctx, existing)
	}

	events, err := s.learningRepo.ListEvents(ctx, sessionID)
	if err != nil {
		return nil, err
	}

	endedAt := s.now().UTC()
	if sess.EndedAt != nil {
		endedAt = *sess.EndedAt
	}
	totalMs := endedAt.Sub(sess.CreatedAt).Milliseconds()
	if totalMs < 0 {
		totalMs = 0
	}

	// Nạp metadata bài học, khoá học, tiến độ hoàn thành, thời lượng video.
	lessonTitle, courseTitle, courseID := s.loadLessonContext(ctx, sess.LessonID)
	lessonCompleted, watchedPct := s.loadLessonProgress(ctx, sess.UserID, sess.LessonID)
	videoDurationSec := 0
	if s.learningSvc != nil && s.learningSvc.duration != nil {
		if d, _, err := s.learningSvc.duration.resolveServerVideoDuration(ctx, sess.LessonID); err == nil {
			videoDurationSec = d
		}
	}

	if checkAutoThreshold {
		minActive := sessionEvalMinAutoActiveSec
		if lessonCompleted {
			minActive = sessionEvalMinAutoActiveCompletedSec
		}
		if sess.ActiveSeconds < minActive {
			return nil, nil
		}
	}

	studentName := s.loadUserDisplayName(ctx, sess.UserID)
	studyRep, studySummary := s.loadStudyAssistData(ctx, StudyScope{LessonID: sess.LessonID.String()}, sess.UserID)

	var excludeID *uuid.UUID
	if existing != nil {
		excludeID = &existing.ID
	}
	recentAvg, _ := s.repo.RecentAverageScore(ctx, sess.UserID, excludeID, 5)

	computed := computeVideoEvaluation(videoEvalInput{
		StudentName:      studentName,
		LessonTitle:      lessonTitle,
		CourseTitle:      courseTitle,
		Events:           events,
		TotalMs:          totalMs,
		VideoDurationSec: videoDurationSec,
		LessonCompleted:  lessonCompleted,
		WatchedPct:       watchedPct,
		StudyReport:      studyRep,
		StudySummary:     studySummary,
		RecentAvgScore:   recentAvg,
		SessionLabel:     sess.Label,
	})

	payload := sessionEvalPromptPayload{
		SourceType:         model.SessionEvalSourceVideo,
		StudentName:        studentName,
		SessionTitle:       lessonTitle,
		ContextTitle:       courseTitle,
		DurationSeconds:    computed.DurationSeconds,
		ActiveSeconds:      computed.ActiveSeconds,
		OverallScore:       computed.OverallScore,
		FocusScore:         computed.FocusScore,
		EngagementScore:    computed.EngagementScore,
		ComprehensionScore: computed.ComprehensionScore,
		DisciplineScore:    computed.DisciplineScore,
		PerformanceBand:    computed.PerformanceBand,
		RiskLevel:          computed.RiskLevel,
		FocusLabel:         computed.FocusLabel,
		ScoreDelta:         computed.ScoreDelta,
		Metrics:            computed.Metrics,
		Timeline:           computed.Timeline,
		StudyEvidence:      s.studyEvidence(ctx, StudyScope{LessonID: sess.LessonID.String()}, sess.UserID),
	}

	analysis, evalSource, aiModel := runHybridAIEvaluation(ctx, s.llm, payload, computed.FallbackAnalysis)

	metricsJSON, _ := json.Marshal(computed.Metrics)
	timelineJSON, _ := json.Marshal(computed.Timeline)
	analysisJSON, _ := json.Marshal(analysis)

	lessonID := sess.LessonID
	record := &model.SessionEvaluation{
		StudentID:          sess.UserID,
		SourceType:         model.SessionEvalSourceVideo,
		SourceSessionID:    sessionID,
		LessonID:           &lessonID,
		CourseID:           courseID,
		SessionTitle:       lessonTitle,
		ContextTitle:       courseTitle,
		SessionStartedAt:   sess.CreatedAt.UTC(),
		SessionEndedAt:     endedAt.UTC(),
		DurationSeconds:    computed.DurationSeconds,
		ActiveSeconds:      computed.ActiveSeconds,
		OverallScore:       computed.OverallScore,
		FocusScore:         computed.FocusScore,
		EngagementScore:    computed.EngagementScore,
		ComprehensionScore: computed.ComprehensionScore,
		DisciplineScore:    computed.DisciplineScore,
		PerformanceBand:    computed.PerformanceBand,
		RiskLevel:          computed.RiskLevel,
		FocusLabel:         computed.FocusLabel,
		ScoreDelta:         computed.ScoreDelta,
		MetricsJSON:        datatypes.JSON(metricsJSON),
		TimelineJSON:       datatypes.JSON(timelineJSON),
		AIAnalysisJSON:     datatypes.JSON(analysisJSON),
		EvaluationSource:   evalSource,
		AIModel:            aiModel,
	}

	if err := s.repo.Upsert(ctx, record); err != nil {
		return nil, fmt.Errorf("upsert video session evaluation: %w", err)
	}
	saved, err := s.repo.GetBySource(ctx, model.SessionEvalSourceVideo, sessionID, sess.UserID)
	if err != nil || saved == nil {
		return nil, err
	}

	// Chỉ gửi thông báo lần đầu tạo (tránh gửi lại khi phụ huynh bấm "Phân tích lại bằng AI").
	s.notifyOnce(ctx, saved, analysis.Headline)

	return s.toDetailDTO(ctx, saved)
}

// EvaluateLiveSessionAll đánh giá toàn bộ học sinh đã tham gia buổi học trực tuyến.
func (s *SessionEvaluationService) EvaluateLiveSessionAll(ctx context.Context, liveSessionID uuid.UUID, forceRegenerate bool) ([]dto.SessionEvaluationDetailDTO, error) {
	var session model.LivestreamSession
	if err := s.db.WithContext(ctx).Where("id = ?", liveSessionID).First(&session).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSessionNotFound
		}
		return nil, err
	}

	// Tìm mọi học sinh đã tham gia phòng (không tính host/giảng viên).
	var participantUserIDs []uuid.UUID
	if err := s.db.WithContext(ctx).Model(&model.Participant{}).
		Distinct("user_id").
		Where("session_id = ? AND user_id <> ? AND role IN ?", liveSessionID, session.HostID, []string{string(model.ParticipantRoleStudent)}).
		Pluck("user_id", &participantUserIDs).Error; err != nil {
		return nil, err
	}

	if len(participantUserIDs) == 0 {
		return []dto.SessionEvaluationDetailDTO{}, nil
	}

	// Xử lý song song có giới hạn (tối đa 3 học sinh cùng lúc để tránh quá tải rate-limit AI).
	sem := make(chan struct{}, 3)
	var mu sync.Mutex
	var wg sync.WaitGroup
	results := make([]dto.SessionEvaluationDetailDTO, 0, len(participantUserIDs))
	for _, studentID := range participantUserIDs {
		sid := studentID
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			res, err := s.EvaluateLiveSessionForStudent(ctx, liveSessionID, sid, forceRegenerate)
			if errors.Is(err, errLivePresenceTooShort) {
				return // có mặt quá ngắn: không phiếu, không thông báo
			}
			if err != nil {
				log.Printf("[SessionEvaluation] live eval failed session=%s student=%s: %v", liveSessionID, sid, err)
				return
			}
			if res != nil {
				mu.Lock()
				results = append(results, *res)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return results, nil
}

// EvaluateLiveSessionForStudent đánh giá hiệu suất một học sinh trong một buổi học trực tuyến.
func (s *SessionEvaluationService) EvaluateLiveSessionForStudent(ctx context.Context, liveSessionID, studentID uuid.UUID, forceRegenerate bool) (*dto.SessionEvaluationDetailDTO, error) {
	var session model.LivestreamSession
	if err := s.db.WithContext(ctx).Where("id = ?", liveSessionID).First(&session).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSessionNotFound
		}
		return nil, err
	}

	// Chỉ đánh giá buổi đã kết thúc: phiếu tạo giữa buổi sẽ đóng băng số liệu một phần (UC-G8 review #2).
	if session.Status != model.LivestreamStatusEnded {
		return nil, errLiveNotEnded
	}
	unlock := s.lockSessionKey(model.SessionEvalSourceLive, liveSessionID, studentID)
	defer unlock()
	existing, err := s.repo.GetBySource(ctx, model.SessionEvalSourceLive, liveSessionID, studentID)
	if err != nil {
		return nil, err
	}
	// Phiếu cũ được tạo trước giờ kết thúc thật (dữ liệu tạo trước bản sửa này) thì tính lại một lần.
	stale := existing != nil && session.EndedAt != nil && existing.SessionEndedAt.Before(session.EndedAt.Add(-time.Second))
	if existing != nil && !forceRegenerate && !stale {
		return s.toDetailDTO(ctx, existing)
	}

	var participants []model.Participant
	if err := s.db.WithContext(ctx).
		Where("session_id = ? AND user_id = ?", liveSessionID, studentID).
		Order("joined_at ASC").
		Find(&participants).Error; err != nil {
		return nil, err
	}
	if len(participants) == 0 {
		return nil, apperr.NotFound("Học sinh chưa có dữ liệu tham gia buổi học trực tuyến này.")
	}

	sessionStart := session.CreatedAt.UTC()
	if session.StartedAt != nil {
		sessionStart = session.StartedAt.UTC()
	}
	sessionEnd := s.now().UTC()
	if session.EndedAt != nil {
		sessionEnd = session.EndedAt.UTC()
	}
	if sessionEnd.Before(sessionStart) {
		sessionEnd = sessionStart.Add(time.Minute)
	}
	sessionDurSec := int(math.Max(60, sessionEnd.Sub(sessionStart).Seconds()))

	firstJoin := participants[0].JoinedAt.UTC()
	lastLeave := sessionEnd
	presenceSec := 0
	for _, p := range participants {
		j := p.JoinedAt.UTC()
		l := sessionEnd
		if p.LeftAt != nil && p.LeftAt.UTC().Before(sessionEnd) {
			l = p.LeftAt.UTC()
		}
		if l.After(j) {
			presenceSec += int(l.Sub(j).Seconds())
		}
		lastLeave = l
	}
	if presenceSec > sessionDurSec {
		presenceSec = sessionDurSec
	}
	minPresence := int(math.Max(sessionEvalMinLivePresenceSec, sessionEvalMinLivePresenceRatio*float64(sessionDurSec)))
	if existing == nil && presenceSec < minPresence {
		return nil, errLivePresenceTooShort
	}

	joinedLateMin := 0
	if firstJoin.After(sessionStart) {
		joinedLateMin = int(firstJoin.Sub(sessionStart).Minutes())
	}
	leftEarlyMin := 0
	if sessionEnd.After(lastLeave) {
		leftEarlyMin = int(sessionEnd.Sub(lastLeave).Minutes())
	}

	var chatCount int64
	_ = s.db.WithContext(ctx).Model(&model.ChatMessage{}).
		Where("session_id = ? AND user_id = ? AND is_deleted = false", liveSessionID, studentID).
		Count(&chatCount).Error

	className, courseTitle := s.loadClassContext(ctx, session.ClassID, session.CourseID)
	contextTitle := className
	if courseTitle != "" && courseTitle != className {
		contextTitle = fmt.Sprintf("%s · %s", className, courseTitle)
	}
	teacherName := s.loadUserDisplayName(ctx, session.HostID)
	studentName := s.loadUserDisplayName(ctx, studentID)
	studyRep, studySummary := s.loadStudyAssistData(ctx, StudyScope{SessionID: liveSessionID.String()}, studentID)

	attendanceStatus := "present"
	if joinedLateMin >= 10 {
		attendanceStatus = "late"
	}

	var excludeID *uuid.UUID
	if existing != nil {
		excludeID = &existing.ID
	}
	recentAvg, _ := s.repo.RecentAverageScore(ctx, studentID, excludeID, 5)

	computed := computeLiveEvaluation(liveEvalInput{
		StudentName:        studentName,
		SessionTitle:       session.Title,
		ClassName:          className,
		CourseTitle:        courseTitle,
		TeacherName:        teacherName,
		SessionDurationSec: sessionDurSec,
		PresenceSeconds:    presenceSec,
		JoinedLateMinutes:  joinedLateMin,
		LeftEarlyMinutes:   leftEarlyMin,
		ChatMessagesCount:  int(chatCount),
		AttendanceStatus:   attendanceStatus,
		StudyReport:        studyRep,
		StudySummary:       studySummary,
		RecentAvgScore:     recentAvg,
	})

	payload := sessionEvalPromptPayload{
		SourceType:         model.SessionEvalSourceLive,
		StudentName:        studentName,
		SessionTitle:       session.Title,
		ContextTitle:       contextTitle,
		DurationSeconds:    computed.DurationSeconds,
		ActiveSeconds:      computed.ActiveSeconds,
		OverallScore:       computed.OverallScore,
		FocusScore:         computed.FocusScore,
		EngagementScore:    computed.EngagementScore,
		ComprehensionScore: computed.ComprehensionScore,
		DisciplineScore:    computed.DisciplineScore,
		PerformanceBand:    computed.PerformanceBand,
		RiskLevel:          computed.RiskLevel,
		FocusLabel:         computed.FocusLabel,
		ScoreDelta:         computed.ScoreDelta,
		Metrics:            computed.Metrics,
		Timeline:           computed.Timeline,
		StudyEvidence:      s.studyEvidence(ctx, StudyScope{SessionID: liveSessionID.String()}, studentID),
	}

	analysis, evalSource, aiModel := runHybridAIEvaluation(ctx, s.llm, payload, computed.FallbackAnalysis)

	metricsJSON, _ := json.Marshal(computed.Metrics)
	timelineJSON, _ := json.Marshal(computed.Timeline)
	analysisJSON, _ := json.Marshal(analysis)

	classID := session.ClassID
	record := &model.SessionEvaluation{
		StudentID:          studentID,
		SourceType:         model.SessionEvalSourceLive,
		SourceSessionID:    liveSessionID,
		CourseID:           session.CourseID,
		ClassID:            &classID,
		SessionTitle:       session.Title,
		ContextTitle:       contextTitle,
		SessionStartedAt:   sessionStart,
		SessionEndedAt:     sessionEnd,
		DurationSeconds:    computed.DurationSeconds,
		ActiveSeconds:      computed.ActiveSeconds,
		OverallScore:       computed.OverallScore,
		FocusScore:         computed.FocusScore,
		EngagementScore:    computed.EngagementScore,
		ComprehensionScore: computed.ComprehensionScore,
		DisciplineScore:    computed.DisciplineScore,
		PerformanceBand:    computed.PerformanceBand,
		RiskLevel:          computed.RiskLevel,
		FocusLabel:         computed.FocusLabel,
		ScoreDelta:         computed.ScoreDelta,
		MetricsJSON:        datatypes.JSON(metricsJSON),
		TimelineJSON:       datatypes.JSON(timelineJSON),
		AIAnalysisJSON:     datatypes.JSON(analysisJSON),
		EvaluationSource:   evalSource,
		AIModel:            aiModel,
	}

	if err := s.repo.Upsert(ctx, record); err != nil {
		return nil, fmt.Errorf("upsert live session evaluation: %w", err)
	}
	saved, err := s.repo.GetBySource(ctx, model.SessionEvalSourceLive, liveSessionID, studentID)
	if err != nil || saved == nil {
		return nil, err
	}

	s.notifyOnce(ctx, saved, analysis.Headline)

	return s.toDetailDTO(ctx, saved)
}

// ===== Parent APIs =====

func (s *SessionEvaluationService) ListForParent(ctx context.Context, parentID, childID uuid.UUID, f repository.SessionEvaluationFilter) (*dto.SessionEvaluationListResponseDTO, error) {
	rel, err := s.parent.childRelationWithProgress(ctx, parentID, childID)
	if err != nil {
		return nil, err
	}
	out, err := s.listByStudent(ctx, childID, f)
	if err != nil || rel.CanViewGrades {
		return out, err
	}
	for i := range out.Items {
		hideGradesItem(&out.Items[i])
	}
	return out, nil
}

func (s *SessionEvaluationService) GetForParent(ctx context.Context, parentID, childID, evalID uuid.UUID) (*dto.SessionEvaluationDetailDTO, error) {
	rel, err := s.parent.childRelationWithProgress(ctx, parentID, childID)
	if err != nil {
		return nil, err
	}
	out, err := s.getForParentInner(ctx, parentID, childID, evalID)
	if err == nil && out != nil && !rel.CanViewGrades {
		hideGradesDetail(out)
	}
	return out, err
}

func (s *SessionEvaluationService) getForParentInner(ctx context.Context, parentID, childID, evalID uuid.UUID) (*dto.SessionEvaluationDetailDTO, error) {
	eval, err := s.repo.GetByID(ctx, evalID)
	if err != nil {
		return nil, err
	}
	if eval == nil || eval.StudentID != childID {
		return nil, errSessionEvaluationNotFound
	}
	if eval.ParentViewedAt == nil {
		now := s.now().UTC()
		if err := s.repo.MarkParentViewed(ctx, eval.ID, parentID, now); err == nil {
			eval.ParentViewedAt = &now
			eval.ParentViewedBy = &parentID
		}
	}
	return s.toDetailDTO(ctx, eval)
}

func (s *SessionEvaluationService) SaveParentNote(ctx context.Context, parentID, childID, evalID uuid.UUID, note string) (*dto.SessionEvaluationDetailDTO, error) {
	rel, err := s.parent.childRelationWithProgress(ctx, parentID, childID)
	if err != nil {
		return nil, err
	}
	out, err := s.saveParentNoteInner(ctx, parentID, childID, evalID, note)
	if err == nil && out != nil && !rel.CanViewGrades {
		hideGradesDetail(out)
	}
	return out, err
}

func (s *SessionEvaluationService) saveParentNoteInner(ctx context.Context, parentID, childID, evalID uuid.UUID, note string) (*dto.SessionEvaluationDetailDTO, error) {
	trimmed := strings.TrimSpace(note)
	if len([]rune(trimmed)) > sessionEvalParentNoteMaxRunes {
		return nil, apperr.BadRequestCode("ERR_NOTE_TOO_LONG", fmt.Sprintf("Lời nhắn tối đa %d ký tự.", sessionEvalParentNoteMaxRunes))
	}
	eval, err := s.repo.GetByID(ctx, evalID)
	if err != nil {
		return nil, err
	}
	if eval == nil || eval.StudentID != childID {
		return nil, errSessionEvaluationNotFound
	}
	now := s.now().UTC()
	if err := s.repo.SaveParentNote(ctx, eval.ID, parentID, trimmed, now); err != nil {
		return nil, err
	}
	if eval.ParentViewedAt == nil {
		_ = s.repo.MarkParentViewed(ctx, eval.ID, parentID, now)
	}
	if trimmed != "" && s.parentNotice != nil {
		parentName := s.loadUserDisplayName(ctx, parentID)
		s.parentNotice.NotifyParentEvaluationNote(ctx, eval, parentName, trimmed)
	}
	updated, err := s.repo.GetByID(ctx, eval.ID)
	if err != nil || updated == nil {
		return nil, err
	}
	return s.toDetailDTO(ctx, updated)
}

func (s *SessionEvaluationService) RegenerateForParent(ctx context.Context, parentID, childID, evalID uuid.UUID) (*dto.SessionEvaluationDetailDTO, error) {
	rel, err := s.parent.childRelationWithProgress(ctx, parentID, childID)
	if err != nil {
		return nil, err
	}
	out, err := s.regenerateForParentInner(ctx, parentID, childID, evalID)
	if err == nil && out != nil && !rel.CanViewGrades {
		hideGradesDetail(out)
	}
	return out, err
}

func (s *SessionEvaluationService) regenerateForParentInner(ctx context.Context, parentID, childID, evalID uuid.UUID) (*dto.SessionEvaluationDetailDTO, error) {
	eval, err := s.repo.GetByID(ctx, evalID)
	if err != nil {
		return nil, err
	}
	if eval == nil || eval.StudentID != childID {
		return nil, errSessionEvaluationNotFound
	}
	if eval.EvaluationSource == model.EvaluationSourceAILLM && s.now().Sub(eval.UpdatedAt) < sessionEvalRegenerateCooldown {
		return nil, apperr.ConflictCode("EVAL_REGENERATE_COOLDOWN", "Báo cáo vừa được AI phân tích. Vui lòng đợi ít phút trước khi chạy lại.")
	}
	if eval.SourceType == model.SessionEvalSourceLive {
		return s.EvaluateLiveSessionForStudent(ctx, eval.SourceSessionID, childID, true)
	}
	return s.EvaluateVideoSession(ctx, eval.SourceSessionID, true, false)
}

// ===== Student APIs =====

func (s *SessionEvaluationService) ListForStudent(ctx context.Context, studentID uuid.UUID, f repository.SessionEvaluationFilter) (*dto.SessionEvaluationListResponseDTO, error) {
	return s.listByStudent(ctx, studentID, f)
}

func (s *SessionEvaluationService) GetForStudent(ctx context.Context, studentID, evalID uuid.UUID) (*dto.SessionEvaluationDetailDTO, error) {
	eval, err := s.repo.GetByID(ctx, evalID)
	if err != nil {
		return nil, err
	}
	if eval == nil || eval.StudentID != studentID {
		return nil, errSessionEvaluationNotFound
	}
	return s.toDetailDTO(ctx, eval)
}

func (s *SessionEvaluationService) EvaluateVideoForOwner(ctx context.Context, sessionID, userID uuid.UUID) (*dto.SessionEvaluationDetailDTO, error) {
	sess, err := s.learningRepo.GetByID(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil || sess.UserID != userID {
		return nil, errLearningSessionNotFound
	}
	return s.EvaluateVideoSession(ctx, sessionID, false, false)
}

func (s *SessionEvaluationService) EvaluateLiveByActor(ctx context.Context, liveSessionID, actorID uuid.UUID, isAdmin bool) ([]dto.SessionEvaluationDetailDTO, error) {
	var session model.LivestreamSession
	if err := s.db.WithContext(ctx).Where("id = ?", liveSessionID).First(&session).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSessionNotFound
		}
		return nil, err
	}
	if s.livestream != nil {
		if err := s.livestream.canManageSession(ctx, actorID, isAdmin, &session); err == nil {
			return s.EvaluateLiveSessionAll(ctx, liveSessionID, false)
		}
	} else if actorID == session.HostID || isAdmin {
		return s.EvaluateLiveSessionAll(ctx, liveSessionID, false)
	}
	// Không phải host/GV -> chỉ đánh giá chính bản thân học sinh đó nếu đã tham gia
	one, err := s.EvaluateLiveSessionForStudent(ctx, liveSessionID, actorID, false)
	if err != nil {
		return nil, err
	}
	return []dto.SessionEvaluationDetailDTO{*one}, nil
}

// ===== Helpers =====

const gradesHiddenMastery = "Con chưa cho phép phụ huynh xem điểm, nên phần mức hiểu bài và kết quả câu hỏi kiểm tra được ẩn."

// hideGradesItem / hideGradesDetail: phụ huynh có can_view_grades=false không thấy điểm hiểu bài, kết quả câu hỏi kiểm tra,
// cũng như câu nhận xét nhắc tới chúng (cùng luật lọc với khi không có bằng chứng quiz).
func hideGradesItem(item *dto.SessionEvaluationItemDTO) {
	item.ComprehensionScore = nil
	item.GradesHidden = true
	if comprehensionClaim.MatchString(item.Headline) {
		item.Headline = ""
	}
	item.Summary = dropClaimSentences(item.Summary)
}

func hideGradesDetail(d *dto.SessionEvaluationDetailDTO) {
	hideGradesItem(&d.SessionEvaluationItemDTO)
	m := &d.Metrics
	m.StudyAssistAnswered, m.StudyAssistCorrect, m.StudyAssistTimedOut = 0, 0, 0
	m.StudyAssistComprehension, m.StudyAssistResponse = nil, nil
	m.ComprehensionEvidence = "hidden"
	d.AIAnalysis = stripComprehensionClaims(d.AIAnalysis)
	d.AIAnalysis.TopicMastery = gradesHiddenMastery
}

// sessionEvalNotifyThrottle: cùng một con, cùng một bài video, phụ huynh chỉ nhận một thông báo trong khoảng này (học lại bài
// nhiều lần vẫn có phiếu riêng, xem được trong danh sách, nhưng không dội thông báo).
const sessionEvalNotifyThrottle = 6 * time.Hour

// notifyOnce gửi thông báo phiếu đúng MỘT lần: claim cột notified_at bằng UPDATE ... WHERE notified_at IS NULL (nguyên tử),
// nên hook sau /end, POST /evaluate và job quét chạy song song không gửi trùng; chạy lại AI (regenerate) cũng không gửi lại.
func (s *SessionEvaluationService) notifyOnce(ctx context.Context, saved *model.SessionEvaluation, headline string) {
	if s.parentNotice == nil || saved == nil {
		return
	}
	now := s.now().UTC()
	claimed, err := s.repo.ClaimNotification(ctx, saved.ID, now)
	if err != nil || !claimed {
		if err != nil {
			log.Printf("[SessionEvaluation] claim notification %s: %v", saved.ID, err)
		}
		return
	}
	saved.NotifiedAt = &now
	if saved.SourceType == model.SessionEvalSourceVideo && saved.LessonID != nil {
		recent, err := s.repo.NotifiedForLessonSince(ctx, saved.StudentID, *saved.LessonID, saved.ID, now.Add(-sessionEvalNotifyThrottle))
		if err == nil && recent {
			return // đã báo cho bài này gần đây: giữ notified_at (không thử lại), notified_parent_count = 0
		}
	}
	parentCount := s.parentNotice.NotifySessionEvaluated(ctx, saved, headline)
	if err := s.repo.MarkNotified(ctx, saved.ID, parentCount, now); err != nil {
		log.Printf("[SessionEvaluation] mark notified %s: %v", saved.ID, err)
	}
	saved.NotifiedParentCount = parentCount
}

func (s *SessionEvaluationService) listByStudent(ctx context.Context, studentID uuid.UUID, f repository.SessionEvaluationFilter) (*dto.SessionEvaluationListResponseDTO, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	f.PageSize = utils.ClampPageSize(f.PageSize, 15, 50)
	rows, total, stats, err := s.repo.ListByStudent(ctx, studentID, f)
	if err != nil {
		return nil, err
	}
	studentName := s.loadUserDisplayName(ctx, studentID)
	items := make([]dto.SessionEvaluationItemDTO, 0, len(rows))
	for i := range rows {
		items = append(items, mapEvaluationItem(&rows[i], studentName))
	}
	var avgRounded *float64
	if stats.AvgOverallScore != nil {
		v := round1(*stats.AvgOverallScore)
		avgRounded = &v
	}
	return &dto.SessionEvaluationListResponseDTO{
		Items: items,
		Summary: dto.SessionEvaluationSummaryDTO{
			Total:               stats.Total,
			VideoCount:          stats.VideoCount,
			LiveCount:           stats.LiveCount,
			AvgOverallScore:     avgRounded,
			NeedsAttentionCount: stats.NeedsAttentionCount,
			UnreadCount:         stats.UnreadCount,
		},
		Total:    total,
		Page:     f.Page,
		PageSize: f.PageSize,
	}, nil
}

func (s *SessionEvaluationService) toDetailDTO(ctx context.Context, e *model.SessionEvaluation) (*dto.SessionEvaluationDetailDTO, error) {
	studentName := s.loadUserDisplayName(ctx, e.StudentID)
	item := mapEvaluationItem(e, studentName)
	var metrics dto.SessionEvaluationMetricsDTO
	if len(e.MetricsJSON) > 0 {
		_ = json.Unmarshal(e.MetricsJSON, &metrics)
	}
	timeline := []dto.SessionTimelineSegmentDTO{}
	if len(e.TimelineJSON) > 0 {
		_ = json.Unmarshal(e.TimelineJSON, &timeline)
	}
	var analysis dto.SessionAIAnalysisDTO
	if len(e.AIAnalysisJSON) > 0 {
		_ = json.Unmarshal(e.AIAnalysisJSON, &analysis)
	}
	if analysis.Strengths == nil {
		analysis.Strengths = []string{}
	}
	if analysis.AreasToImprove == nil {
		analysis.AreasToImprove = []string{}
	}
	if analysis.ParentActionItems == nil {
		analysis.ParentActionItems = []string{}
	}
	if analysis.StudentNextSteps == nil {
		analysis.StudentNextSteps = []string{}
	}
	if analysis.KeyMoments == nil {
		analysis.KeyMoments = []dto.SessionKeyMomentDTO{}
	}
	return &dto.SessionEvaluationDetailDTO{
		SessionEvaluationItemDTO: item,
		Metrics:                  metrics,
		Timeline:                 timeline,
		AIAnalysis:               analysis,
	}, nil
}

func mapEvaluationItem(e *model.SessionEvaluation, studentName string) dto.SessionEvaluationItemDTO {
	var analysis dto.SessionAIAnalysisDTO
	if len(e.AIAnalysisJSON) > 0 {
		_ = json.Unmarshal(e.AIAnalysisJSON, &analysis)
	}
	return dto.SessionEvaluationItemDTO{
		ID:                  e.ID,
		StudentID:           e.StudentID,
		StudentName:         studentName,
		SourceType:          e.SourceType,
		SourceSessionID:     e.SourceSessionID,
		LessonID:            e.LessonID,
		CourseID:            e.CourseID,
		ClassID:             e.ClassID,
		SessionTitle:        e.SessionTitle,
		ContextTitle:        e.ContextTitle,
		SessionStartedAt:    e.SessionStartedAt,
		SessionEndedAt:      e.SessionEndedAt,
		DurationSeconds:     e.DurationSeconds,
		ActiveSeconds:       e.ActiveSeconds,
		OverallScore:        e.OverallScore,
		FocusScore:          e.FocusScore,
		EngagementScore:     e.EngagementScore,
		ComprehensionScore:  e.ComprehensionScore,
		DisciplineScore:     e.DisciplineScore,
		PerformanceBand:     e.PerformanceBand,
		RiskLevel:           e.RiskLevel,
		FocusLabel:          e.FocusLabel,
		ScoreDelta:          e.ScoreDelta,
		Headline:            analysis.Headline,
		Summary:             analysis.Summary,
		EvaluationSource:    e.EvaluationSource,
		AIModel:             e.AIModel,
		NotifiedParentCount: e.NotifiedParentCount,
		NotifiedAt:          e.NotifiedAt,
		ParentViewedAt:      e.ParentViewedAt,
		ParentNote:          e.ParentNote,
		ParentNoteAt:        e.ParentNoteAt,
		CreatedAt:           e.CreatedAt,
	}
}

func (s *SessionEvaluationService) loadUserDisplayName(ctx context.Context, userID uuid.UUID) string {
	var u model.User
	if err := s.db.WithContext(ctx).Select("id, full_name, user_name").Where("id = ?", userID).First(&u).Error; err != nil {
		return "Học sinh"
	}
	return displayName(&u)
}

func (s *SessionEvaluationService) loadLessonContext(ctx context.Context, lessonID uuid.UUID) (lessonTitle, courseTitle string, courseID *uuid.UUID) {
	lessonTitle = "Bài học video"
	var row struct {
		LessonTitle string
		CourseID    uuid.UUID
		CourseTitle string
	}
	err := s.db.WithContext(ctx).Table("lessons l").
		Select("l.title AS lesson_title, c.id AS course_id, c.title AS course_title").
		Joins("JOIN sections sec ON sec.id = l.section_id").
		Joins("JOIN courses c ON c.id = sec.course_id").
		Where("l.id = ?", lessonID).
		Scan(&row).Error
	if err == nil && row.LessonTitle != "" {
		lessonTitle = row.LessonTitle
		courseTitle = row.CourseTitle
		if row.CourseID != uuid.Nil {
			cid := row.CourseID
			courseID = &cid
		}
		return
	}
	var l model.Lesson
	if s.db.WithContext(ctx).Select("title").Where("id = ?", lessonID).First(&l).Error == nil && l.Title != "" {
		lessonTitle = l.Title
	}
	return
}

func (s *SessionEvaluationService) loadLessonProgress(ctx context.Context, userID, lessonID uuid.UUID) (completed bool, watchedPct *float64) {
	var lp model.LessonProgress
	err := s.db.WithContext(ctx).Where("user_id = ? AND lesson_id = ?", userID, lessonID).First(&lp).Error
	if err != nil {
		return false, nil
	}
	completed = lp.Status == "completed"
	pct, _ := lp.WatchedPct.Float64()
	if pct > 0 {
		watchedPct = &pct
	}
	return completed, watchedPct
}

func (s *SessionEvaluationService) loadClassContext(ctx context.Context, classID uuid.UUID, courseID *uuid.UUID) (className, courseTitle string) {
	className = "Lớp học trực tuyến"
	var cls model.Class
	if s.db.WithContext(ctx).Select("name, course_id").Where("id = ?", classID).First(&cls).Error == nil {
		if cls.Name != "" {
			className = cls.Name
		}
		if courseID == nil && cls.CourseID != nil {
			courseID = cls.CourseID
		}
	}
	if courseID != nil && *courseID != uuid.Nil {
		var c model.Course
		if s.db.WithContext(ctx).Select("title").Where("id = ?", *courseID).First(&c).Error == nil {
			courseTitle = c.Title
		}
	}
	return
}

func (s *SessionEvaluationService) loadStudyAssistData(ctx context.Context, scope StudyScope, studentID uuid.UUID) (*StudyReport, []string) {
	if s.studyAssist == nil || s.rdb == nil {
		return nil, nil
	}
	key, err := StudyScopeKey(scope, studentID)
	if err != nil {
		return nil, nil
	}
	var summary []string
	if pool, _, err := s.studyAssist.Status(ctx, key, studentID.String()); err == nil && pool != nil {
		summary = pool.Summary
	}
	reps, err := s.studyAssist.Report(ctx, key, studentID.String(), false)
	if err != nil || len(reps) == 0 {
		return nil, summary
	}
	rep := reps[0]
	if rep.Answered == 0 && rep.ObservedSeconds == 0 {
		return nil, summary
	}
	return &rep, summary
}

// Job quét bù (UC-G8 review #6): hook sau /end và sau khi kết thúc live chạy trong goroutine, nên phiên kết thúc đúng lúc
// backend khởi động lại sẽ không có phiếu. Job này tìm phiên trong cửa sổ gần đây chưa có phiếu và tạo bù. Cửa sổ ngắn (6 giờ)
// để không đánh giá ngược hàng nghìn phiên cũ (tốn lượt AI); mỗi lượt giới hạn số phiên.
const (
	sessionEvalSweepWindow     = 6 * time.Hour
	sessionEvalSweepSettle     = time.Minute
	sessionEvalSweepVideoLimit = 10
	sessionEvalSweepLiveLimit  = 5
)

// SweepMissing tạo phiếu cho các phiên đủ điều kiện mà chưa có phiếu. Trả số phiên video và buổi live đã xử lý.
func (s *SessionEvaluationService) SweepMissing(ctx context.Context) (videos, lives int, err error) {
	now := s.now().UTC()
	from, to := now.Add(-sessionEvalSweepWindow), now.Add(-sessionEvalSweepSettle)
	var videoIDs []uuid.UUID
	if err = s.db.WithContext(ctx).Raw(`SELECT ls.id FROM learning_sessions ls
		WHERE ls.ended_at BETWEEN ? AND ? AND ls.active_seconds >= ?
		  AND NOT EXISTS (SELECT 1 FROM session_evaluations e WHERE e.source_type = 'video' AND e.source_session_id = ls.id)
		ORDER BY ls.ended_at LIMIT ?`, from, to, sessionEvalMinAutoActiveCompletedSec, sessionEvalSweepVideoLimit).
		Scan(&videoIDs).Error; err != nil {
		return 0, 0, err
	}
	for _, id := range videoIDs {
		if _, e := s.EvaluateVideoSession(ctx, id, false, true); e != nil {
			log.Printf("[SessionEvaluation] sweep video %s: %v", id, e)
			continue
		}
		videos++
	}
	// Buổi live đã kết thúc còn học sinh (role student) chưa có phiếu. Học sinh có mặt quá ngắn không bao giờ có phiếu nên
	// buổi đó có thể được quét lại vài lượt trong cửa sổ — chỉ tốn truy vấn DB, không gọi AI.
	var liveIDs []uuid.UUID
	if err = s.db.WithContext(ctx).Raw(`SELECT l.id FROM livestream_sessions l
		WHERE l.status = 'ended' AND l.ended_at BETWEEN ? AND ?
		  AND EXISTS (SELECT 1 FROM participants p WHERE p.session_id = l.id AND p.role = 'student' AND p.user_id <> l.host_id
		      AND NOT EXISTS (SELECT 1 FROM session_evaluations e WHERE e.source_type = 'live' AND e.source_session_id = l.id AND e.student_id = p.user_id))
		ORDER BY l.ended_at LIMIT ?`, from, to, sessionEvalSweepLiveLimit).
		Scan(&liveIDs).Error; err != nil {
		return videos, 0, err
	}
	for _, id := range liveIDs {
		if _, e := s.EvaluateLiveSessionAll(ctx, id, false); e != nil {
			log.Printf("[SessionEvaluation] sweep live %s: %v", id, e)
			continue
		}
		lives++
	}
	return videos, lives, nil
}
