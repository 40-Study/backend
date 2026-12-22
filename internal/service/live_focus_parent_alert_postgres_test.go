package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/socket"
)

// Cảnh báo phụ huynh giữa buổi live (khối 15 phút) trên Postgres THẬT: gom bin, quyền xem tiến độ, tắt chia sẻ, chống
// gửi trùng và giới hạn 3 lần mỗi buổi.

type liveFocusWorld struct {
	*liveRoomFixture
	svc     *LiveFocusParentAlertService
	live    model.LivestreamSession
	started time.Time
}

func newLiveFocusWorld(t *testing.T) *liveFocusWorld {
	f := newLiveRoomFixture(t)
	notifications := NewNotificationService(repository.NewNotificationRepository(f.db), socket.NewNotifier(socket.NewHub()))
	notifier := NewParentActivityNotifier(repository.NewParentStudentRepository(f.db), repository.NewUserRepository(f.db), notifications)
	w := &liveFocusWorld{liveRoomFixture: f, svc: NewLiveFocusParentAlertService(f.db, notifier)}
	w.started = time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	w.live = w.liveSession()
	return w
}

func (w *liveFocusWorld) liveSession() model.LivestreamSession {
	s := w.session(model.LivestreamStatusLive, -time.Hour, 100, false)
	if err := w.db.Model(&model.LivestreamSession{}).Where("id = ?", s.ID).Update("started_at", w.started).Error; err != nil {
		w.t.Fatal(err)
	}
	return s
}

func (w *liveFocusWorld) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *liveFocusWorld) joinAsStudent(sessionID, user uuid.UUID) {
	w.t.Helper()
	mustCreate(w.t, w.db, &model.Participant{SessionID: sessionID, UserID: user, Role: model.ParticipantRoleStudent})
}

func (w *liveFocusWorld) parentOf(child uuid.UUID, canViewProgress bool) uuid.UUID {
	w.t.Helper()
	parent := w.user("Phụ huynh")
	rel := model.ParentStudentRelation{ParentUserID: parent, StudentUserID: child, Status: model.ParentStudentStatusActive}
	mustCreate(w.t, w.db, &rel)
	// can_view_progress có default:true nên false phải ghi bằng Update (GORM bỏ giá trị zero khi Create).
	w.must(w.db.Model(&rel).Update("can_view_progress", canViewProgress).Error)
	return parent
}

// bins ghi n bin 30 giây liên tiếp của khối `block` (khối 1 = 0–15 phút) với điểm và trạng thái cho trước.
func (w *liveFocusWorld) bins(sessionID, user uuid.UUID, block, n int, score float64, state string, shared bool) {
	w.t.Helper()
	for i := 0; i < n; i++ {
		onTab := 30.0
		if state == model.AttentionStateDistracted {
			onTab = 0
		}
		mustCreate(w.t, w.db, &model.SessionAttentionBin{UserID: user, ScopeType: model.StudyScopeLive, ScopeID: sessionID,
			BinStartSec: (block-1)*900 + i*30, OnTabSeconds: onTab, FocusScore: score, State: state, CameraMode: "off",
			CalibrationQuality: "none", SharingOff: !shared})
	}
}

// sweepAt chạy job như thể đang ở phút thứ `minute` của buổi.
func (w *liveFocusWorld) sweepAt(minute float64) int {
	w.t.Helper()
	w.svc.now = func() time.Time { return w.started.Add(time.Duration(minute * float64(time.Minute))) }
	n, err := w.svc.Sweep(context.Background())
	if err != nil {
		w.t.Fatalf("sweep: %v", err)
	}
	return n
}

func (w *liveFocusWorld) notices(user uuid.UUID) []parentNotice {
	w.t.Helper()
	var rows []parentNotice
	if err := w.db.Table("notifications").Select("notification_type, data").Where("user_id = ?", user).Order("created_at").Scan(&rows).Error; err != nil {
		w.t.Fatal(err)
	}
	return rows
}

func TestLiveFocusParentAlert_LowBlockNotifiesParentOnce_Postgres(t *testing.T) {
	w := newLiveFocusWorld(t)
	good, optedOut, late, guest := w.user("Học viên tốt"), w.user("Học viên tắt chia sẻ"), w.user("Học viên vào muộn"), w.user("Khách")
	for _, u := range []uuid.UUID{w.student, good, optedOut, late} {
		w.joinAsStudent(w.live.ID, u)
	}
	mustCreate(t, w.db, &model.Participant{SessionID: w.live.ID, UserID: guest, Role: model.ParticipantRoleViewer})
	parent := w.parentOf(w.student, true)
	noProgress := w.parentOf(w.student, false)
	goodParent, optedParent, lateParent, guestParent := w.parentOf(good, true), w.parentOf(optedOut, true), w.parentOf(late, true), w.parentOf(guest, true)

	// Khối 1: học viên chính rời tab 18/30 bin (điểm TB 40), các trường hợp khác không được báo.
	w.bins(w.live.ID, w.student, 1, 12, 100, model.AttentionStateFocused, true)
	for i := 0; i < 18; i++ {
		mustCreate(t, w.db, &model.SessionAttentionBin{UserID: w.student, ScopeType: model.StudyScopeLive, ScopeID: w.live.ID,
			BinStartSec: 360 + i*30, OnTabSeconds: 0, FocusScore: 0, State: model.AttentionStateDistracted, CameraMode: "off",
			CalibrationQuality: "none"})
	}
	w.bins(w.live.ID, good, 1, 30, 90, model.AttentionStateFocused, true)
	w.bins(w.live.ID, optedOut, 1, 29, 10, model.AttentionStateDistracted, true)
	// Bin cuối (870s) gửi khi đã tắt chia sẻ: bỏ cả khối.
	mustCreate(t, w.db, &model.SessionAttentionBin{UserID: optedOut, ScopeType: model.StudyScopeLive, ScopeID: w.live.ID, BinStartSec: 870,
		FocusScore: 10, State: model.AttentionStateDistracted, CameraMode: "off", CalibrationQuality: "none", SharingOff: true})
	w.bins(w.live.ID, late, 1, 19, 10, model.AttentionStateDistracted, true)  // dưới 10 phút dữ liệu
	w.bins(w.live.ID, guest, 1, 30, 10, model.AttentionStateDistracted, true) // không phải học viên của phòng

	if n := w.sweepAt(15.5); n != 0 {
		t.Fatalf("chưa qua mốc + 1 phút không được chấm, gửi %d", n)
	}
	if n := w.sweepAt(16); n != 1 {
		t.Fatalf("phút 16 phải báo đúng 1 học viên, gửi %d", n)
	}
	got := w.notices(parent)
	if len(got) != 1 || got[0].NotificationType != model.NotificationTypeChildDistracted {
		t.Fatalf("phụ huynh phải nhận 1 child_distracted, nhận %+v", got)
	}
	var data map[string]interface{}
	if err := json.Unmarshal(got[0].Data, &data); err != nil {
		t.Fatal(err)
	}
	if data["child_id"] != w.student.String() || data["session_id"] != w.live.ID.String() || data["source_type"] != "live" ||
		data["focus_score"] != float64(40) || data["away_minutes"] != float64(9) || data["focus_label"] != "distracted" {
		t.Errorf("payload: %v", data)
	}
	for name, p := range map[string]uuid.UUID{"không có quyền xem tiến độ": noProgress, "con học tốt": goodParent, "con tắt chia sẻ": optedParent,
		"con thiếu dữ liệu": lateParent, "con không phải học viên": guestParent} {
		if n := w.notices(p); len(n) != 0 {
			t.Errorf("phụ huynh %s không được nhận, nhận %+v", name, n)
		}
	}

	// Job chạy lại các phút sau (hoặc trên instance khác) không gửi lại khối 1.
	if n := w.sweepAt(17) + w.sweepAt(19.9); n != 0 {
		t.Fatalf("khối 1 đã báo, không được gửi lại: %d", n)
	}
	var notice model.LiveFocusParentNotice
	if err := w.db.Where("livestream_session_id = ? AND student_id = ?", w.live.ID, w.student).First(&notice).Error; err != nil {
		t.Fatal(err)
	}
	if notice.BlockIndex != 1 || notice.ParentCount != 1 || notice.FocusScore != 40 {
		t.Errorf("dấu đã báo: %+v", notice)
	}
}

func TestLiveFocusParentAlert_AtMostThreePerSessionAndOnlyLive_Postgres(t *testing.T) {
	w := newLiveFocusWorld(t)
	w.joinAsStudent(w.live.ID, w.student)
	parent := w.parentOf(w.student, true)
	for block := 1; block <= 4; block++ {
		w.bins(w.live.ID, w.student, block, 30, 20, model.AttentionStateDistracted, true)
	}
	for block := 1; block <= 4; block++ {
		w.sweepAt(float64(block*15) + 1)
	}
	if n := len(w.notices(parent)); n != 3 {
		t.Fatalf("tối đa 3 thông báo mỗi buổi, nhận %d", n)
	}

	// Buổi đã kết thúc: không chấm nữa dù có dữ liệu.
	ended := w.liveSession()
	w.joinAsStudent(ended.ID, w.student)
	w.bins(ended.ID, w.student, 1, 30, 20, model.AttentionStateDistracted, true)
	w.must(w.db.Model(&model.LivestreamSession{}).Where("id = ?", ended.ID).Update("status", model.LivestreamStatusEnded).Error)
	before := len(w.notices(parent))
	w.sweepAt(16)
	if n := len(w.notices(parent)); n != before {
		t.Fatalf("buổi đã kết thúc không được báo: %d -> %d", before, n)
	}
}
