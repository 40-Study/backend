package service

// AI Studio đọc học liệu và lưu bài học hoàn chỉnh trên Postgres thật: giáo viên khác không đọc được học liệu,
// không lưu được vào bài giảng không thuộc khoá của mình, và lưu đúng bản ghi cho từng loại học liệu.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"study.com/v1/internal/database"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/testutil/pgtest"
)

// Bảng lưu trữ phân tích buổi học (lời giảng, chương, quiz kiểm tra nhanh). Chỉ các cột AI Studio đọc; tạo ở đây
// để test chạy được cả khi bản migrate hiện tại chưa có các bảng này.
const studioSessionAnalyticsDDL = `
CREATE TABLE IF NOT EXISTS session_transcript_chunks (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), created_at timestamptz,
  scope_type varchar(8) NOT NULL, scope_id uuid NOT NULL, seq int NOT NULL, start_sec double precision NOT NULL, end_sec double precision NOT NULL,
  text text NOT NULL, speaker_role varchar(10) NOT NULL DEFAULT '', speaker_name varchar(120) NOT NULL DEFAULT '', speaker_id varchar(64) NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS session_chapter_summaries (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), created_at timestamptz,
  scope_type varchar(8) NOT NULL, scope_id uuid NOT NULL, chapter_index int NOT NULL, start_sec double precision NOT NULL, end_sec double precision NOT NULL,
  title varchar(300) NOT NULL, key_points jsonb NOT NULL DEFAULT '[]', student_qas jsonb NOT NULL DEFAULT '[]', concepts jsonb NOT NULL DEFAULT '[]');
CREATE TABLE IF NOT EXISTS session_quiz_interventions (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), created_at timestamptz,
  user_id uuid NOT NULL, scope_type varchar(8) NOT NULL, scope_id uuid NOT NULL, trigger_sec double precision NOT NULL DEFAULT 0,
  reason varchar(200) NOT NULL DEFAULT '', issued_at timestamptz NOT NULL, deadline timestamptz NOT NULL,
  window_start double precision NOT NULL DEFAULT 0, window_end double precision NOT NULL DEFAULT 0, questions jsonb NOT NULL DEFAULT '[]',
  status varchar(10) NOT NULL DEFAULT 'open', weak_concepts jsonb);`

type studioEnv struct {
	t                     *testing.T
	db                    *gorm.DB
	ws                    *OpenDesignWorkspace
	owner, other, student model.User
	course                model.Course
	lesson                model.Lesson
	class                 model.Class
	session               model.LivestreamSession
}

func newStudioEnv(t *testing.T) *studioEnv {
	t.Helper()
	db := pgtest.ReusableSchema(t, "api-boot-studio-material", func(db *gorm.DB) error {
		if err := database.Migrate(db); err != nil {
			return err
		}
		return db.Exec(studioSessionAnalyticsDDL).Error
	})
	f := &s2Fixture{t: t, db: db}
	e := &studioEnv{t: t, db: db, owner: f.user("owner"), other: f.user("other"), student: f.user("student")}
	s := uuid.NewString()[:8]
	e.course = model.Course{InstructorID: e.owner.ID, Title: "Python cơ bản " + s, Slug: "studio-" + s, Price: decimal.Zero, Status: "draft"}
	e.must(db.Create(&e.course).Error)
	e.lesson = f.lessonOf(e.course)

	lessons, sections, courses := repository.NewLessonRepository(db), repository.NewSectionRepository(db), repository.NewCourseRepository(db)
	quiz := NewQuizService(repository.NewQuizRepository(db), nil, courses, sections, lessons, nil, repository.NewEnrollmentRepository(db))
	content := NewLessonContentService(lessons, sections, courses, repository.NewEnrollmentRepository(db), nil)
	e.ws = NewOpenDesignWorkspace(db, quiz, content).WithLessonSources(NewExerciseService(repository.NewExerciseRepository(db), nil, nil), nil)

	e.class = model.Class{Name: "Lớp Python tối 2-4", CourseID: &e.course.ID, Status: "active"}
	e.must(db.Create(&e.class).Error)
	e.must(db.Create(&model.TeacherClass{TeacherID: e.owner.ID, ClassID: e.class.ID, Role: "primary"}).Error)
	e.must(db.Create(&model.StudentClass{StudentID: e.student.ID, ClassID: e.class.ID, Status: "active"}).Error)
	ended := time.Now().Add(-24 * time.Hour)
	e.session = model.LivestreamSession{Title: "Buổi 3: vòng lặp", HostID: e.owner.ID, ClassID: e.class.ID, RoomName: "studio-" + s,
		Status: model.LivestreamStatusEnded, StartedAt: &ended, EndedAt: &ended}
	e.must(db.Create(&e.session).Error)
	return e
}

func (e *studioEnv) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *studioEnv) count(table, where string, args ...interface{}) int64 {
	e.t.Helper()
	var n int64
	e.must(e.db.Table(table).Where(where, args...).Count(&n).Error)
	return n
}

func (e *studioEnv) artifact(raw string) *TeachingArtifact { return mustTeachingArtifact(e.t, raw) }

func TestStudioLessonBrief_ReadsVideoTranscriptAndExerciseForOwnerOnly(t *testing.T) {
	e := newStudioEnv(t)
	ctx := context.Background()
	article, videoTitle := "<p>Vòng lặp for duyệt dãy.</p>", "Video bài giảng"
	e.must(e.db.Create(&model.LessonContent{LessonID: e.lesson.ID, Type: model.LessonContentTypeArticle, ArticleBody: &article, DisplayOrder: 1}).Error)
	e.must(e.db.Create(&model.LessonContent{LessonID: e.lesson.ID, Type: model.LessonContentTypeVideo, Title: &videoTitle, DisplayOrder: 2}).Error)
	e.must(e.db.Exec(`INSERT INTO session_transcript_chunks (scope_type, scope_id, seq, start_sec, end_sec, text, speaker_role, speaker_name)
		VALUES ('vod', ?, 0, 65, 70, 'Hàm range sinh dãy số', 'teacher', 'Cô Lan')`, e.lesson.ID).Error)
	exercise := model.CourseExercise{Title: "Tổng dãy", Description: "Đọc n số, in tổng.", Language: []string{"python"}, CreatedBy: &e.owner.ID,
		TestCases: []model.ExerciseTestCase{{Input: "1 2", ExpectedOutput: "3"}, {Input: "bí mật 99", ExpectedOutput: "đáp án ẩn", IsHidden: true}}}
	e.must(e.db.Create(&exercise).Error)
	e.must(e.db.Create(&model.LessonContent{LessonID: e.lesson.ID, Type: model.LessonContentTypeExercise, ExerciseID: &exercise.ID, DisplayOrder: 3}).Error)

	brief, err := e.ws.Lesson(ctx, e.owner.ID, e.lesson.ID)
	e.must(err)
	raw, _ := json.Marshal(brief)
	text := string(raw)
	for _, want := range []string{"Vòng lặp for duyệt dãy.", "[01:05] Giáo viên: Hàm range sinh dãy số", "Đọc n số, in tổng.", "Tổng 2 test, trong đó 1 test ẩn."} {
		if !strings.Contains(text, want) {
			t.Errorf("brief missing %q: %s", want, text)
		}
	}
	for _, secret := range []string{"bí mật 99", "đáp án ẩn", "Cô Lan"} {
		if strings.Contains(text, secret) {
			t.Errorf("brief leaks %q", secret)
		}
	}

	if _, err := e.ws.Lesson(ctx, e.other.ID, e.lesson.ID); !errors.Is(err, ErrDesignLessonNotFound) {
		t.Fatalf("another teacher read the lesson material: %v", err)
	}
	request := DesignRequest{LessonIDs: []string{e.lesson.ID.String()}}
	if _, err := withDesignLessonContexts(ctx, request, e.ws, e.other.ID); !errors.Is(err, ErrDesignLessonNotFound) {
		t.Fatalf("another teacher attached the lesson as context: %v", err)
	}

	// Không có lời thoại đã lưu thì dùng bản chép lời cũ của video.
	e.must(e.db.Exec(`DELETE FROM session_transcript_chunks WHERE scope_id = ?`, e.lesson.ID).Error)
	legacy := "Bản chép lời cũ của video"
	e.must(e.db.Create(&model.LessonVideo{LessonID: e.lesson.ID, VideoURL: "https://example.test/v.mp4", DurationSeconds: 60, Transcription: &legacy}).Error)
	brief, err = e.ws.Lesson(ctx, e.owner.ID, e.lesson.ID)
	e.must(err)
	if raw, _ := json.Marshal(brief); !strings.Contains(string(raw), legacy) {
		t.Errorf("legacy transcription not used: %s", raw)
	}
}

func TestStudioSave_CreatesLessonRecordsOnlyForCourseOwner(t *testing.T) {
	e := newStudioEnv(t)
	ctx := context.Background()

	// Giáo viên khác: mọi loại học liệu đều bị từ chối và không để lại bản ghi nào.
	for _, raw := range []string{teachingTestOutline, teachingTestReading, teachingTestExercise, teachingTestQuiz} {
		if _, err := e.ws.Save(ctx, e.other.ID, e.lesson.ID, e.artifact(raw)); !errors.Is(err, ErrDesignLessonNotFound) {
			t.Fatalf("another teacher saved %s: %v", raw[:24], err)
		}
	}
	if n := e.count("lesson_contents", "lesson_id = ?", e.lesson.ID); n != 0 {
		t.Fatalf("%d contents written by a non-owner", n)
	}
	if n := e.count("course_exercises", "created_by = ?", e.other.ID); n != 0 {
		t.Fatalf("%d exercises left behind by a refused save", n)
	}

	for kind, raw := range map[string]string{"outline": teachingTestOutline, "reading": teachingTestReading} {
		res, err := e.ws.Save(ctx, e.owner.ID, e.lesson.ID, e.artifact(raw))
		e.must(err)
		var content model.LessonContent
		e.must(e.db.First(&content, "id = ?", res.ContentID).Error)
		if res.Kind != kind || content.Type != model.LessonContentTypeArticle || content.LessonID != e.lesson.ID || content.ArticleBody == nil {
			t.Fatalf("%s saved as %+v", kind, content)
		}
		want := map[string]string{"outline": "<h2>Mục tiêu bài học</h2>", "reading": "<h2>Ghi nhớ</h2>"}[kind]
		if !strings.Contains(*content.ArticleBody, want) {
			t.Errorf("%s body missing %q: %s", kind, want, *content.ArticleBody)
		}
	}

	// Bí danh ngôn ngữ ("Python3", "c++") được lưu theo tên chuẩn.
	res, err := e.ws.Save(ctx, e.owner.ID, e.lesson.ID, e.artifact(strings.Replace(teachingTestExercise, `"python","cpp"`, `" Python3","c++"`, 1)))
	e.must(err)
	var content model.LessonContent
	e.must(e.db.First(&content, "id = ?", res.ContentID).Error)
	if content.Type != model.LessonContentTypeExercise || content.ExerciseID == nil || content.ExerciseID.String() != res.ExerciseID {
		t.Fatalf("exercise content = %+v, result = %+v", content, res)
	}
	var exercise model.CourseExercise
	e.must(e.db.Preload("TestCases", func(db *gorm.DB) *gorm.DB { return db.Order("display_order") }).First(&exercise, "id = ?", res.ExerciseID).Error)
	if exercise.CreatedBy == nil || *exercise.CreatedBy != e.owner.ID || exercise.Difficulty != "easy" || strings.Join(exercise.Language, ",") != "python,cpp" {
		t.Fatalf("exercise = %+v", exercise)
	}
	if len(exercise.TestCases) != 2 || exercise.TestCases[0].IsHidden || !exercise.TestCases[1].IsHidden || exercise.TestCases[0].Input != "3\n1 2 3\n" {
		t.Fatalf("test cases = %+v", exercise.TestCases)
	}

	// Bản nháp không hợp lệ bị chặn trước khi ghi.
	broken := e.artifact(strings.Replace(teachingTestExercise, `"is_hidden":false`, `"is_hidden":true`, 1))
	before := e.count("course_exercises", "created_by = ?", e.owner.ID)
	if _, err := e.ws.Save(ctx, e.owner.ID, e.lesson.ID, broken); err == nil {
		t.Fatal("invalid exercise saved")
	}
	if after := e.count("course_exercises", "created_by = ?", e.owner.ID); after != before {
		t.Fatalf("invalid save created %d exercises", after-before)
	}
}

// seedSessionAnalytics ghi chương, lời giảng của buổi live và kết quả (quiz kiểm tra nhanh + đánh giá buổi học) của
// `students` học sinh trong lớp.
func (e *studioEnv) seedSessionAnalytics(students int) {
	e.t.Helper()
	e.must(e.db.Exec(`INSERT INTO session_chapter_summaries (scope_type, scope_id, chapter_index, start_sec, end_sec, title, key_points, concepts)
		VALUES ('live', ?, 0, 0, 600, 'Cú pháp for', '["for x in ds"]', '["vòng lặp"]')`, e.session.ID).Error)
	e.must(e.db.Exec(`INSERT INTO session_transcript_chunks (scope_type, scope_id, seq, start_sec, end_sec, text, speaker_role, speaker_name) VALUES
		('live', ?, 0, 10, 20, 'Hôm nay học vòng lặp for', 'teacher', 'Cô Lan'),
		('live', ?, 1, 300, 310, 'break dùng khi nào ạ', 'student', 'Nguyễn Văn Minh')`, e.session.ID, e.session.ID).Error)
	now := time.Now()
	const quiz = `INSERT INTO session_quiz_interventions
		(user_id, scope_type, scope_id, trigger_sec, window_start, window_end, questions, issued_at, deadline, status, weak_concepts)
		VALUES (?, 'live', ?, 300, 0, 300, '[]', ?, ?, ?, ?)`
	e.must(e.db.Exec(quiz, e.owner.ID, e.session.ID, now, now, "open", `["chưa nộp"]`).Error)
	f := &s2Fixture{t: e.t, db: e.db}
	comprehension := 40
	for i := 0; i < students; i++ {
		student := e.student
		weak := `["range", "break"]`
		if i > 0 {
			student, weak = f.user("student"), `["Range"]`
		}
		e.must(e.db.Exec(quiz, student.ID, e.session.ID, now, now, "submitted", weak).Error)
		e.must(e.db.Create(&model.SessionEvaluation{StudentID: student.ID, SourceType: model.SessionEvalSourceLive, SourceSessionID: e.session.ID,
			ClassID: &e.class.ID, SessionTitle: e.session.Title, SessionStartedAt: now.Add(-25 * time.Hour), SessionEndedAt: now.Add(-24 * time.Hour),
			OverallScore: 50, ComprehensionScore: &comprehension, PerformanceBand: model.PerformanceBandNeedsAttention, RiskLevel: "high"}).Error)
	}
}

func TestStudioTeachingMaterial_LiveSessionsAndClassInsightsScopedToTeacher(t *testing.T) {
	e := newStudioEnv(t)
	ctx := context.Background()
	e.seedSessionAnalytics(3)

	sessions, err := e.ws.LiveSessions(ctx, e.owner.ID, []uuid.UUID{e.course.ID})
	e.must(err)
	if len(sessions) != 1 || sessions[0].ID != e.session.ID.String() || sessions[0].ClassName != e.class.Name || sessions[0].CourseTitle != e.course.Title {
		t.Fatalf("sessions = %+v", sessions)
	}
	if len(sessions[0].Chapters) != 1 || sessions[0].Chapters[0].End != "10:00" || sessions[0].Chapters[0].Concepts[0] != "vòng lặp" {
		t.Fatalf("chapters = %+v", sessions[0].Chapters)
	}
	if want := "[00:10] Giáo viên: Hôm nay học vòng lặp for\n[05:00] Học sinh: break dùng khi nào ạ"; sessions[0].Transcript != want {
		t.Fatalf("transcript = %q", sessions[0].Transcript)
	}

	insights, err := e.ws.ClassInsights(ctx, e.owner.ID, nil)
	e.must(err)
	if len(insights) != 1 {
		t.Fatalf("insights = %+v", insights)
	}
	got := insights[0]
	if got.Students != 1 || got.Evaluations != 3 || got.NeedsAttention != 3 || got.AvgComprehension == nil || *got.AvgComprehension != 40 {
		t.Fatalf("class scores = %+v", got)
	}
	if len(got.WeakConcepts) != 2 || got.WeakConcepts[0] != (DesignWeakConcept{Concept: "range", Count: 3}) || got.WeakConcepts[1].Concept != "break" {
		t.Fatalf("weak concepts = %+v", got.WeakConcepts)
	}
	if len(got.WeakestSessions) != 1 || got.WeakestSessions[0].SessionTitle != e.session.Title {
		t.Fatalf("weakest sessions = %+v", got.WeakestSessions)
	}

	// Payload gửi agent: có cả hai nguồn, không có tên hay id học sinh.
	payload := map[string]interface{}{}
	addStudioTeachingMaterial(ctx, e.ws, e.owner.ID, payload)
	raw, _ := json.Marshal(payload)
	for _, leaked := range []string{"Nguyễn Văn Minh", "Cô Lan", e.student.ID.String(), e.student.UserName} {
		if strings.Contains(string(raw), leaked) {
			t.Errorf("workspace payload leaks %q", leaked)
		}
	}
	if payload["live_sessions"] == nil || payload["class_insights"] == nil {
		t.Fatalf("payload = %s", raw)
	}

	// Giáo viên không dạy lớp này: không thấy buổi live, không thấy số liệu lớp, payload không có khoá nào.
	if sessions, err := e.ws.LiveSessions(ctx, e.other.ID, []uuid.UUID{e.course.ID}); err != nil || len(sessions) != 0 {
		t.Fatalf("another teacher sees live sessions: %+v %v", sessions, err)
	}
	if insights, err := e.ws.ClassInsights(ctx, e.other.ID, []uuid.UUID{e.course.ID}); err != nil || len(insights) != 0 {
		t.Fatalf("another teacher sees class insights: %+v %v", insights, err)
	}
	stranger := map[string]interface{}{}
	addStudioTeachingMaterial(ctx, e.ws, e.other.ID, stranger)
	if len(stranger) != 0 {
		t.Fatalf("stranger payload = %+v", stranger)
	}
}

// Số liệu của nhóm dưới 3 học sinh thực chất là điểm của từng em, nên không được tổng hợp và gửi cho AI.
func TestStudioClassInsights_SuppressGroupsSmallerThanThree(t *testing.T) {
	e := newStudioEnv(t)
	ctx := context.Background()
	e.seedSessionAnalytics(2)

	insights, err := e.ws.ClassInsights(ctx, e.owner.ID, []uuid.UUID{e.course.ID})
	e.must(err)
	if len(insights) != 0 {
		t.Fatalf("aggregates of two students exposed: %+v", insights)
	}
	payload := map[string]interface{}{}
	addStudioTeachingMaterial(ctx, e.ws, e.owner.ID, payload)
	if payload["class_insights"] != nil {
		t.Fatalf("class insights sent for a two-student group: %+v", payload["class_insights"])
	}
	// Buổi live (chương, lời giảng) không phải số liệu học sinh nên vẫn có.
	if payload["live_sessions"] == nil {
		t.Fatal("live session material missing")
	}
}

// Lưu bài tập hỏng giữa chừng (tạo bài tập xong nhưng không gắn được vào bài giảng) không để lại bài tập mồ côi.
func TestStudioSave_ExerciseRolledBackWhenLessonContentFails(t *testing.T) {
	e := newStudioEnv(t)
	ctx := context.Background()
	// Ép bước gắn nội dung vào bài giảng thất bại sau khi bài tập đã được tạo.
	forced := errors.New("forced lesson content failure")
	const hook = "studio_test:fail_lesson_content"
	e.must(e.db.Callback().Create().Before("gorm:create").Register(hook, func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*model.LessonContent); ok {
			_ = tx.AddError(forced)
		}
	}))
	t.Cleanup(func() { _ = e.db.Callback().Create().Remove(hook) })

	if _, err := e.ws.Save(ctx, e.owner.ID, e.lesson.ID, e.artifact(teachingTestExercise)); !errors.Is(err, forced) {
		t.Fatalf("save with a failing content insert = %v", err)
	}
	if n := e.count("course_exercises", "created_by = ?", e.owner.ID); n != 1 {
		t.Fatalf("exercise rows (including removed) = %d, want the one created before the failure", n)
	}
	if n := e.count("course_exercises", "created_by = ? AND deleted_at IS NULL", e.owner.ID); n != 0 {
		t.Fatalf("%d exercises left behind by a failed save", n)
	}
	if n := e.count("lesson_contents", "lesson_id = ?", e.lesson.ID); n != 0 {
		t.Fatalf("%d lesson contents left behind by a failed save", n)
	}
}

// Quản trị hệ thống được coi như chủ mọi khoá học và lớp; workspace thường (giáo viên) vẫn khoá theo chủ khoá.
func TestStudioAdminWorkspace_ReadsAndSavesAcrossCourses(t *testing.T) {
	e := newStudioEnv(t)
	ctx := context.Background()
	e.seedSessionAnalytics(3)
	admin := (&s2Fixture{t: t, db: e.db}).user("admin")
	adminWS := e.ws.AsAdmin()

	if _, err := e.ws.Lesson(ctx, admin.ID, e.lesson.ID); !errors.Is(err, ErrDesignLessonNotFound) {
		t.Fatalf("teacher-scoped workspace opened another teacher's lesson: %v", err)
	}
	if _, err := adminWS.Lesson(ctx, admin.ID, e.lesson.ID); err != nil {
		t.Fatalf("admin cannot read the lesson: %v", err)
	}
	outline, err := adminWS.Outline(ctx, admin.ID)
	e.must(err)
	listed := false
	for _, c := range outline {
		listed = listed || c.ID == e.course.ID.String()
	}
	if !listed {
		t.Fatalf("admin outline misses the course: %+v", outline)
	}
	if sessions, err := adminWS.LiveSessions(ctx, admin.ID, []uuid.UUID{e.course.ID}); err != nil || len(sessions) == 0 || sessions[0].ID != e.session.ID.String() {
		t.Fatalf("admin live sessions = %+v %v", sessions, err)
	}
	insights, err := adminWS.ClassInsights(ctx, admin.ID, []uuid.UUID{e.course.ID})
	e.must(err)
	if len(insights) == 0 || insights[0].ClassID != e.class.ID.String() || insights[0].Evaluations != 3 {
		t.Fatalf("admin class insights = %+v", insights)
	}

	for _, raw := range []string{teachingTestReading, teachingTestQuiz, teachingTestExercise} {
		if _, err := adminWS.Save(ctx, admin.ID, e.lesson.ID, e.artifact(raw)); err != nil {
			t.Fatalf("admin save %s: %v", raw[:24], err)
		}
	}
	if n := e.count("lesson_contents", "lesson_id = ?", e.lesson.ID); n != 3 {
		t.Fatalf("admin saves wrote %d lesson contents, want 3", n)
	}
	// AsAdmin không làm đổi workspace gốc.
	if _, err := e.ws.Save(ctx, e.other.ID, e.lesson.ID, e.artifact(teachingTestReading)); !errors.Is(err, ErrDesignLessonNotFound) {
		t.Fatalf("teacher-scoped workspace widened after AsAdmin: %v", err)
	}
}

// Một lần kiểm tra bảng thất bại (request đã huỷ) không được ghi nhớ thành "không có bảng".
func TestStudioWorkspace_FailedTableProbeIsNotCached(t *testing.T) {
	e := newStudioEnv(t)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if e.ws.hasTable(cancelled, tableSessionInterventions) {
		t.Fatal("table probe succeeded on a cancelled context")
	}
	if !e.ws.hasTable(context.Background(), tableSessionInterventions) {
		t.Fatal("a failed probe hid the table from later requests")
	}
}

// Khoá đang chờ duyệt không nhận nội dung mới: mọi loại học liệu bị từ chối trước khi ghi bản ghi nào.
func TestStudioSave_RefusesCoursePendingReviewBeforeWriting(t *testing.T) {
	e := newStudioEnv(t)
	ctx := context.Background()
	e.must(e.db.Model(&model.Course{}).Where("id = ?", e.course.ID).Update("status", model.CourseStatusPendingReview).Error)

	for _, ws := range []*OpenDesignWorkspace{e.ws, e.ws.AsAdmin()} {
		for _, raw := range []string{teachingTestReading, teachingTestQuiz, teachingTestExercise} {
			if _, err := ws.Save(ctx, e.owner.ID, e.lesson.ID, e.artifact(raw)); !errors.Is(err, ErrCourseLockedForReview) {
				t.Fatalf("save %s into a course under review = %v", raw[:24], err)
			}
		}
	}
	if n := e.count("course_exercises", "created_by = ?", e.owner.ID); n != 0 {
		t.Fatalf("%d exercises created for a course under review", n)
	}
	if n := e.count("lesson_contents", "lesson_id = ?", e.lesson.ID); n != 0 {
		t.Fatalf("%d lesson contents created for a course under review", n)
	}
	if n := e.count("quizzes", "lesson_id = ?", e.lesson.ID); n != 0 {
		t.Fatalf("%d quizzes created for a course under review", n)
	}
}
