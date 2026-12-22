package service

// Persisted study session analytics: 30-second attention bins, 2-minute intervention quizzes and the transcript/chapter
// archive. Redis keeps the live state (study_assist.go); this service owns the Postgres
// side. Formative only: nothing here changes an official grade.

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// StudyScopeAccess is the membership check shared with the study-assist handler:
// (ctx, scope, user, admin, generate) -> (isTeacher, error).
type StudyScopeAccess func(context.Context, StudyScope, uuid.UUID, bool, bool) (bool, error)

type StudySessionAnalyticsService struct {
	db      *gorm.DB
	study   *StudyAssistService
	access  StudyScopeAccess
	parents repository.ParentStudentRepositoryInterface
	now     func() time.Time
}

func NewStudySessionAnalyticsService(db *gorm.DB, study *StudyAssistService, access StudyScopeAccess, parents repository.ParentStudentRepositoryInterface) *StudySessionAnalyticsService {
	return &StudySessionAnalyticsService{db: db, study: study, access: access, parents: parents, now: time.Now}
}

type analyticsScope struct {
	Type string
	ID   uuid.UUID
}

func scopeFromStudy(scope StudyScope) (analyticsScope, error) {
	if (scope.LessonID == "") == (scope.SessionID == "") {
		return analyticsScope{}, aiInvalid("Chọn đúng một bài video hoặc phòng live.")
	}
	typ, raw := model.StudyScopeVOD, scope.LessonID
	if scope.SessionID != "" {
		typ, raw = model.StudyScopeLive, scope.SessionID
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return analyticsScope{}, aiInvalid("Mã bài học/phòng học không hợp lệ.")
	}
	return analyticsScope{Type: typ, ID: id}, nil
}

func finite(values ...float64) bool {
	for _, v := range values {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

const attentionBinSeconds = 30.0

func validAttentionBin(b StudyAttentionBin) bool {
	return finite(b.BinStartSec, b.FocusScore, b.OnTabSeconds, b.GazeAlignedSeconds, b.TakingNotesSeconds, b.LookAwaySeconds, b.FaceAbsentSeconds, b.DrowsySeconds) &&
		b.BinStartSec >= 0 && b.BinStartSec <= 86400 && b.FocusScore >= 0 && b.FocusScore <= 100 && b.InteractionCount >= 0 && b.InteractionCount <= 100000
}

// binSeconds clamps a per-bin counter into [0, 30]: a bin is 30 seconds long, so a larger value is a client rounding artefact.
func binSeconds(v float64) float64 { return math.Max(0, math.Min(v, attentionBinSeconds)) }

func pickEnum(value, fallback string, allowed ...string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback, true
	}
	for _, a := range allowed {
		if value == a {
			return value, true
		}
	}
	return "", false
}

// RecordAttentionBin persists one 30-second bin. Same (user, scope, bin_start_sec) overwrites the earlier row, so a
// retried batch never double counts. It is the hook the Observe handler calls when the extended bin fields are present.
func (s *StudySessionAnalyticsService) RecordAttentionBin(ctx context.Context, userID string, scope StudyScope, bin StudyAttentionBin) error {
	user, err := uuid.Parse(userID)
	if err != nil {
		return aiInvalid("Mã người dùng không hợp lệ.")
	}
	sc, err := scopeFromStudy(scope)
	if err != nil {
		return err
	}
	state, ok1 := pickEnum(bin.State, model.AttentionStateFocused, model.AttentionStateFocused, model.AttentionStateDrifting, model.AttentionStateDistracted)
	camera, ok2 := pickEnum(bin.CameraMode, "off", "on", "off")
	calibration, ok3 := pickEnum(bin.CalibrationQuality, "none", "none", "initial", "quiz_calibrated")
	if !validAttentionBin(bin) || !ok1 || !ok2 || !ok3 {
		return aiInvalid("Khung quan sát không hợp lệ.")
	}
	var gaze *float64
	if camera == "on" { // camera off: no gaze value is ever stored
		g := binSeconds(bin.GazeAlignedSeconds)
		gaze = &g
	}
	row := model.SessionAttentionBin{
		UserID: user, ScopeType: sc.Type, ScopeID: sc.ID, BinStartSec: int(bin.BinStartSec/attentionBinSeconds) * int(attentionBinSeconds),
		OnTabSeconds: binSeconds(bin.OnTabSeconds), GazeAlignedSeconds: gaze, TakingNotesSeconds: binSeconds(bin.TakingNotesSeconds),
		LookAwaySeconds: binSeconds(bin.LookAwaySeconds), FaceAbsentSeconds: binSeconds(bin.FaceAbsentSeconds), DrowsySeconds: binSeconds(bin.DrowsySeconds),
		InteractionCount: bin.InteractionCount, FocusScore: bin.FocusScore, State: state, CameraMode: camera, CalibrationQuality: calibration,
		SharingOff: !bin.Shared,
	}
	row.CreatedAt, row.UpdatedAt = s.now().UTC(), s.now().UTC()
	err = s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_id"}, {Name: "scope_type"}, {Name: "scope_id"}, {Name: "bin_start_sec"}},
		DoUpdates: clause.AssignmentColumns([]string{"on_tab_seconds", "gaze_aligned_seconds", "taking_notes_seconds", "look_away_seconds",
			"face_absent_seconds", "drowsy_seconds", "interaction_count", "focus_score", "state", "camera_mode", "calibration_quality", "sharing_off", "updated_at"}),
	}).Create(&row).Error
	if err != nil {
		return fmt.Errorf("save attention bin: %w", err)
	}
	return nil
}
