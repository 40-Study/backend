package service

// Lane BE-TRACK: thống kê theo câu hỏi + thông báo phụ huynh child_absent/child_late/child_achievement — Postgres THẬT.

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

func boolp(v bool) *bool { return &v }

func TestQuizQuestionStats_RatesAndAccess(t *testing.T) {
	w := newLearningWorld(t)
	ctx := context.Background()
	db := w.db
	course, _, _ := w.courseLessons(w.teacher, "published", false, true)
	quiz := model.Quiz{Title: "Quiz BE-TRACK", CourseID: &course.ID, CreatedBy: &w.teacher.ID}
	w.must(db.Create(&quiz).Error)
	q1 := model.Question{QuizID: quiz.ID, QuestionText: "Câu 1", QuestionType: "single_choice", DisplayOrder: 1}
	q2 := model.Question{QuizID: quiz.ID, QuestionText: "Câu 2", QuestionType: "essay", DisplayOrder: 2}
	w.must(db.Create(&q1).Error)
	w.must(db.Create(&q2).Error)

	base := time.Now().Add(-time.Hour)
	attempt := func(user model.User, startOffset time.Duration, completed bool, answers map[uuid.UUID]*bool) {
		a := model.QuizAttempt{UserID: user.ID, QuizID: quiz.ID, Mode: "official", StartedAt: base.Add(startOffset)}
		if completed {
			done := a.StartedAt.Add(time.Minute)
			a.CompletedAt = &done
		}
		w.must(db.Create(&a).Error)
		for qid, correct := range answers {
			w.must(db.Create(&model.QuizAttemptAnswer{AttemptID: a.ID, QuestionID: qid, IsCorrect: correct}).Error)
		}
	}
	// Con: lượt 1 sai câu 1, đúng câu 2; lượt 2 đúng cả hai. Bạn khác: lượt 1 sai câu 1, câu 2 tự luận chưa chấm (NULL);
	// lượt đang làm dở (chưa nộp) bị loại.
	attempt(w.child, 0, true, map[uuid.UUID]*bool{q1.ID: boolp(false), q2.ID: boolp(true)})
	attempt(w.child, 10*time.Minute, true, map[uuid.UUID]*bool{q1.ID: boolp(true), q2.ID: boolp(true)})
	attempt(w.other, 5*time.Minute, true, map[uuid.UUID]*bool{q1.ID: boolp(false), q2.ID: nil})
	attempt(w.other, 20*time.Minute, false, map[uuid.UUID]*bool{q1.ID: boolp(true)})

	quizSvc := NewQuizService(repository.NewQuizRepository(db), nil, repository.NewCourseRepository(db), repository.NewSectionRepository(db),
		repository.NewLessonRepository(db), repository.NewLivestreamRepository(db), repository.NewEnrollmentRepository(db))
	svc := NewQuizQuestionStatsService(quizSvc, repository.NewQuizQuestionStatsRepository(db))

	got, err := svc.GetQuestionStats(ctx, quiz.ID, w.teacher.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 2 || got.Items[0].QuestionID != q1.ID || got.Items[0].Content != "Câu 1" {
		t.Fatalf("items: %+v", got.Items)
	}
	s1, s2 := got.Items[0], got.Items[1]
	// Câu 1: 3 câu trả lời đã nộp, 2 sai -> 0.6667; lần đầu của 2 người đều sai -> 0.
	if s1.Attempts != 3 || s1.WrongRate != 0.6667 || s1.FirstTryCorrectRate != 0 || s1.AvgThinkSeconds != nil {
		t.Errorf("câu 1: %+v", s1)
	}
	// Câu 2: 3 câu trả lời, 2 đã chấm và đều đúng -> 0; lần đầu: chỉ con được chấm, đúng -> 1.
	if s2.Attempts != 3 || s2.WrongRate != 0 || s2.FirstTryCorrectRate != 1 {
		t.Errorf("câu 2: %+v", s2)
	}

	// Học viên không phải chủ quiz -> ErrQuizResultsNotFound (handler 404) giống GET /quizzes/:id/statistics; admin xem được.
	if _, err := svc.GetQuestionStats(ctx, quiz.ID, w.child.ID, false); err != ErrQuizResultsNotFound {
		t.Fatalf("học viên phải nhận ErrQuizResultsNotFound, nhận %v", err)
	}
	if _, err := svc.GetQuestionStats(ctx, quiz.ID, w.other.ID, true); err != nil {
		t.Fatalf("admin: %v", err)
	}
}

type parentNotice struct {
	NotificationType string
	Data             []byte
}

func (w *learningWorld) noticesOf(userID uuid.UUID) []parentNotice {
	w.t.Helper()
	var rows []parentNotice
	w.must(w.db.Table("notifications").Select("notification_type, data").Where("user_id = ?", userID).Order("created_at").Scan(&rows).Error)
	return rows
}

func TestParentNotices_AbsentLateAchievement(t *testing.T) {
	w := newLearningWorld(t)
	ctx := context.Background()
	db := w.db
	w.link(true, true)
	// Phụ huynh thứ hai bị con tắt quyền xem chuyên cần: không nhận vắng/muộn, vẫn nhận huy hiệu.
	p2 := w.user("p2", "PARENT")
	rel2 := model.ParentStudentRelation{ParentUserID: p2.ID, StudentUserID: w.child.ID, Status: model.ParentStudentStatusActive, CanViewProgress: true}
	w.must(db.Create(&rel2).Error)
	w.must(db.Model(&rel2).Update("can_view_attendance", false).Error)

	notifier := NewParentActivityNotifier(repository.NewParentStudentRepository(db), repository.NewUserRepository(db),
		NewNotificationService(repository.NewNotificationRepository(db), socket.NewNotifier(socket.NewHub()))).
		WithAttendanceNoticeStore(repository.NewNotificationRepository(db))
	schedule := NewScheduleService(repository.NewScheduleRepository(db), repository.NewClassRepository(db), repository.NewCourseRepository(db), nil, nil).
		WithParentNotifier(notifier)

	c := w.class("Lớp điểm danh", "active", nil)
	w.must(db.Create(&model.StudentClass{StudentID: w.other.ID, ClassID: c.ID, Status: "active"}).Error)
	yesterday := time.Now().In(sessionDayZone).AddDate(0, 0, -1)
	sess := w.session(c, 1, time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 0, 0, 0, 0, sessionDayZone), "")

	att, err := schedule.MarkAttendance(ctx, sess.ID, dto.MarkAttendanceDTO{StudentID: w.child.ID.String(), Status: "absent"}, w.teacher.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := schedule.MarkAttendance(ctx, sess.ID, dto.MarkAttendanceDTO{StudentID: w.other.ID.String(), Status: "present"}, w.teacher.ID, false); err != nil {
		t.Fatal(err)
	}
	got := w.noticesOf(w.parent.ID)
	if len(got) != 1 || got[0].NotificationType != model.NotificationTypeChildAbsent {
		t.Fatalf("phụ huynh phải nhận đúng 1 child_absent, nhận %+v", got)
	}
	var data map[string]interface{}
	w.must(json.Unmarshal(got[0].Data, &data))
	if data["child_id"] != w.child.ID.String() || data["session_id"] != sess.ID.String() || data["child_name"] == "" {
		t.Errorf("payload child_absent: %v", data)
	}
	if n := w.noticesOf(p2.ID); len(n) != 0 {
		t.Errorf("phụ huynh tắt quyền chuyên cần không được nhận: %+v", n)
	}

	// Sửa ghi chú (vẫn absent) không bắn lại; đổi sang late 15 phút -> child_late kèm late_minutes.
	note := "đã báo"
	attID := att.ID
	if _, err := schedule.UpdateAttendance(ctx, sess.ID, attID, dto.UpdateSessionAttendanceDTO{Note: &note}, w.teacher.ID, false); err != nil {
		t.Fatal(err)
	}
	late, minutes := "late", 15
	if _, err := schedule.UpdateAttendance(ctx, sess.ID, attID, dto.UpdateSessionAttendanceDTO{Status: &late, LateMinutes: &minutes}, w.teacher.ID, false); err != nil {
		t.Fatal(err)
	}
	// Đổi vắng -> muộn: child_absent cũ bị gỡ, chỉ còn child_late của buổi này.
	got = w.noticesOf(w.parent.ID)
	if len(got) != 1 || got[0].NotificationType != model.NotificationTypeChildLate {
		t.Fatalf("muốn chỉ còn 1 child_late (child_absent cũ đã gỡ), nhận %+v", got)
	}
	w.must(json.Unmarshal(got[0].Data, &data))
	if data["late_minutes"] != float64(15) {
		t.Errorf("late_minutes: %v", data)
	}

	// Discord bug-report: sửa muộn -> có mặt thì phụ huynh không còn thông báo "Con đi học muộn" của buổi đó.
	present := "present"
	if _, err := schedule.UpdateAttendance(ctx, sess.ID, attID, dto.UpdateSessionAttendanceDTO{Status: &present}, w.teacher.ID, false); err != nil {
		t.Fatal(err)
	}
	if got = w.noticesOf(w.parent.ID); len(got) != 0 {
		t.Fatalf("sửa thành có mặt: phụ huynh vẫn còn %+v", got)
	}

	// Huy hiệu: cả hai phụ huynh (đều có quyền xem tiến độ) nhận child_achievement.
	ach := model.Achievement{Name: "Chăm chỉ", Slug: "be-track-" + uuid.NewString()[:8], Category: "learning"}
	w.must(db.Create(&ach).Error)
	achievements := NewAchievementService(repository.NewAchievementRepository(db)).WithParentNotifier(notifier)
	if _, err := achievements.UnlockAchievement(ctx, w.child.ID, ach.ID); err != nil {
		t.Fatal(err)
	}
	for _, p := range []uuid.UUID{w.parent.ID, p2.ID} {
		n := w.noticesOf(p)
		last := n[len(n)-1]
		w.must(json.Unmarshal(last.Data, &data))
		if last.NotificationType != model.NotificationTypeChildAchievement || data["achievement_name"] != "Chăm chỉ" || data["achievement_id"] != ach.ID.String() {
			t.Errorf("phụ huynh %s: %+v / %v", p, last.NotificationType, data)
		}
	}
}

// Mốc chuỗi ngày học: StreakService (lane BE-LIVE-GAME) báo phụ huynh SAU khi ghi chuỗi; chỉ đúng mốc (3 ngày) mới gửi.
func TestParentNotices_StreakMilestone(t *testing.T) {
	w := newLearningWorld(t)
	ctx := context.Background()
	w.link(true, true)
	notifier := NewParentActivityNotifier(repository.NewParentStudentRepository(w.db), repository.NewUserRepository(w.db),
		NewNotificationService(repository.NewNotificationRepository(w.db), socket.NewNotifier(socket.NewHub())))
	streaks := NewStreakService(w.db, 50).WithMilestoneNotifier(notifier)
	day1 := time.Date(2026, 11, 20, 9, 0, 0, 0, sessionDayZone)
	for i, at := range []time.Time{day1, day1.Add(2 * time.Hour), day1.AddDate(0, 0, 1)} {
		if err := streaks.RecordActivity(ctx, w.child.ID, at); err != nil {
			t.Fatalf("hoạt động %d: %v", i, err)
		}
	}
	if n := w.noticesOf(w.parent.ID); len(n) != 0 {
		t.Fatalf("chuỗi 2 ngày chưa phải mốc: %+v", n)
	}
	w.must(streaks.RecordActivity(ctx, w.child.ID, day1.AddDate(0, 0, 2)))
	w.must(streaks.RecordActivity(ctx, w.child.ID, day1.AddDate(0, 0, 2).Add(time.Hour))) // cùng ngày: không đổi, không gửi lại
	n := w.noticesOf(w.parent.ID)
	if len(n) != 1 || n[0].NotificationType != model.NotificationTypeChildAchievement {
		t.Fatalf("mốc 3 ngày phải gửi đúng 1 child_achievement, nhận %+v", n)
	}
	var data map[string]interface{}
	w.must(json.Unmarshal(n[0].Data, &data))
	if data["achievement_name"] != "Chuỗi 3 ngày học liên tục" || data["child_id"] != w.child.ID.String() {
		t.Errorf("payload: %v", data)
	}
}
