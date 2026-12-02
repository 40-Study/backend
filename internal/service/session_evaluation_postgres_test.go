package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type evalNotifSpy struct {
	NotificationServiceInterface
	sent []dto.CreateNotificationDTO
}

func (s *evalNotifSpy) SendNotification(req dto.CreateNotificationDTO) error {
	s.sent = append(s.sent, req)
	return nil
}

func TestSessionEvaluation_VideoAndLiveEndToEndPostgres(t *testing.T) {
	w := newLearningWorld(t)
	ctx := context.Background()
	w.must(w.db.AutoMigrate(&model.SessionEvaluation{}))

	// Tạo 2 phụ huynh: w.parent có quyền xem tiến độ, parentNoProgress bị tắt quyền xem tiến độ.
	w.link(true, true)
	parentNoProgress := w.user("parent_noprog@example.com", "PARENT")
	relNoProg := model.ParentStudentRelation{
		ParentUserID:  parentNoProgress.ID,
		StudentUserID: w.child.ID,
		Relationship:  "parent",
		Status:        model.ParentStudentStatusActive,
	}
	w.must(w.db.Create(&relNoProg).Error)
	w.must(w.db.Model(&relNoProg).Update("can_view_progress", false).Error)

	notifSpy := &evalNotifSpy{}
	parentNotice := NewParentActivityNotifier(
		repository.NewParentStudentRepository(w.db),
		repository.NewUserRepository(w.db),
		notifSpy,
	)

	learningRepo := repository.NewLearningSessionRepository(w.db)
	evalSvc := NewSessionEvaluationService(w.db, nil, nil, learningRepo, w.ls, nil, w.svc, parentNotice)
	mockAI := &stubSessionEvalLLM{
		configured: true,
		modelName:  "DeepSeek-V4-Flash",
		result: &dto.SessionAIAnalysisDTO{
			Headline:          "AI: Con tập trung rất tốt trong bài học video",
			Summary:           "Con duy trì nhịp tập trung ổn định suốt bài học và chủ động tua lại phần trọng tâm.",
			Strengths:         []string{"Tỷ lệ tập trung cao suốt phiên học"},
			AreasToImprove:    []string{"Cần ôn kỹ lại đoạn 01:00–01:20"},
			ParentActionItems: []string{"Khen ngợi tinh thần tự giác của con hôm nay"},
			StudentNextSteps:  []string{"Xem lại mốc 01:00 và làm bài tập củng cố"},
			TopicMastery:      "Nắm tốt ý chính bài học.",
		},
	}
	evalSvc.WithLLM(mockAI)

	// 1) VIDEO SESSION EVALUATION
	_, lesson, _ := w.courseLessons(w.teacher, "published", false, true)
	started := time.Now().UTC().Add(-8 * time.Minute)
	ended := time.Now().UTC().Add(-1 * time.Minute)
	score := 88
	label := model.LearningLabelEffective
	vsess := model.LearningSession{
		UserID:          w.child.ID,
		LessonID:        lesson.ID,
		ClientStartedAt: started,
		CreatedAt:       started,
		EndedAt:         &ended,
		FocusScore:      &score,
		Label:           &label,
		ActiveSeconds:   400,
		EventCount:      4,
	}
	w.must(w.db.Create(&vsess).Error)
	w.must(w.db.Create(&[]model.LearningSessionEvent{
		{SessionID: vsess.ID, EventType: model.LearningEventPlay, AtMs: 0, PositionSeconds: floatPtr(0), Rate: floatPtr(1.0)},
		{SessionID: vsess.ID, EventType: model.LearningEventSeek, AtMs: 90_000, FromSeconds: floatPtr(80), ToSeconds: floatPtr(60)},
		{SessionID: vsess.ID, EventType: model.LearningEventSeek, AtMs: 120_000, FromSeconds: floatPtr(82), ToSeconds: floatPtr(60)},
		{SessionID: vsess.ID, EventType: model.LearningEventInteraction, AtMs: 360_000, PositionSeconds: floatPtr(360)},
	}).Error)

	videoEval, err := evalSvc.EvaluateVideoSession(ctx, vsess.ID, false, false)
	if err != nil {
		t.Fatalf("EvaluateVideoSession failed: %v", err)
	}
	if videoEval.EvaluationSource != model.EvaluationSourceAILLM || videoEval.AIModel != "DeepSeek-V4-Flash" {
		t.Fatalf("expected ai_llm/DeepSeek-V4-Flash, got %s/%s", videoEval.EvaluationSource, videoEval.AIModel)
	}
	if videoEval.NotifiedParentCount != 1 {
		t.Fatalf("expected only 1 parent (with CanViewProgress=true) notified, got %d", videoEval.NotifiedParentCount)
	}

	// Kiểm tra thông báo gửi đúng cho w.parent (child_session_evaluated) và học sinh (session_evaluated), KHÔNG gửi cho parentNoProgress.
	if len(notifSpy.sent) != 2 {
		t.Fatalf("expected 2 notification batches (parent + student), got %d", len(notifSpy.sent))
	}
	parentNotif := notifSpy.sent[0]
	if parentNotif.NotificationType != model.NotificationTypeChildSessionEvaluated || len(parentNotif.UserIDs) != 1 || parentNotif.UserIDs[0] != w.parent.ID {
		t.Fatalf("unexpected parent notification: %+v", parentNotif)
	}
	var payload map[string]interface{}
	w.must(json.Unmarshal(parentNotif.Data, &payload))
	if payload["evaluation_id"] != videoEval.ID.String() || payload["source_type"] != "video" {
		t.Fatalf("unexpected notification payload: %+v", payload)
	}
	if notifSpy.sent[1].NotificationType != model.NotificationTypeSessionEvaluated || notifSpy.sent[1].UserIDs[0] != w.child.ID {
		t.Fatalf("unexpected student notification: %+v", notifSpy.sent[1])
	}

	// 2) LIVE SESSION EVALUATION
	cls := w.class("Lớp Toán Live", "active", nil)
	liveStart := time.Now().UTC().Add(-60 * time.Minute)
	liveEnd := time.Now().UTC().Add(-2 * time.Minute)
	live := model.LivestreamSession{
		Title:     "Ôn tập chương Hàm số",
		HostID:    w.teacher.ID,
		ClassID:   cls.ID,
		RoomName:  "room-" + uuid.NewString(),
		Status:    model.LivestreamStatusEnded,
		StartedAt: &liveStart,
		EndedAt:   &liveEnd,
	}
	w.must(w.db.Create(&live).Error)
	// Host + Student tham gia
	w.must(w.db.Create(&model.Participant{
		SessionID: live.ID, UserID: w.teacher.ID, Role: model.ParticipantRoleTeacher,
		JoinedAt: liveStart, LeftAt: &liveEnd, IsActive: false,
	}).Error)
	studentJoin := liveStart.Add(3 * time.Minute)
	w.must(w.db.Create(&model.Participant{
		SessionID: live.ID, UserID: w.child.ID, Role: model.ParticipantRoleStudent,
		JoinedAt: studentJoin, LeftAt: &liveEnd, IsActive: false,
	}).Error)
	w.must(w.db.Create(&model.ChatMessage{
		SessionID: live.ID, UserID: w.child.ID, Message: "Em hiểu phần đạo hàm rồi ạ!",
	}).Error)

	liveEvals, err := evalSvc.EvaluateLiveSessionAll(ctx, live.ID, false)
	if err != nil {
		t.Fatalf("EvaluateLiveSessionAll failed: %v", err)
	}
	if len(liveEvals) != 1 || liveEvals[0].StudentID != w.child.ID || liveEvals[0].SourceType != model.SessionEvalSourceLive {
		t.Fatalf("expected 1 live eval for child (skipping host), got %+v", liveEvals)
	}
	if liveEvals[0].Metrics.ChatMessagesCount != 1 {
		t.Fatalf("expected 1 chat message counted, got %d", liveEvals[0].Metrics.ChatMessagesCount)
	}

	// 3) PARENT LIST, DETAIL (marks ParentViewedAt), NOTE (notifies student), PERMISSION CHECK
	listResp, err := evalSvc.ListForParent(ctx, w.parent.ID, w.child.ID, repository.SessionEvaluationFilter{})
	if err != nil {
		t.Fatalf("ListForParent failed: %v", err)
	}
	if listResp.Total != 2 || listResp.Summary.VideoCount != 1 || listResp.Summary.LiveCount != 1 || listResp.Summary.UnreadCount != 2 {
		t.Fatalf("unexpected list summary: total=%d summary=%+v", listResp.Total, listResp.Summary)
	}

	// Lọc theo source_type=live
	liveOnly, err := evalSvc.ListForParent(ctx, w.parent.ID, w.child.ID, repository.SessionEvaluationFilter{SourceType: "live"})
	if err != nil || liveOnly.Total != 1 {
		t.Fatalf("expected 1 live eval when filtered, got total=%d err=%v", liveOnly.Total, err)
	}

	// Phụ huynh mở chi tiết -> tự đánh dấu ParentViewedAt
	detail, err := evalSvc.GetForParent(ctx, w.parent.ID, w.child.ID, videoEval.ID)
	if err != nil {
		t.Fatalf("GetForParent failed: %v", err)
	}
	if detail.ParentViewedAt == nil {
		t.Fatalf("expected ParentViewedAt to be stamped on first parent view")
	}

	// Phụ huynh gửi lời nhắn khích lệ -> lưu vào DB và gửi thông báo tới con
	beforeCount := len(notifSpy.sent)
	noted, err := evalSvc.SaveParentNote(ctx, w.parent.ID, w.child.ID, videoEval.ID, "Con học rất chăm chỉ, mẹ tự hào về con!")
	if err != nil {
		t.Fatalf("SaveParentNote failed: %v", err)
	}
	if noted.ParentNote == nil || *noted.ParentNote != "Con học rất chăm chỉ, mẹ tự hào về con!" {
		t.Fatalf("expected saved parent note, got %+v", noted.ParentNote)
	}
	if len(notifSpy.sent) != beforeCount+1 {
		t.Fatalf("expected student notification after parent note")
	}

	// Phụ huynh bị tắt quyền xem tiến độ -> 403 ERR_CHILD_PERMISSION_DENIED
	_, err = evalSvc.ListForParent(ctx, parentNoProgress.ID, w.child.ID, repository.SessionEvaluationFilter{})
	wantKnown(t, err, 403, "ERR_CHILD_PERMISSION_DENIED")

	// Người lạ (teacher) -> 403 ERR_CHILD_NOT_LINKED
	_, err = evalSvc.ListForParent(ctx, w.teacher.ID, w.child.ID, repository.SessionEvaluationFilter{})
	wantKnown(t, err, 403, "ERR_CHILD_NOT_LINKED")

	// Học sinh xem danh sách và chi tiết của chính mình (thấy luôn lời nhắn phụ huynh)
	studentDetail, err := evalSvc.GetForStudent(ctx, w.child.ID, videoEval.ID)
	if err != nil || studentDetail.ParentNote == nil {
		t.Fatalf("student should see own evaluation with parent note, got err=%v detail=%+v", err, studentDetail)
	}
}
