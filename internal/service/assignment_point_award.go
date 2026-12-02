package service

import (
	"context"
	"log"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// SetPointAwards nối điểm thưởng đạt bài tập.
func (s *SubmissionService) SetPointAwards(p *PointAwardService) { s.points = p }

// gradeAndAward chấm bài nộp rồi cộng điểm nếu đạt. Điểm chỉ là phần thưởng thêm: lỗi ở bước nào cũng không đổi
// kết quả chấm đã lưu.
func (s *SubmissionService) gradeAndAward(ctx context.Context, submission *model.Submission, isAdmin bool) {
	if err := s.ProcessSubmission(ctx, submission.ID); err != nil {
		return
	}
	s.awardAssignmentPass(ctx, submission.ID, isAdmin)
}

// awardAssignmentPass cộng điểm lần đầu một học viên đạt một bài tập (khoá "assignment_pass:<user>:<assignment>", nên
// nộp lại, chấm lại hay hai lần chấm song song không cộng thêm). "Đạt" là đạt TOÀN BỘ test (code) hoặc toàn bộ câu
// (trắc nghiệm): bài tự luận được ghi accepted ngay khi nộp mà không ai chấm, và bài chưa chấm được vẫn pending, nên
// cả hai không có test nào (total = 0) và không được điểm. Người quản lý bài tập (giảng viên, chủ khoá, admin, quản
// trị tổ chức) nộp thử cũng không được điểm. Điểm đã cộng không thu hồi khi bài bị chấm lại thấp hơn (giống quiz).
func (s *SubmissionService) awardAssignmentPass(ctx context.Context, submissionID uuid.UUID, isAdmin bool) {
	if s.points == nil {
		return
	}
	sub, err := s.repo.GetByID(ctx, submissionID)
	if err != nil || sub == nil {
		return
	}
	if sub.Verdict != model.VerdictAccepted || sub.TotalTestCases <= 0 || sub.TestCasesPassed != sub.TotalTestCases {
		return
	}
	assignment, err := s.assignmentSvc.GetByID(ctx, sub.AssignmentID, true)
	if err != nil || assignment == nil {
		return
	}
	manager, err := s.canManageAssignment(ctx, assignment, sub.UserID, isAdmin)
	if err != nil {
		log.Printf("[points] không xác định được quyền của user %s trên bài tập %s: %v", sub.UserID, assignment.ID, err)
		return
	}
	if manager {
		return
	}
	s.points.AssignmentPassed(ctx, sub.UserID, assignment.ID)
}
