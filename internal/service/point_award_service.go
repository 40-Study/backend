package service

import (
	"context"
	"log"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/repository"
)

// Loại điểm thưởng tự động: trùng giá trị CHECK point_transactions.type.
const (
	PointTypeLessonComplete = "lesson_complete"
	PointTypeQuizPass       = "quiz_pass"
	PointTypeAssignmentPass = "assignment_pass"
	PointTypeCourseComplete = "course_complete"
)

// pointAwardRules: SỐ ĐIỂM của từng sự kiện, nơi DUY NHẤT để chỉnh. Level tính từ total_points lúc đọc.
var pointAwardRules = map[string]struct {
	Points      int
	Description string
}{
	PointTypeLessonComplete: {10, "Hoàn thành bài học"},
	PointTypeQuizPass:       {20, "Đạt bài kiểm tra lần đầu"},
	PointTypeAssignmentPass: {30, "Đạt bài tập lần đầu"},
	PointTypeCourseComplete: {100, "Hoàn thành khoá học"},
}

type pointAwardStore interface {
	AwardOnce(ctx context.Context, a repository.PointAward) (bool, error)
}

// PointAwardService cộng điểm thưởng cho các sự kiện học tập rõ ràng. Mỗi (loại, đối tượng) chỉ cộng một lần cho
// mỗi người (khoá "<loại>:<user>:<id>" unique trong point_transactions), nên học lại bài, nộp lại quiz đã đạt, retry hay
// request song song đều không cộng thêm. Lỗi chỉ log: điểm thưởng không được làm hỏng việc lưu tiến độ/nộp bài.
type PointAwardService struct {
	store pointAwardStore
	now   func() time.Time
}

func NewPointAwardService(store pointAwardStore) *PointAwardService {
	return &PointAwardService{store: store, now: time.Now}
}

// LessonCompleted: lần đầu một bài học chuyển completed.
func (s *PointAwardService) LessonCompleted(ctx context.Context, userID, lessonID uuid.UUID) {
	s.award(ctx, userID, PointTypeLessonComplete, lessonID, 1, 0)
}

// QuizPassed: lần làm CHÍNH THỨC đạt đầu tiên của một quiz (luyện tập, cuộc thi không tính).
func (s *PointAwardService) QuizPassed(ctx context.Context, userID, quizID uuid.UUID) {
	s.award(ctx, userID, PointTypeQuizPass, quizID, 0, 1)
}

// AssignmentPassed: lần nộp đầu tiên của một bài tập mà máy chấm/đáp án công nhận đạt (mọi test hoặc mọi câu đúng).
func (s *PointAwardService) AssignmentPassed(ctx context.Context, userID, assignmentID uuid.UUID) {
	s.award(ctx, userID, PointTypeAssignmentPass, assignmentID, 0, 0)
}

// CourseCompleted: tiến độ khoá chạm 100% (một lần cho mỗi khoá, kể cả mua lại sau hoàn tiền).
func (s *PointAwardService) CourseCompleted(ctx context.Context, userID, courseID uuid.UUID) {
	s.award(ctx, userID, PointTypeCourseComplete, courseID, 0, 0)
}

func (s *PointAwardService) award(ctx context.Context, userID uuid.UUID, typ string, refID uuid.UUID, lessons, quizzes int) {
	if s == nil {
		return
	}
	rule := pointAwardRules[typ]
	_, err := s.store.AwardOnce(ctx, repository.PointAward{
		UserID: userID, Type: typ, Points: rule.Points, ReferenceID: refID, Description: rule.Description,
		AwardKey: typ + ":" + userID.String() + ":" + refID.String(), LessonsCompleted: lessons, QuizzesCompleted: quizzes,
		At: s.now(),
	})
	if err != nil {
		log.Printf("[points] không cộng được điểm %s (%s) cho user %s: %v", typ, refID, userID, err)
	}
}
