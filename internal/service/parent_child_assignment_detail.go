package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// GetChildAssignment: chi tiết một bài tập cho phụ huynh (#14).
//
// Phạm vi giống hệt dòng ở danh sách /assignments (FindStudentClassAssignment): bài đã xuất bản của lớp con đang học.
// Bài nháp, bài lớp khác, id không tồn tại đều 404 như nhau để phụ huynh không dò được bài nào có thật.
//
// Cố ý KHÔNG trả: test case (kể cả test công khai — phụ huynh không cần, và ít trường hơn thì ít đường lộ test ẩn),
// expected_output, starter_code, code bài nộp của con. Chỉ trả đề, hạn và kết quả chấm.
func (s *ParentChildService) GetChildAssignment(ctx context.Context, parentID, childID, assignmentID uuid.UUID) (*dto.ParentChildAssignmentDetailDto, error) {
	relation, err := s.childRelationWithProgress(ctx, parentID, childID)
	if err != nil {
		return nil, err
	}
	a, err := s.submissionRepo.FindStudentClassAssignment(ctx, childID, assignmentID)
	if err != nil {
		return nil, fmt.Errorf("failed to get assignment: %w", err)
	}
	if a == nil {
		return nil, apperr.NotFound("Không tìm thấy bài tập của học sinh này.")
	}

	subs, err := s.submissionRepo.ListUserSubmissionsForAssignments(ctx, childID, []uuid.UUID{a.ID})
	if err != nil {
		return nil, fmt.Errorf("failed to get submissions: %w", err)
	}
	// Status dùng lại đúng hàm của danh sách để hai màn không bao giờ lệch nhau.
	row := buildChildAssignmentDto(*a, subs, s.now())

	out := &dto.ParentChildAssignmentDetailDto{
		ID: a.ID.String(), Title: a.Title, Description: a.Description, DueDate: a.EndTime,
		Attachments: []dto.ParentChildAssignmentAttachmentDto{}, ClassName: row.ClassName, Status: row.Status,
	}
	// Bài hẹn giờ chưa tới giờ bắt đầu: phụ huynh, như học viên, chỉ thấy tên bài và hạn, chưa có đề.
	if AssignmentNotStarted(a, s.now()) {
		out.Description = ""
	}
	if a.ClassID != nil {
		out.ClassID = a.ClassID.String()
		teachers, err := s.readRepo.PrimaryTeachers(ctx, []uuid.UUID{*a.ClassID})
		if err != nil {
			return nil, fmt.Errorf("failed to get class teacher: %w", err)
		}
		if t, ok := teachers[*a.ClassID]; ok {
			out.TeacherName = graderDisplayName(&t)
		}
	}
	if len(subs) == 0 {
		return out, nil
	}

	// subs mới nhất trước (ListUserSubmissionsForAssignments ORDER BY created_at DESC).
	latest := subs[0]
	out.Submission = &dto.ParentChildSubmissionDto{Status: string(latest.Verdict), SubmittedAt: latest.CreatedAt}
	if relation.CanViewGrades {
		if err := s.fillSubmissionGrade(ctx, childID, a.ID, out.Submission); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// fillSubmissionGrade gắn điểm/nhận xét của lần chấm mới nhất (nếu có) vào bài nộp.
func (s *ParentChildService) fillSubmissionGrade(ctx context.Context, childID, assignmentID uuid.UUID, sub *dto.ParentChildSubmissionDto) error {
	grade, err := s.readRepo.LatestChildGradeForAssignment(ctx, childID, assignmentID)
	if err != nil {
		return fmt.Errorf("failed to get assignment grade: %w", err)
	}
	if grade == nil {
		return nil
	}
	applyGradeToSubmission(grade, sub)
	return nil
}

func applyGradeToSubmission(grade *model.Grade, sub *dto.ParentChildSubmissionDto) {
	score, _ := grade.Score.Float64()
	maxScore, _ := grade.MaxScore.Float64()
	gradedAt := grade.GradedAt
	sub.Score, sub.MaxScore, sub.Feedback, sub.GradedAt = &score, &maxScore, grade.Feedback, &gradedAt
}
