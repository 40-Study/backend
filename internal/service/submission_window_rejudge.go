package service

// submission_window_rejudge.go: hạn nộp riêng của học viên (đóng sớm + gia hạn riêng) và chấm lại một bài code theo bộ test
// hiện tại (dùng bởi job chấm lại khi đổi test case).

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// ErrAssignmentClosed: giảng viên đã đóng bài sớm (assignments.closed_at) và học viên không có gia hạn riêng còn hiệu lực.
var ErrAssignmentClosed = cerr(409, "ASSIGNMENT_CLOSED", "Giảng viên đã đóng bài tập này, không nhận bài nộp mới.")

// submissionExtensionLookup: hạn riêng muộn nhất đã duyệt (AssignmentManageService.ApprovedExtensionUntil) và chặn đua
// giữa "đóng sớm" với "nộp bài" (RevokeIfClosedBefore).
type submissionExtensionLookup interface {
	ApprovedExtensionUntil(ctx context.Context, assignmentID, studentID uuid.UUID) (*time.Time, error)
	RevokeIfClosedBefore(ctx context.Context, submissionID uuid.UUID) (bool, error)
}

// revokeIfClosedMeanwhile: bài nộp vừa ghi mà giảng viên đã đóng bài (closed_at <= lúc ghi) trong khoảng giữa lúc kiểm và
// lúc ghi (và học viên không có hạn riêng còn hiệu lực): xoá mềm bài nộp, trả ErrAssignmentClosed. Đóng SAU lúc ghi thì
// bài nộp hợp lệ (nộp trước khi đóng). Không cần khoá dòng bài tập.
func (s *SubmissionService) revokeIfClosedMeanwhile(ctx context.Context, submissionID uuid.UUID) error {
	if s.extensions == nil {
		return nil
	}
	revoked, err := s.extensions.RevokeIfClosedBefore(ctx, submissionID)
	if err != nil {
		return err
	}
	if revoked {
		return ErrAssignmentClosed
	}
	return nil
}

// SetExtensionLookup nối gia hạn riêng vào luật hạn nộp (gọi một lần lúc khởi tạo).
func (s *SubmissionService) SetExtensionLookup(l submissionExtensionLookup) { s.extensions = l }

// studentWindow: bài với hạn nộp CỦA học viên này. Bài đã đóng sớm: chỉ người có gia hạn riêng còn hiệu lực nộp được.
// Gia hạn riêng muộn hơn end_time thay end_time (ân hạn/nộp muộn tính từ hạn riêng).
func (s *SubmissionService) studentWindow(ctx context.Context, a *model.Assignment, studentID uuid.UUID, now time.Time) (*model.Assignment, error) {
	var until *time.Time
	if s.extensions != nil {
		var err error
		if until, err = s.extensions.ApprovedExtensionUntil(ctx, a.ID, studentID); err != nil {
			return nil, err
		}
	}
	extensionActive := until != nil && until.After(now)
	if a.ClosedAt != nil && !a.ClosedAt.After(now) && !extensionActive {
		return nil, ErrAssignmentClosed
	}
	if until == nil || (a.EndTime != nil && !until.After(*a.EndTime)) {
		return a, nil
	}
	cp := *a
	cp.EndTime = until
	return &cp, nil
}

// RejudgeCodeSubmission chấm lại một bài code theo bộ test HIỆN TẠI. Không phải bài code / không còn test / bài không còn:
// không làm gì. Máy chấm không trả lời: trả ErrJudgeUnavailable và GIỮ verdict cũ (khác lần chấm đầu ghi system_error).
// Đạt toàn bộ test lần đầu vẫn được cộng điểm thưởng như khi nộp (khoá idempotent).
func (s *SubmissionService) RejudgeCodeSubmission(ctx context.Context, submissionID uuid.UUID) error {
	sub, err := s.repo.GetByID(ctx, submissionID)
	if err != nil || sub == nil || !codeLanguageJudgeable(sub.Language) {
		return err
	}
	assignment, err := s.assignmentSvc.GetByID(ctx, sub.AssignmentID, true)
	if err != nil || assignment == nil {
		return err
	}
	tests, err := s.testCaseRepo.GetByAssignment(ctx, assignment.ID)
	if err != nil || len(tests) == 0 {
		return err
	}
	grade, err := s.gradeAssignmentCode(ctx, sub.Code, sub.Language, assignment, tests)
	if err != nil {
		return err
	}
	var errorOutput *string
	if trimmed := strings.TrimSpace(grade.errorOutput); trimmed != "" {
		clipped := clipJudgeText(trimmed)
		errorOutput = &clipped
	}
	results, _ := json.Marshal(grade.tests)
	if err := s.repo.UpdateJudgeResult(ctx, submissionID, grade.verdict, grade.avgTime, grade.avgMemory, grade.passed, grade.total, errorOutput, results); err != nil {
		return err
	}
	s.awardAssignmentPass(ctx, submissionID, false)
	return nil
}
