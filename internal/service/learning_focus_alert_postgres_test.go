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
	"study.com/v1/internal/socket"
)

// Cảnh báo phụ huynh child_distracted (bug Discord 1578982105466273852) trên Postgres THẬT: /end -> finalize -> bảng
// notifications, gồm công tắc push_child_focus_alerts và luật ôn bài đã hoàn thành.

// withFocusAlerts gắn ParentActivityNotifier thật và chạy đồng bộ việc nền để test đọc được thông báo ngay sau End.
func (w *learningWorld) withFocusAlerts() *NotificationService {
	notifications := NewNotificationService(repository.NewNotificationRepository(w.db), socket.NewNotifier(socket.NewHub()))
	w.ls.SetFocusAlertNotifier(NewParentActivityNotifier(repository.NewParentStudentRepository(w.db),
		repository.NewUserRepository(w.db), notifications))
	w.ls.goAsync = func(fn func()) { fn() }
	return notifications
}

// distractedSession: 10 phút đang phát, chuyển tab 8 lần mỗi lần 40 giây -> 43 distracted (xem
// TestFocusTuning_FrequentSwitchingWhilePlayingIsDistracted).
func (w *learningWorld) distractedSession(lesson model.Lesson) *dto.LearningSessionResultDTO {
	w.t.Helper()
	ctx := context.Background()
	id := w.start(lesson)
	events := []dto.LearningEventDTO{{Type: model.LearningEventPlay, AtMs: at(0)}}
	for i := int64(0); i < 8; i++ {
		start := 20 + i*70
		events = append(events, dto.LearningEventDTO{Type: model.LearningEventTabHidden, AtMs: at(start)},
			dto.LearningEventDTO{Type: model.LearningEventTabVisible, AtMs: at(start + 40)})
	}
	w.must(w.ls.AddEvents(ctx, id, w.child.ID, dto.LearningEventsDTO{Events: events}))
	w.must(w.db.Exec("UPDATE learning_sessions SET created_at = ? WHERE id = ?", time.Now().Add(-10*time.Minute), id).Error)
	res, err := w.ls.End(ctx, id, w.child.ID)
	w.must(err)
	return res
}

func TestFocusAlert_DistractedSessionNotifiesParent_Postgres(t *testing.T) {
	w := newLearningWorld(t)
	w.link(false, false)
	w.withFocusAlerts()
	_, l1, _ := w.courseLessons(w.teacher, "published", false, true)

	res := w.distractedSession(l1)
	if res.Label == nil || *res.Label != model.LearningLabelDistracted {
		t.Fatalf("dữ liệu test phải ra distracted, nhận %+v", res)
	}
	got := w.noticesOf(w.parent.ID)
	if len(got) != 1 || got[0].NotificationType != model.NotificationTypeChildDistracted {
		t.Fatalf("phụ huynh phải nhận đúng 1 child_distracted, nhận %+v", got)
	}
	var data map[string]interface{}
	w.must(json.Unmarshal(got[0].Data, &data))
	if data["child_id"] != w.child.ID.String() || data["lesson_id"] != l1.ID.String() || data["session_title"] != "B1" ||
		data["focus_label"] != model.LearningLabelDistracted || data["tab_switches"] != float64(8) || data["focus_score"] != float64(43) ||
		data["learning_session_id"] != res.SessionID.String() {
		t.Errorf("payload child_distracted: %v", data)
	}
	if n := w.noticesOf(w.child.ID); len(n) != 0 {
		t.Errorf("học viên không nhận child_distracted: %+v", n)
	}

	// Mỗi phiên một cảnh báo, không giới hạn số lần (quyết định user).
	w.distractedSession(l1)
	if n := w.noticesOf(w.parent.ID); len(n) != 2 {
		t.Fatalf("phiên thứ hai cũng phải báo, nhận %d", len(n))
	}
}

func TestFocusAlert_RespectsProgressPermissionAndMuteSetting_Postgres(t *testing.T) {
	w := newLearningWorld(t)
	notifications := w.withFocusAlerts()
	w.link(false, false)
	_, l1, _ := w.courseLessons(w.teacher, "published", false, true)
	// Phụ huynh thứ hai bị con tắt quyền xem tiến độ: không nhận.
	p2 := w.user("p2", "PARENT")
	rel2 := model.ParentStudentRelation{ParentUserID: p2.ID, StudentUserID: w.child.ID, Status: model.ParentStudentStatusActive, CanViewProgress: true}
	w.must(w.db.Create(&rel2).Error)
	w.must(w.db.Model(&rel2).Update("can_view_progress", false).Error)

	// Phụ huynh chính tắt công tắc: vẫn lưu hộp thông báo (như mọi công tắc push_*), cài đặt đọc lại đúng là false.
	off := false
	if _, err := notifications.UpdateSettings(w.parent.ID, dto.UpdateNotificationSettingsDTO{PushChildFocusAlerts: &off}); err != nil {
		t.Fatal(err)
	}
	settings, err := notifications.GetSettings(w.parent.ID)
	if err != nil || settings.PushChildFocusAlerts {
		t.Fatalf("push_child_focus_alerts phải lưu false: %+v %v", settings, err)
	}
	muted := notifications.pushMutedUsers([]uuid.UUID{w.parent.ID, p2.ID}, model.NotificationTypeChildDistracted)
	if !muted[w.parent.ID] || muted[p2.ID] {
		t.Fatalf("chỉ phụ huynh đã tắt bị chặn đẩy child_distracted (p2 dùng mặc định bật): %v", muted)
	}

	w.distractedSession(l1)
	if n := w.noticesOf(w.parent.ID); len(n) != 1 {
		t.Fatalf("tắt đẩy vẫn lưu hộp thông báo, nhận %d", len(n))
	}
	if n := w.noticesOf(p2.ID); len(n) != 0 {
		t.Fatalf("phụ huynh không có quyền xem tiến độ không được nhận: %+v", n)
	}
}

func TestFocusAlert_ReviewingCompletedLessonIsNotSuperficial_Postgres(t *testing.T) {
	w := newLearningWorld(t)
	w.link(false, false)
	w.withFocusAlerts()
	ctx := context.Background()
	_, l1, _ := w.courseLessons(w.teacher, "published", false, true)
	var enrollment model.Enrollment
	w.must(w.db.Where("user_id = ?", w.child.ID).First(&enrollment).Error)
	done := time.Now().Add(-24 * time.Hour)
	w.must(w.db.Create(&model.LessonProgress{UserID: w.child.ID, LessonID: l1.ID, EnrollmentID: enrollment.ID,
		Status: "completed", CompletedAt: &done}).Error)

	// Xem 2x, tua tới 4 lần trong 20 phút: bài mới là superficial; bài đã xong từ hôm qua là ôn bài -> effective.
	id := w.start(l1)
	rate := 2.0
	events := []dto.LearningEventDTO{{Type: model.LearningEventPlay, AtMs: at(0), Rate: &rate}}
	for i := int64(0); i < 4; i++ {
		from, to := float64(i*200+100), float64(i*200+300)
		events = append(events, dto.LearningEventDTO{Type: model.LearningEventSeek, AtMs: at(60 * (i + 1)), FromSeconds: &from, ToSeconds: &to})
	}
	w.must(w.ls.AddEvents(ctx, id, w.child.ID, dto.LearningEventsDTO{Events: events}))
	w.must(w.db.Exec("UPDATE learning_sessions SET created_at = ? WHERE id = ?", time.Now().Add(-20*time.Minute), id).Error)
	res, err := w.ls.End(ctx, id, w.child.ID)
	w.must(err)
	if res.Label == nil || *res.Label != model.LearningLabelEffective {
		t.Fatalf("ôn bài đã hoàn thành phải effective, nhận %+v", res)
	}
	if n := w.noticesOf(w.parent.ID); len(n) != 0 {
		t.Fatalf("ôn bài không được báo phụ huynh: %+v", n)
	}
}

// Lô sự kiện cuối tới SAU lệnh /end (sendBeacon và fetch keepalive chạy song song): lần chốt đầu còn effective nên chưa báo,
// lần tính lại thấy distracted thì báo đúng một lần; đọc kết quả lần nữa không báo trùng.
func TestFocusAlert_LateBatchAfterEndAlertsParentOnce_Postgres(t *testing.T) {
	w := newLearningWorld(t)
	w.link(false, false)
	w.withFocusAlerts()
	ctx := context.Background()
	_, l1, _ := w.courseLessons(w.teacher, "published", false, true)

	id := w.start(l1)
	w.must(w.ls.AddEvents(ctx, id, w.child.ID, dto.LearningEventsDTO{Events: []dto.LearningEventDTO{{Type: model.LearningEventPlay, AtMs: at(0)}}}))
	w.must(w.db.Exec("UPDATE learning_sessions SET created_at = ? WHERE id = ?", time.Now().Add(-10*time.Minute), id).Error)
	first, err := w.ls.End(ctx, id, w.child.ID)
	w.must(err)
	if first.Label == nil || *first.Label == model.LearningLabelDistracted {
		t.Fatalf("lần chốt đầu (chưa có lô chuyển tab) không được là distracted: %+v", first)
	}
	if n := w.noticesOf(w.parent.ID); len(n) != 0 {
		t.Fatalf("chưa distracted thì chưa báo: %+v", n)
	}

	events := []dto.LearningEventDTO{}
	for i := int64(0); i < 8; i++ {
		start := 20 + i*70
		events = append(events, dto.LearningEventDTO{Type: model.LearningEventTabHidden, AtMs: at(start)},
			dto.LearningEventDTO{Type: model.LearningEventTabVisible, AtMs: at(start + 40)})
	}
	w.must(w.ls.AddEvents(ctx, id, w.child.ID, dto.LearningEventsDTO{Events: events}))
	second, err := w.ls.End(ctx, id, w.child.ID)
	w.must(err)
	if second.Label == nil || *second.Label != model.LearningLabelDistracted {
		t.Fatalf("tính lại với lô tới muộn phải ra distracted: %+v", second)
	}
	got := w.noticesOf(w.parent.ID)
	if len(got) != 1 || got[0].NotificationType != model.NotificationTypeChildDistracted {
		t.Fatalf("lô tới muộn đổi nhãn thành distracted phải báo phụ huynh 1 lần, nhận %+v", got)
	}

	// Đánh cờ tính lại lần nữa (lô muộn thứ hai): vẫn chỉ một thông báo cho phiên này.
	w.must(w.db.Model(&model.LearningSession{}).Where("id = ?", id).Update("recompute_pending", true).Error)
	if _, err := w.ls.End(ctx, id, w.child.ID); err != nil {
		t.Fatal(err)
	}
	if n := w.noticesOf(w.parent.ID); len(n) != 1 {
		t.Fatalf("tính lại lần hai không được báo trùng, nhận %d", len(n))
	}
}

// Phiên đã báo lúc chốt đầu rồi nhận lô muộn: tính lại không báo thêm.
func TestFocusAlert_RefinalizeAfterAlertedSessionDoesNotAlertAgain_Postgres(t *testing.T) {
	w := newLearningWorld(t)
	w.link(false, false)
	w.withFocusAlerts()
	ctx := context.Background()
	_, l1, _ := w.courseLessons(w.teacher, "published", false, true)

	res := w.distractedSession(l1)
	if n := w.noticesOf(w.parent.ID); len(n) != 1 {
		t.Fatalf("chốt đầu phải báo 1 lần, nhận %d", len(n))
	}
	w.must(w.db.Model(&model.LearningSession{}).Where("id = ?", res.SessionID).Update("recompute_pending", true).Error)
	if _, err := w.ls.End(ctx, res.SessionID, w.child.ID); err != nil {
		t.Fatal(err)
	}
	if n := w.noticesOf(w.parent.ID); len(n) != 1 {
		t.Fatalf("tính lại không được báo thêm, nhận %d", len(n))
	}
}
