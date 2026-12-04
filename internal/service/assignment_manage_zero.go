package service

// assignment_manage_zero.go: "Cho 0 điểm" học viên quá hạn chưa nộp (quyết định PO 04/12) và hoàn tác.
//
// Điểm 0 do đây tạo mang dấu grades.auto_zero_at; chỉ dòng có dấu (và chưa chốt) mới được hoàn tác, nên điểm 0 giảng viên
// tự nhập không bao giờ bị xoá. Giảng viên sửa điểm (GradeService.UpdateGrade) thì dấu bị xoá. Khi chốt điểm, học viên đã
// nộp mà đang có điểm 0 tự động thì điểm đó được thay bằng điểm tự động của bài nộp.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

var errAssignmentNotOverdue = apperr.ConflictCode("ASSIGNMENT_NOT_OVERDUE",
	"Chỉ cho 0 điểm khi đã hết hạn nộp (kể cả ân hạn và thời gian nộp muộn) hoặc bài đã đóng.")

// gradeInputFor: tên/loại điểm của bài trong sổ điểm.
func gradeInputFor(a *model.Assignment) AssignmentFinalizeInput {
	in := AssignmentFinalizeInput{AssignmentID: a.ID, Title: assignmentGradeTitle(a.Title), GradeType: model.GradeAssignment}
	if a.Type == "project" {
		in.GradeType = model.GradeProject
	}
	return in
}

// submissionWindowClosed: học viên (hạn riêng đã duyệt muộn nhất activeUntil, nil = không có) KHÔNG còn nộp được bài nữa —
// cùng luật với SubmissionService.studentWindow + assignmentLateness: đã đóng sớm và không có hạn riêng còn hiệu lực, hoặc
// đã qua hạn (max(end_time, activeUntil)) + ân hạn mà không cho nộp muộn, hoặc đã qua thời gian nộp muộn tối đa. Bài không
// có hạn, hoặc cho nộp muộn không giới hạn ngày (max_late_days = 0), chỉ đóng khi giảng viên đóng sớm.
func submissionWindowClosed(a *model.Assignment, activeUntil *time.Time, now time.Time) bool {
	extActive := activeUntil != nil && activeUntil.After(now)
	if a.ClosedAt != nil && !a.ClosedAt.After(now) && !extActive {
		return true
	}
	window := *a
	if activeUntil != nil && (window.EndTime == nil || activeUntil.After(*window.EndTime)) {
		u := *activeUntil
		window.EndTime = &u
	}
	if window.EndTime == nil {
		return false
	}
	_, _, err := assignmentLateness(&window, now)
	return err != nil
}

// zeroGradeBlocked: luật thời gian của ZeroGrades ở cấp bài (chưa xét học viên): bài chưa công bố -> ASSIGNMENT_NOT_PUBLISHED;
// còn nhận bài (submissionWindowClosed với hạn chung) -> ASSIGNMENT_NOT_OVERDUE; nil = được cho 0 điểm. Dùng chung cho cờ
// zero_grade_allowed của danh sách / việc cần làm.
func zeroGradeBlocked(a *model.Assignment, now time.Time) error {
	if !a.IsPublished {
		return errManageNotPublished
	}
	if !submissionWindowClosed(a, nil, now) {
		return errAssignmentNotOverdue
	}
	return nil
}

// ZeroGrades ghi điểm 0 CHƯA CHỐT (đánh dấu auto_zero_at) cho học viên đang học chưa nộp mà đã hết cửa sổ nộp bài.
// student_ids rỗng = mọi học viên như vậy. Bỏ qua: đã nộp (already_submitted), còn nộp được nhờ hạn riêng
// (extension_active), đã có điểm của bài (has_grade). Kiểm lại "chưa nộp" và "không có hạn riêng còn hiệu lực" BÊN TRONG
// khoá sổ điểm lớp. Không báo phụ huynh. Quyền: quản lý bài hoặc chủ tổ chức + quyền chấm sổ điểm lớp.
func (s *AssignmentManageService) ZeroGrades(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool, req dto.ZeroGradesDTO) (*dto.ZeroGradesResultDTO, error) {
	a, err := s.authorizeWrite(ctx, assignmentID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	now := s.now()
	if err := zeroGradeBlocked(a, now); err != nil {
		return nil, err
	}
	requested, err := parseStudentIDs(req.StudentIDs)
	if err != nil {
		return nil, err
	}
	classID, err := s.classOf(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	rows, states, err := s.rosterData(ctx, assignmentID, classID, now)
	if err != nil {
		return nil, err
	}
	idx := map[uuid.UUID]int{}
	for i, r := range rows {
		idx[r.StudentID] = i
	}
	var skipped []dto.AssignmentFinalizeSkipDTO
	in := gradeInputFor(a)
	consider := func(i int, explicit bool) {
		r := rows[i]
		switch {
		case states[i] != RosterNotSubmitted:
			if explicit {
				skipped = append(skipped, dto.AssignmentFinalizeSkipDTO{StudentID: r.StudentID, Reason: "already_submitted"})
			}
		case !submissionWindowClosed(a, r.ActiveUntil, now):
			skipped = append(skipped, dto.AssignmentFinalizeSkipDTO{StudentID: r.StudentID, Reason: "extension_active"})
		case r.GradeID != nil:
			skipped = append(skipped, dto.AssignmentFinalizeSkipDTO{StudentID: r.StudentID, Reason: "has_grade"})
		default:
			in.Rows = append(in.Rows, AssignmentFinalizeRow{StudentID: r.StudentID})
		}
	}
	if len(requested) == 0 {
		for i := range rows {
			consider(i, false)
		}
	} else {
		for _, id := range requested {
			i, ok := idx[id]
			if !ok {
				return nil, errStudentNotInClass.WithFields(map[string]any{"student_id": id})
			}
			consider(i, true)
		}
	}
	res := &dto.ZeroGradesResultDTO{Affected: []uuid.UUID{}}
	if len(in.Rows) > 0 {
		in.ZeroBlocked = func(submitted bool, activeUntil *time.Time) string {
			if submitted {
				return "already_submitted"
			}
			if !submissionWindowClosed(a, activeUntil, s.now()) {
				return "extension_active"
			}
			return ""
		}
		if res, err = s.grades.SetAssignmentZeroGrades(ctx, classID, actorID, in); err != nil {
			return nil, err
		}
	}
	res.Skipped = append(res.Skipped, skipped...)
	if res.Skipped == nil {
		res.Skipped = []dto.AssignmentFinalizeSkipDTO{}
	}
	return res, nil
}

// UndoZeroGrades (POST /assignments/:id/zero-grades/undo, student_ids bắt buộc) gỡ điểm 0 TỰ ĐỘNG chưa chốt của các học
// viên đã chọn. Điểm 0 giảng viên tự nhập không bị đụng tới (no_auto_zero_grade); điểm đã chốt không gỡ (grade_final).
func (s *AssignmentManageService) UndoZeroGrades(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool, req dto.ZeroGradesUndoDTO) (*dto.ZeroGradesResultDTO, error) {
	if _, err := s.authorizeWrite(ctx, assignmentID, actorID, isAdmin); err != nil {
		return nil, err
	}
	requested, err := parseStudentIDs(req.StudentIDs)
	if err != nil {
		return nil, err
	}
	if len(requested) == 0 {
		return nil, errZeroUndoNeedsStudents
	}
	classID, err := s.classOf(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	members, err := s.repo.ActiveMemberIDs(ctx, classID, requested)
	if err != nil {
		return nil, err
	}
	inClass := map[uuid.UUID]bool{}
	for _, id := range members {
		inClass[id] = true
	}
	var targets []uuid.UUID
	var skipped []dto.AssignmentFinalizeSkipDTO
	for _, id := range requested {
		if inClass[id] {
			targets = append(targets, id)
		} else {
			skipped = append(skipped, dto.AssignmentFinalizeSkipDTO{StudentID: id, Reason: "not_in_class"})
		}
	}
	res := &dto.ZeroGradesResultDTO{Affected: []uuid.UUID{}}
	if len(targets) > 0 {
		if res, err = s.grades.ClearAssignmentZeroGrades(ctx, classID, actorID, assignmentID, targets); err != nil {
			return nil, err
		}
	}
	res.Skipped = append(res.Skipped, skipped...)
	if res.Skipped == nil {
		res.Skipped = []dto.AssignmentFinalizeSkipDTO{}
	}
	return res, nil
}

var errZeroUndoNeedsStudents = apperr.BadRequestCode("ERR_VALIDATION", "student_ids là bắt buộc khi hoàn tác cho 0 điểm.")

// assignmentZeroGuard: kiểm lại trong transaction sổ điểm (repository.GradeRepository cài đặt).
type assignmentZeroGuard interface {
	AssignmentZeroState(ctx context.Context, assignmentID uuid.UUID, studentIDs []uuid.UUID) (map[uuid.UUID]bool, map[uuid.UUID]time.Time, error)
}

var _ assignmentZeroGuard = (*repository.GradeRepository)(nil)
