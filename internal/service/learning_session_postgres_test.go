package service

// Lane BE-TRACK (contract C1): phiên học, sự kiện, chốt idempotent — Postgres THẬT.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type learningWorld struct {
	*parentChildWorld
	ls *LearningSessionService
}

func newLearningWorld(t *testing.T) *learningWorld {
	t.Helper()
	w := &learningWorld{parentChildWorld: newParentChildWorld(t)}
	db := w.db
	enrollment := NewEnrollmentService(repository.NewEnrollmentRepository(db), repository.NewCourseRepository(db),
		repository.NewLessonRepository(db), repository.NewVideoUploadRepository(db))
	w.ls = NewLearningSessionService(repository.NewLearningSessionRepository(db), repository.NewLessonRepository(db),
		repository.NewEnrollmentRepository(db), repository.NewCourseRepository(db), enrollment, w.svc)
	return w
}

// courseLessons tạo khoá `status` của teacher với 2 bài (bài 2 là preview khi preview=true); enrol ghi danh con.
func (w *learningWorld) courseLessons(teacher model.User, status string, sequential, enrol bool) (model.Course, model.Lesson, model.Lesson) {
	w.t.Helper()
	s := uuid.NewString()[:8]
	c := model.Course{InstructorID: teacher.ID, Title: "BE-TRACK " + s, Slug: "be-track-" + s, Price: decimal.Zero, Status: status, Sequential: sequential}
	w.must(w.db.Create(&c).Error)
	w.must(w.db.Model(&c).Update("sequential", sequential).Error)
	sec := model.Section{CourseID: c.ID, Title: "C1", DisplayOrder: 1}
	w.must(w.db.Create(&sec).Error)
	l1 := model.Lesson{SectionID: sec.ID, Title: "B1", DisplayOrder: 1}
	w.must(w.db.Create(&l1).Error)
	l2 := model.Lesson{SectionID: sec.ID, Title: "B2", DisplayOrder: 2, IsPreview: true}
	w.must(w.db.Create(&l2).Error)
	if enrol {
		w.must(w.db.Create(&model.Enrollment{UserID: w.child.ID, CourseID: c.ID}).Error)
	}
	return c, l1, l2
}

func (w *learningWorld) start(lesson model.Lesson) uuid.UUID {
	w.t.Helper()
	out, err := w.ls.Create(context.Background(), w.child.ID, false, dto.CreateLearningSessionDTO{LessonID: lesson.ID.String(), ClientStartedAt: time.Now()})
	if err != nil {
		w.t.Fatalf("tạo phiên: %v", err)
	}
	return out.SessionID
}

func at(sec int64) *int64 { ms := sec * 1000; return &ms }

func TestLearningSession_CreateAppliesLessonRules(t *testing.T) {
	w := newLearningWorld(t)
	ctx := context.Background()
	_, l1, _ := w.courseLessons(w.teacher, "published", false, true)
	if _, err := w.ls.Create(ctx, w.child.ID, false, dto.CreateLearningSessionDTO{LessonID: l1.ID.String(), ClientStartedAt: time.Now()}); err != nil {
		t.Fatalf("học viên đã ghi danh phải tạo được phiên: %v", err)
	}
	_, err := w.ls.Create(ctx, w.child.ID, false, dto.CreateLearningSessionDTO{LessonID: uuid.NewString(), ClientStartedAt: time.Now()})
	wantKnown(t, err, 404, "ERR_NOT_FOUND")

	// Chưa ghi danh: bài thường bị khoá (403 LESSON_LOCKED), bài preview vẫn học được.
	_, other1, otherPreview := w.courseLessons(w.teacher, "published", false, false)
	_, err = w.ls.Create(ctx, w.child.ID, false, dto.CreateLearningSessionDTO{LessonID: other1.ID.String(), ClientStartedAt: time.Now()})
	wantKnown(t, err, 403, "LESSON_LOCKED")
	if _, err := w.ls.Create(ctx, w.child.ID, false, dto.CreateLearningSessionDTO{LessonID: otherPreview.ID.String(), ClientStartedAt: time.Now()}); err != nil {
		t.Fatalf("bài preview phải tạo được phiên: %v", err)
	}
	// Khoá nháp của người khác: không thấy -> 404, kể cả bài preview.
	_, _, draftPreview := w.courseLessons(w.teacher, "draft", false, false)
	_, err = w.ls.Create(ctx, w.child.ID, false, dto.CreateLearningSessionDTO{LessonID: draftPreview.ID.String(), ClientStartedAt: time.Now()})
	wantKnown(t, err, 404, "ERR_NOT_FOUND")
}

func TestLearningSession_EventsOwnershipLimitsAndIdempotentEnd(t *testing.T) {
	w := newLearningWorld(t)
	ctx := context.Background()
	_, l1, _ := w.courseLessons(w.teacher, "published", false, true)
	id := w.start(l1)

	// Phiên của người khác -> 404 cho cả events lẫn end.
	wantKnown(t, w.ls.AddEvents(ctx, id, w.other.ID, dto.LearningEventsDTO{}), 404, "ERR_NOT_FOUND")
	_, err := w.ls.End(ctx, id, w.other.ID)
	wantKnown(t, err, 404, "ERR_NOT_FOUND")

	tooMany := dto.LearningEventsDTO{Events: make([]dto.LearningEventDTO, 201)}
	wantKnown(t, w.ls.AddEvents(ctx, id, w.child.ID, tooMany), 400, "TOO_MANY_EVENTS")
	bad := dto.LearningEventsDTO{Events: []dto.LearningEventDTO{{Type: "scroll", AtMs: at(1)}}}
	wantKnown(t, w.ls.AddEvents(ctx, id, w.child.ID, bad), 400, "ERR_INVALID_EVENT")

	ok := dto.LearningEventsDTO{Events: []dto.LearningEventDTO{
		{Type: model.LearningEventPlay, AtMs: at(0)}, {Type: model.LearningEventTabHidden, AtMs: at(300)},
		{Type: model.LearningEventTabVisible, AtMs: at(360)},
	}}
	if err := w.ls.AddEvents(ctx, id, w.child.ID, ok); err != nil {
		t.Fatalf("ghi sự kiện: %v", err)
	}
	// Phiên dài 20 phút theo giờ server: A = 1140/1200, 1 lần chuyển tab / 20 phút -> round(100 × (0.57 + 0.2292 + 0.15)) = 95.
	w.must(w.db.Exec("UPDATE learning_sessions SET created_at = ? WHERE id = ?", time.Now().Add(-20*time.Minute), id).Error)
	first, err := w.ls.End(ctx, id, w.child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if first.FocusScore == nil || *first.FocusScore != 95 || *first.Label != model.LearningLabelEffective || first.Source != "rule_based" {
		t.Fatalf("kết quả: %+v", first)
	}
	if first.ActiveSeconds < 1140 || first.ActiveSeconds > 1141 {
		t.Errorf("active_seconds = %d, muốn ~1140", first.ActiveSeconds)
	}

	// end lần 2 (không có lô mới) trả ĐÚNG kết quả cũ.
	second, err := w.ls.End(ctx, id, w.child.ID)
	if err != nil || *second.FocusScore != *first.FocusScore || second.ActiveSeconds != first.ActiveSeconds || *second.Label != *first.Label {
		t.Fatalf("end lần 2 phải giống lần 1: %+v vs %+v (%v)", second, first, err)
	}

	// Lô beacon tới SAU end nhưng trong ân hạn 60 s: nhận (không 409), lần end kế tiếp tính lại với cùng ended_at.
	// Thêm 10 phút ẩn tab: active = 1140 − 600 = 540 -> A = 0.45; 2 lần chuyển / 20 phút -> D = 1 − 1/6;
	// round(100 × (0.27 + 0.2083 + 0.15)) = 63.
	late := dto.LearningEventsDTO{Events: []dto.LearningEventDTO{
		{Type: model.LearningEventTabHidden, AtMs: at(600)}, {Type: model.LearningEventTabVisible, AtMs: at(1200)},
	}}
	if err := w.ls.AddEvents(ctx, id, w.child.ID, late); err != nil {
		t.Fatalf("lô trong ân hạn phải được nhận: %v", err)
	}
	third, err := w.ls.End(ctx, id, w.child.ID)
	if err != nil || *third.FocusScore != 63 || third.ActiveSeconds < 540 || third.ActiveSeconds > 541 {
		t.Fatalf("tính lại sau lô muộn: %+v (%v)", third, err)
	}

	// Ngoài ân hạn -> 409 SESSION_ENDED; kết quả giữ nguyên.
	w.must(w.db.Exec("UPDATE learning_sessions SET ended_at = ? WHERE id = ?", time.Now().Add(-2*time.Minute), id).Error)
	wantKnown(t, w.ls.AddEvents(ctx, id, w.child.ID, ok), 409, "SESSION_ENDED")
	fourth, err := w.ls.End(ctx, id, w.child.ID)
	if err != nil || *fourth.FocusScore != 63 || fourth.ActiveSeconds != third.ActiveSeconds {
		t.Fatalf("end sau 409 phải giữ kết quả: %+v (%v)", fourth, err)
	}
}
func TestLearningSession_ShortSessionIsNullAndEventCap(t *testing.T) {
	w := newLearningWorld(t)
	ctx := context.Background()
	_, l1, _ := w.courseLessons(w.teacher, "published", false, true)
	id := w.start(l1)
	res, err := w.ls.End(ctx, id, w.child.ID)
	if err != nil || res.FocusScore != nil || res.Label != nil || len(res.Suggestions) != 0 {
		t.Fatalf("phiên < 60s phải null: %+v %v", res, err)
	}

	id2 := w.start(l1)
	w.must(w.db.Exec("UPDATE learning_sessions SET event_count = ? WHERE id = ?", LearningSessionMaxEvents, id2).Error)
	one := dto.LearningEventsDTO{Events: []dto.LearningEventDTO{{Type: model.LearningEventPlay, AtMs: at(1)}}}
	wantKnown(t, w.ls.AddEvents(ctx, id2, w.child.ID, one), 409, "SESSION_EVENT_LIMIT")
}
