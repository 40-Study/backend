package service

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Hồi quy cho review UC-G8 (AGENTS_COORDINATION.md, lỗi #1–#7): điểm hiểu bài không bịa khi thiếu quiz, thông báo đúng một lần
// dù gọi song song, gộp thông báo theo bài, ẩn điểm khi phụ huynh không có quyền, ngưỡng có mặt live, không đánh giá buổi live
// chưa kết thúc, job quét bù.

type syncNotifSpy struct {
	NotificationServiceInterface
	mu   sync.Mutex
	sent []dto.CreateNotificationDTO
}

func (s *syncNotifSpy) SendNotification(req dto.CreateNotificationDTO) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, req)
	return nil
}

func (s *syncNotifSpy) count(typ string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.sent {
		if r.NotificationType == typ {
			n++
		}
	}
	return n
}

type evalFixWorld struct {
	*learningWorld
	svc    *SessionEvaluationService
	spy    *syncNotifSpy
	lesson model.Lesson
}

// claimingLLM: AI "lỡ" khẳng định con đã hiểu bài dù không có câu hỏi kiểm tra.
func claimingLLM() *stubSessionEvalLLM {
	return &stubSessionEvalLLM{configured: true, modelName: "stub", result: &dto.SessionAIAnalysisDTO{
		Headline:       "Con đã hiểu rõ bài học",
		Summary:        "Con tập trung tốt suốt 20 phút. Khả năng nắm bắt nội dung đạt 90%, con đã hiểu rõ bài. Con chỉ chuyển tab một lần.",
		Strengths:      []string{"Tập trung 97% thời gian", "Nắm vững các ý chính"},
		AreasToImprove: []string{"Giữ nhịp ở đoạn 06:41"},
		TopicMastery:   "Con nắm vững nội dung.",
	}}
}

func newEvalFixWorld(t *testing.T, grades bool) *evalFixWorld {
	w := newLearningWorld(t)
	w.must(w.db.AutoMigrate(&model.SessionEvaluation{}))
	w.link(grades, true)
	spy := &syncNotifSpy{}
	notice := NewParentActivityNotifier(repository.NewParentStudentRepository(w.db), repository.NewUserRepository(w.db), spy)
	svc := NewSessionEvaluationService(w.db, nil, nil, repository.NewLearningSessionRepository(w.db), w.ls, nil, w.svc, notice)
	svc.WithLLM(claimingLLM())
	_, lesson, _ := w.courseLessons(w.teacher, "published", false, true)
	return &evalFixWorld{learningWorld: w, svc: svc, spy: spy, lesson: lesson}
}

func (w *evalFixWorld) videoSession(endedAgo time.Duration, activeSec int) uuid.UUID {
	w.t.Helper()
	ended := time.Now().UTC().Add(-endedAgo)
	started := ended.Add(-time.Duration(activeSec+30) * time.Second)
	score, label := 85, model.LearningLabelEffective
	s := model.LearningSession{UserID: w.child.ID, LessonID: w.lesson.ID, ClientStartedAt: started, CreatedAt: started,
		EndedAt: &ended, FocusScore: &score, Label: &label, ActiveSeconds: activeSec, EventCount: 1}
	w.must(w.db.Create(&s).Error)
	w.must(w.db.Create(&model.LearningSessionEvent{SessionID: s.ID, EventType: model.LearningEventPlay, AtMs: 0,
		PositionSeconds: floatPtr(0), Rate: floatPtr(1)}).Error)
	return s.ID
}

func TestSessionEvaluationFix_NoQuizMeansNoComprehensionClaimPostgres(t *testing.T) {
	w := newEvalFixWorld(t, true)
	out, err := w.svc.EvaluateVideoSession(context.Background(), w.videoSession(time.Minute, 600), false, true)
	if err != nil || out == nil {
		t.Fatalf("evaluate: out=%v err=%v", out, err)
	}
	if out.ComprehensionScore != nil {
		t.Fatalf("no quiz -> comprehension_score must be null, got %d", *out.ComprehensionScore)
	}
	if out.Metrics.ComprehensionEvidence != ComprehensionEvidenceNone {
		t.Fatalf("evidence = %q, want none", out.Metrics.ComprehensionEvidence)
	}
	a := out.AIAnalysis
	if a.TopicMastery != noComprehensionEvidenceText {
		t.Fatalf("topic_mastery must be the fixed no-evidence text, got %q", a.TopicMastery)
	}
	all := a.Headline + " " + a.Summary + " " + strings.Join(a.Strengths, " ")
	for _, claim := range []string{"hiểu rõ", "nắm bắt", "Nắm vững"} {
		if strings.Contains(all, claim) {
			t.Fatalf("AI comprehension claim %q survived without quiz evidence: %q", claim, all)
		}
	}
	if !strings.Contains(a.Summary, "chuyển tab") || a.Headline == "" {
		t.Fatalf("non-claim sentences and a headline must remain: headline=%q summary=%q", a.Headline, a.Summary)
	}
}

func TestSessionEvaluationFix_ConcurrentTriggersNotifyOncePostgres(t *testing.T) {
	w := newEvalFixWorld(t, true)
	id := w.videoSession(time.Minute, 600)
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = w.svc.EvaluateVideoSession(context.Background(), id, false, true)
		}()
	}
	wg.Wait()
	if p, s := w.spy.count(model.NotificationTypeChildSessionEvaluated), w.spy.count(model.NotificationTypeSessionEvaluated); p != 1 || s != 1 {
		t.Fatalf("6 concurrent triggers -> want exactly 1 parent + 1 student notice, got %d + %d", p, s)
	}
	// Chạy lại AI (phụ huynh bấm "phân tích lại") không gửi thêm.
	if _, err := w.svc.EvaluateVideoSession(context.Background(), id, true, false); err != nil {
		t.Fatal(err)
	}
	if p := w.spy.count(model.NotificationTypeChildSessionEvaluated); p != 1 {
		t.Fatalf("regenerate must not re-notify, parent notices = %d", p)
	}
}

func TestSessionEvaluationFix_ThrottleAndAutoThresholdPostgres(t *testing.T) {
	w := newEvalFixWorld(t, true)
	ctx := context.Background()
	// Phiên 90 giây học thực, chưa xong bài: dưới ngưỡng tự động -> không phiếu.
	if out, err := w.svc.EvaluateVideoSession(ctx, w.videoSession(time.Minute, 90), false, true); err != nil || out != nil {
		t.Fatalf("90s session must be skipped by auto hook, got out=%v err=%v", out, err)
	}
	// Ba lần học cùng bài trong 6 giờ: ba phiếu, phụ huynh chỉ nhận một thông báo.
	for i := 0; i < 3; i++ {
		if out, err := w.svc.EvaluateVideoSession(ctx, w.videoSession(time.Duration(3-i)*time.Hour, 400), false, true); err != nil || out == nil {
			t.Fatalf("session %d: out=%v err=%v", i, out, err)
		}
	}
	var n int64
	w.must(w.db.Model(&model.SessionEvaluation{}).Where("student_id = ?", w.child.ID).Count(&n).Error)
	if n != 3 {
		t.Fatalf("want 3 evaluations, got %d", n)
	}
	if p := w.spy.count(model.NotificationTypeChildSessionEvaluated); p != 1 {
		t.Fatalf("same lesson 3x within 6h -> want 1 parent notice, got %d", p)
	}
}

func TestSessionEvaluationFix_GradesHiddenForParentPostgres(t *testing.T) {
	w := newEvalFixWorld(t, false) // con tắt quyền xem điểm
	ctx := context.Background()
	comp := 80
	analysis, _ := json.Marshal(dto.SessionAIAnalysisDTO{Headline: "Con trả lời đúng 4/5 câu hỏi kiểm tra",
		Summary: "Con học tập trung. Con trả lời đúng 4/5 câu quiz.", TopicMastery: "Đạt 80% điểm nắm bài."})
	metrics, _ := json.Marshal(dto.SessionEvaluationMetricsDTO{StudyAssistAnswered: 5, StudyAssistCorrect: 4, StudyAssistComprehension: &comp,
		ComprehensionEvidence: ComprehensionEvidenceQuiz})
	now := time.Now().UTC()
	e := model.SessionEvaluation{StudentID: w.child.ID, SourceType: model.SessionEvalSourceVideo, SourceSessionID: uuid.New(),
		SessionTitle: "Bài 1", SessionStartedAt: now.Add(-time.Hour), SessionEndedAt: now, OverallScore: 82, ComprehensionScore: &comp,
		PerformanceBand: model.PerformanceBandGood, RiskLevel: "low", MetricsJSON: datatypes.JSON(metrics), AIAnalysisJSON: datatypes.JSON(analysis),
		TimelineJSON: datatypes.JSON([]byte("[]"))}
	w.must(w.db.Create(&e).Error)

	d, err := w.svc.GetForParent(ctx, w.parent.ID, w.child.ID, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !d.GradesHidden || d.ComprehensionScore != nil || d.Metrics.StudyAssistAnswered != 0 || d.Metrics.StudyAssistComprehension != nil {
		t.Fatalf("grades must be hidden: hidden=%v comp=%v answered=%d", d.GradesHidden, d.ComprehensionScore, d.Metrics.StudyAssistAnswered)
	}
	if strings.Contains(d.AIAnalysis.Summary+d.AIAnalysis.Headline+d.AIAnalysis.TopicMastery, "4/5") {
		t.Fatalf("quiz result leaked in AI text: %+v", d.AIAnalysis)
	}
	list, err := w.svc.ListForParent(ctx, w.parent.ID, w.child.ID, repository.SessionEvaluationFilter{})
	if err != nil || len(list.Items) != 1 || list.Items[0].ComprehensionScore != nil || !list.Items[0].GradesHidden {
		t.Fatalf("list must hide grades too: %+v err=%v", list, err)
	}
	// Học sinh vẫn thấy điểm của mình.
	own, err := w.svc.GetForStudent(ctx, w.child.ID, e.ID)
	if err != nil || own.ComprehensionScore == nil || own.GradesHidden {
		t.Fatalf("student must still see own grades: %+v err=%v", own, err)
	}
}

func (w *evalFixWorld) live(status model.LivestreamSessionStatus) model.LivestreamSession {
	w.t.Helper()
	cls := w.class("Lớp live "+uuid.NewString()[:6], "active", nil)
	start := time.Now().UTC().Add(-60 * time.Minute)
	l := model.LivestreamSession{Title: "Buổi live", HostID: w.teacher.ID, ClassID: cls.ID, RoomName: "room-" + uuid.NewString(),
		Status: status, StartedAt: &start}
	if status == model.LivestreamStatusEnded {
		end := time.Now().UTC().Add(-2 * time.Minute)
		l.EndedAt = &end
	}
	w.must(w.db.Create(&l).Error)
	return l
}

func (w *evalFixWorld) join(l model.LivestreamSession, user model.User, role model.ParticipantRole, from time.Duration, stay time.Duration) {
	w.t.Helper()
	j := l.StartedAt.Add(from)
	left := j.Add(stay)
	w.must(w.db.Create(&model.Participant{SessionID: l.ID, UserID: user.ID, Role: role, JoinedAt: j, LeftAt: &left}).Error)
}

func TestSessionEvaluationFix_LiveGuardsPostgres(t *testing.T) {
	w := newEvalFixWorld(t, true)
	ctx := context.Background()

	// Buổi còn live: học sinh tự gọi -> 409, không tạo phiếu.
	running := w.live(model.LivestreamStatusLive)
	w.join(running, w.child, model.ParticipantRoleStudent, time.Minute, 30*time.Minute)
	_, err := w.svc.EvaluateLiveSessionForStudent(ctx, running.ID, w.child.ID, false)
	wantKnown(t, err, 409, "ERR_LIVE_NOT_ENDED")

	// Buổi đã kết thúc: con có mặt 3 phút (dưới ngưỡng), một "viewer" có mặt cả buổi -> không ai có phiếu.
	ended := w.live(model.LivestreamStatusEnded)
	w.join(ended, w.child, model.ParticipantRoleStudent, 5*time.Minute, 3*time.Minute)
	viewer := w.user("viewer_"+uuid.NewString()[:6]+"@example.com", "STUDENT")
	w.join(ended, viewer, model.ParticipantRoleViewer, time.Minute, 50*time.Minute)
	res, err := w.svc.EvaluateLiveSessionAll(ctx, ended.ID, false)
	if err != nil || len(res) != 0 {
		t.Fatalf("short presence and viewer must not be evaluated, got %d err=%v", len(res), err)
	}
	_, err = w.svc.EvaluateLiveSessionForStudent(ctx, ended.ID, w.child.ID, false)
	wantKnown(t, err, 400, "ERR_PRESENCE_TOO_SHORT")
	if p := w.spy.count(model.NotificationTypeChildSessionEvaluated); p != 0 {
		t.Fatalf("no parent notice expected, got %d", p)
	}

	// Có mặt đủ lâu -> có phiếu.
	ok := w.live(model.LivestreamStatusEnded)
	w.join(ok, w.child, model.ParticipantRoleStudent, 2*time.Minute, 50*time.Minute)
	res, err = w.svc.EvaluateLiveSessionAll(ctx, ok.ID, false)
	if err != nil || len(res) != 1 {
		t.Fatalf("want 1 live evaluation, got %d err=%v", len(res), err)
	}
}

func TestSessionEvaluationFix_SweepMissingPostgres(t *testing.T) {
	w := newEvalFixWorld(t, true)
	ctx := context.Background()
	missed := w.videoSession(10*time.Minute, 400) // hook bị lỡ
	w.videoSession(10*time.Minute, 30)            // quá ngắn: không quét
	w.videoSession(30*time.Hour, 400)             // ngoài cửa sổ: không đánh giá ngược
	videos, _, err := w.svc.SweepMissing(ctx)
	if err != nil || videos != 1 {
		t.Fatalf("want 1 swept video, got %d err=%v", videos, err)
	}
	if got, _ := w.svc.repo.GetBySource(ctx, model.SessionEvalSourceVideo, missed, w.child.ID); got == nil {
		t.Fatal("missed session must now have an evaluation")
	}
	if videos, _, _ = w.svc.SweepMissing(ctx); videos != 0 {
		t.Fatalf("second sweep must find nothing, got %d", videos)
	}
}
