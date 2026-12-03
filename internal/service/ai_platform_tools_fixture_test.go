package service

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Fixture Postgres THẬT cho cổng tool nền tảng: dựng đúng các service mà app nối vào AIPlatformToolService.
type aiToolWorld struct {
	*parentChildWorld
	tools *AIPlatformToolService
}

func newAIToolWorld(t *testing.T) *aiToolWorld {
	t.Helper()
	w := newParentChildWorld(t)
	db := w.db
	parents, courses, enrollments, classes := repository.NewParentStudentRepository(db), repository.NewCourseRepository(db),
		repository.NewEnrollmentRepository(db), repository.NewClassRepository(db)
	evaluations := NewSessionEvaluationService(db, nil, nil, repository.NewLearningSessionRepository(db), nil, nil, w.svc, nil)
	lessons := NewLessonService(repository.NewLessonRepository(db), repository.NewSectionRepository(db), courses, enrollments)
	lessons.SetPartnerGate(NewPlatformFeeLock(repository.NewPlatformFeeRepository(db))) // cổng khoá đối tác thật như app
	orders := NewOrderService(repository.NewOrderRepository(db), repository.NewOrderItemRepository(db), courses,
		repository.NewCartItemRepository(db), nil, nil)
	tools := NewAIPlatformToolService(AIPlatformToolDeps{
		DB: db, ParentStudents: parents, Orders: orders, Tuition: NewParentTuitionService(parents, nil, orders, nil, nil),
		ParentDashboard: NewParentDashboardService(parents, repository.NewUserRepository(db), enrollments, repository.NewGradeRepository(db),
			repository.NewScheduleRepository(db), repository.NewSubmissionRepository(db), nil),
		Schedule: NewScheduleService(repository.NewScheduleRepository(db), classes, courses, nil, nil),
		Assignment: NewAssignmentService(repository.NewAssignmentRepository(db), repository.NewTestCaseRepository(db),
			repository.NewSubmissionRepository(db), classes, nil),
		Grade:          NewGradeService(repository.NewGradeRepository(db), classes, courses, nil, nil),
		Evaluations:    evaluations,
		Course:         NewCourseService(courses, repository.NewCategoryRepository(db), repository.NewTagRepository(db), enrollments),
		Lesson:         lessons,
		Class:          NewClassService(classes, courses, repository.NewTeacherRepository(db), repository.NewStudentRepository(db), parents),
		ClassSelection: NewClassSelectionService(repository.NewClassSelectionRepository(db), classes),
		TeacherProfile: NewPublicTeacherProfileService(repository.NewPublicTeacherProfileRepository(db)),
		TeacherReach:   repository.NewTeacherReachRepository(db),
		Livestream: NewLivestreamService(repository.NewLivestreamRepository(db), repository.NewParticipantRepository(db),
			repository.NewAnalyticsRepository(db), classes, courses, enrollments, nil, nil, nil, nil),
	})
	tools.now = func() time.Time { return parentChildNow }
	return &aiToolWorld{parentChildWorld: w, tools: tools}
}

func (w *aiToolWorld) call(role string, user model.User, tool string, args map[string]interface{}) AIToolResult {
	w.t.Helper()
	raw, _ := json.Marshal(args)
	return w.tools.Call(w.ctx, AIActor{UserID: user.ID, Role: role}, tool, raw)
}

// wantCode khẳng định lời gọi bị từ chối đúng mã hợp đồng và không kèm dữ liệu.
func (w *aiToolWorld) wantCode(res AIToolResult, code string) {
	w.t.Helper()
	if res.OK || res.Data != nil || res.Error == nil || res.Error.Code != code {
		w.t.Fatalf("muốn lỗi %s không kèm dữ liệu, nhận ok=%v error=%+v data=%v", code, res.OK, res.Error, res.Data)
	}
}

func (w *aiToolWorld) wantOK(res AIToolResult) map[string]interface{} {
	w.t.Helper()
	if !res.OK || res.Error != nil {
		w.t.Fatalf("muốn thành công, nhận error=%+v", res.Error)
	}
	data, _ := res.Data.(map[string]interface{})
	return data
}

func aiToolJSON(v interface{}) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func (w *aiToolWorld) wantNoLeak(v interface{}, secrets ...string) {
	w.t.Helper()
	body := aiToolJSON(v)
	for _, s := range secrets {
		if strings.Contains(body, s) {
			w.t.Fatalf("kết quả tool làm lộ %q: %s", s, body)
		}
	}
}

// course tạo khoá của `teacher` với trạng thái cho trước.
func (w *aiToolWorld) course(teacher model.User, title, status string, price int64) model.Course {
	w.t.Helper()
	short := "Giới thiệu " + title
	c := model.Course{InstructorID: teacher.ID, Title: title, Slug: "ai-tool-" + uuid.NewString()[:12], ShortDescription: &short,
		Price: decimal.NewFromInt(price), IsFree: price == 0, Status: status, Level: "beginner"}
	w.must(w.db.Create(&c).Error)
	return c
}

// lesson tạo một bài (kèm chương riêng) có một bài viết với nội dung `body`.
func (w *aiToolWorld) lesson(c model.Course, title, body string, preview bool) model.Lesson {
	w.t.Helper()
	sec := model.Section{CourseID: c.ID, Title: "Chương của " + title, DisplayOrder: 1}
	w.must(w.db.Create(&sec).Error)
	l := model.Lesson{SectionID: sec.ID, Title: title, DisplayOrder: 1, IsPreview: preview}
	w.must(w.db.Create(&l).Error)
	article := "Bài đọc"
	w.must(w.db.Create(&model.LessonContent{LessonID: l.ID, Type: "article", Title: &article, ArticleBody: &body, DisplayOrder: 1}).Error)
	return l
}

func (w *aiToolWorld) enroll(u model.User, c model.Course) {
	w.t.Helper()
	w.must(w.db.Create(&model.Enrollment{UserID: u.ID, CourseID: c.ID}).Error)
}
