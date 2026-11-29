package service

// Lane BE-TRACK: series focus + báo cáo phụ huynh, heatmap tua lại — Postgres THẬT, "bây giờ" = parentChildNow.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// endedSession ghi thẳng một phiên đã chốt bắt đầu lúc `startAt` (giờ VN) với điểm/nhãn/active cho trước.
func (w *learningWorld) endedSession(lesson model.Lesson, startAt time.Time, score int, label string, activeSec int) {
	w.t.Helper()
	end := startAt.Add(time.Duration(activeSec) * time.Second)
	s := model.LearningSession{UserID: w.child.ID, LessonID: lesson.ID, ClientStartedAt: startAt, CreatedAt: startAt,
		EndedAt: &end, FocusScore: &score, Label: &label, ActiveSeconds: activeSec}
	w.must(w.db.Create(&s).Error)
}

func TestLearningParent_FocusSeriesAndPermissions(t *testing.T) {
	w := newLearningWorld(t)
	w.ls.now = func() time.Time { return parentChildNow }
	ctx := context.Background()
	_, l1, _ := w.courseLessons(w.teacher, "published", false, true)

	_, err := w.ls.ChildFocusSeries(ctx, w.parent.ID, w.child.ID, "week")
	wantKnown(t, err, 403, "ERR_CHILD_NOT_LINKED")
	w.link(true, true)
	_, err = w.ls.ChildFocusSeries(ctx, w.parent.ID, w.child.ID, "year")
	wantKnown(t, err, 400, "ERR_INVALID_PERIOD")

	// Tuần = [19/11, 26/11). 20/11: hai phiên 80 và 60 (TB 70), 40 + 20 phút. 24/11: một phiên 90.
	w.endedSession(l1, ictAt(11, 20, 9), 80, model.LearningLabelEffective, 2400)
	w.endedSession(l1, ictAt(11, 20, 15), 60, model.LearningLabelEffective, 1200)
	w.endedSession(l1, ictAt(11, 24, 9), 90, model.LearningLabelEffective, 600)
	w.endedSession(l1, ictAt(11, 10, 9), 10, model.LearningLabelDistracted, 600) // ngoài kỳ
	// Phiên bỏ dở (không end, không sự kiện từ 23/11 8:00): series chốt hộ, active = 0 vì không có sự kiện nào.
	stale := model.LearningSession{UserID: w.child.ID, LessonID: l1.ID, ClientStartedAt: ictAt(11, 23, 8), CreatedAt: ictAt(11, 23, 8)}
	w.must(w.db.Create(&stale).Error)

	got, err := w.ls.ChildFocusSeries(ctx, w.parent.ID, w.child.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Period != "week" || len(got.Series) != 7 || got.Series[0].BucketStart != "2026-11-19" {
		t.Fatalf("khung series: %+v", got)
	}
	day20, day24 := got.Series[1], got.Series[5]
	if day20.FocusScore == nil || *day20.FocusScore != 70 || day20.StudyMinutes != 60 {
		t.Errorf("20/11: %+v", day20)
	}
	if day24.FocusScore == nil || *day24.FocusScore != 90 || day24.StudyMinutes != 10 {
		t.Errorf("24/11: %+v", day24)
	}
	if got.Series[0].FocusScore != nil || got.Series[0].StudyMinutes != 0 {
		t.Errorf("ngày không học phải focus null, 0 phút: %+v", got.Series[0])
	}
	var reloaded model.LearningSession
	w.must(w.db.First(&reloaded, "id = ?", stale.ID).Error)
	if reloaded.EndedAt == nil || !reloaded.EndedAt.Equal(ictAt(11, 23, 8)) {
		t.Errorf("phiên bỏ dở phải được chốt với ended_at = lần hoạt động cuối: %+v", reloaded.EndedAt)
	}

	// Tắt quyền xem tiến độ -> 403 ERR_CHILD_PERMISSION_DENIED.
	w.must(w.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ?", w.parent.ID).Update("can_view_progress", false).Error)
	_, err = w.ls.ChildFocusSeries(ctx, w.parent.ID, w.child.ID, "week")
	wantKnown(t, err, 403, "ERR_CHILD_PERMISSION_DENIED")
	_, err = w.ls.ChildAIReport(ctx, w.parent.ID, w.child.ID, "week")
	wantKnown(t, err, 403, "ERR_CHILD_PERMISSION_DENIED")
}

func TestLearningParent_AIReportRiskFromRealData(t *testing.T) {
	w := newLearningWorld(t)
	w.ls.now = func() time.Time { return parentChildNow }
	ctx := context.Background()
	w.link(true, true)
	_, l1, _ := w.courseLessons(w.teacher, "published", false, true)

	// Kỳ trước focus 85, kỳ này 60 (giảm 25); lần học cuối 21/11 -> 25/11 là 4 ngày không học; 1 bài quá hạn mới.
	w.endedSession(l1, ictAt(11, 14, 9), 85, model.LearningLabelEffective, 1800)
	w.endedSession(l1, ictAt(11, 21, 9), 60, model.LearningLabelDistracted, 1800)
	c := w.class("Lớp", "active", nil)
	due := ictAt(11, 22, 23)
	w.assignment(c, "Quá hạn", &due, true)
	// Fixture không tạo lesson_progress/bài nộp/lượt quiz nên lần học cuối chính là phiên 21/11.

	r, err := w.ls.ChildAIReport(ctx, w.parent.ID, w.child.ID, "week")
	if err != nil {
		t.Fatal(err)
	}
	if r.RiskLevel != RiskHigh || r.Source != "rule_based" || r.GeneratedAt.IsZero() {
		t.Fatalf("muốn high/rule_based: %+v", r)
	}
	if r.Focus.Value == nil || *r.Focus.Value != 60 || r.Attitude.Value == nil || *r.Attitude.Value != 0 {
		t.Errorf("focus/attitude: %+v %+v", r.Focus, r.Attitude)
	}
	if r.ProgressVsGoal.Value == nil || *r.ProgressVsGoal.Value != 14.3 { // 30 phút / 210 phút
		t.Errorf("progress_vs_goal: %+v", r.ProgressVsGoal)
	}
	for _, want := range []string{"không học 4 ngày", "điểm tập trung giảm", "bài quá hạn tăng"} {
		if !strings.Contains(r.Summary, want) {
			t.Errorf("summary thiếu %q: %s", want, r.Summary)
		}
	}
}

func TestLearningTeacher_RewindHeatmap(t *testing.T) {
	w := newLearningWorld(t)
	ctx := context.Background()
	course, l1, _ := w.courseLessons(w.teacher, "published", false, true)
	id := w.start(l1)
	pos := 95.0
	events := []model.LearningSessionEvent{
		{SessionID: id, EventType: model.LearningEventSeek, AtMs: 1000, FromSeconds: f64(40), ToSeconds: f64(20)},
		{SessionID: id, EventType: model.LearningEventSeek, AtMs: 2000, FromSeconds: f64(35), ToSeconds: f64(25)},
		{SessionID: id, EventType: model.LearningEventSeek, AtMs: 3000, FromSeconds: f64(10), ToSeconds: f64(60)}, // tua tới
		{SessionID: id, EventType: model.LearningEventPause, AtMs: 4000, PositionSeconds: &pos},
	}
	w.must(w.db.Create(&events).Error)

	got, err := w.ls.LessonRewindHeatmap(ctx, course.ID, l1.ID, w.teacher.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	// Bài không có video đo được độ dài -> dùng vị trí xa nhất 95s, ô 10s -> 10 ô.
	if got.DurationSeconds != 95 || len(got.Buckets) != 10 || got.Buckets[9].ToSeconds != 95 {
		t.Fatalf("khung heatmap: %+v", got)
	}
	// Tua lùi [20,40] phủ ô 2 và 3; [25,35] cũng phủ ô 2 và 3; lần tua tới 10->60 không tính.
	want := []int{0, 0, 2, 2, 0, 0, 0, 0, 0, 0}
	for i, b := range got.Buckets {
		if b.RewindCount != want[i] {
			t.Errorf("ô %d [%d,%d): %d lần, muốn %d", i, b.FromSeconds, b.ToSeconds, b.RewindCount, want[i])
		}
	}

	// Giảng viên khác: khoá published thấy được nhưng không phải chủ -> 403; khoá nháp của người khác -> 404.
	_, err = w.ls.LessonRewindHeatmap(ctx, course.ID, l1.ID, w.other.ID, false)
	wantKnown(t, err, 403, "ERR_NOT_COURSE_OWNER")
	if _, err := w.ls.LessonRewindHeatmap(ctx, course.ID, l1.ID, w.other.ID, true); err != nil {
		t.Fatalf("admin phải xem được: %v", err)
	}
	draft, draftLesson, _ := w.courseLessons(w.teacher, "draft", false, false)
	_, err = w.ls.LessonRewindHeatmap(ctx, draft.ID, draftLesson.ID, w.other.ID, false)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	// Bài không thuộc khoá -> 404.
	_, err = w.ls.LessonRewindHeatmap(ctx, course.ID, draftLesson.ID, w.teacher.ID, false)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
	_, err = w.ls.LessonRewindHeatmap(ctx, uuid.New(), l1.ID, w.teacher.ID, false)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
}
