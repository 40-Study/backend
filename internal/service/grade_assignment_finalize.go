package service

// grade_assignment_finalize.go: chốt điểm tự động của một bài tập vào sổ điểm lớp (hàng loạt, có xem trước) và "cho 0 điểm"
// học viên quá hạn chưa nộp. Chạy trong inGradeWriteTxOrg như mọi thao tác ghi điểm: quyền chấm lớp (nhánh tổ chức theo
// orgAssignmentGradePerms: ORG_CLASSES_MANAGE hoặc ORG_ASSIGNMENTS_MANAGE), lớp chưa lưu trữ, khoá
// dòng lớp, lớp chưa chốt điểm tổng kết (409 GRADES_FINALIZED). Không đụng final_grades: chỉnh sửa tay điểm chữ/GPA
// (letter_grade_overridden / gpa_overridden) giữ nguyên, tổng kết tính lại khi giảng viên bấm tính như trước.

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// gradeScaleDefault: thang điểm của điểm bài tập khi không gắn cột (cùng thang 10 với màn chấm bài của web).
var gradeScaleDefault = decimal.NewFromInt(10)

// assignmentGradesByStudent: điểm còn sống của bài trong sổ điểm lớp, theo học viên.
func assignmentGradesByStudent(ctx context.Context, r repository.GradeRepositoryInterface, classID, assignmentID uuid.UUID) (map[uuid.UUID][]model.Grade, error) {
	all, err := r.GetGradesByClassID(ctx, classID)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID][]model.Grade{}
	for _, g := range all {
		if g.AssignmentID != nil && *g.AssignmentID == assignmentID {
			out[g.StudentID] = append(out[g.StudentID], g)
		}
	}
	return out, nil
}

func activeStudentSet(ctx context.Context, r repository.GradeRepositoryInterface, classID uuid.UUID) (map[uuid.UUID]string, error) {
	users, err := r.GetActiveClassStudents(ctx, classID)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]string, len(users))
	for i := range users {
		out[users[i].ID] = displayName(&users[i])
	}
	return out, nil
}

// newAssignmentGrade dựng điểm mới của bài: gắn cột cùng tên + loại nếu có đúng một cột (như client cũ của web), không thì
// điểm rời thang 10. score100: điểm 0..100 quy về thang của điểm. skip != "" khi không tạo được (trùng cột / nhiều cột).
func newAssignmentGrade(ctx context.Context, r repository.GradeRepositoryInterface, classID, actorID uuid.UUID, in AssignmentFinalizeInput,
	studentID uuid.UUID, score100 int, final bool) (*model.Grade, string, error) {
	col, err := resolveColumnForNewGrade(ctx, r, classID, "", in.Title, string(in.GradeType))
	if errors.Is(err, ErrGradeColumnAmbiguous) {
		return nil, "column_ambiguous", nil
	}
	if err != nil {
		return nil, "", err
	}
	g := &model.Grade{StudentID: studentID, ClassID: classID, AssignmentID: &in.AssignmentID, GradeType: in.GradeType, Title: in.Title,
		MaxScore: gradeScaleDefault, Weight: decimal.NewFromInt(1), GradedBy: actorID, GradedAt: time.Now(), IsFinal: final}
	if col != nil {
		exists, err := r.GradeExistsForStudentInColumn(ctx, studentID, col.ID, nil)
		if err != nil {
			return nil, "", err
		}
		if exists {
			return nil, "column_conflict", nil
		}
		applyColumnToGrade(g, col)
	}
	g.Score = decimal.NewFromInt(int64(min(max(score100, 0), 100))).Mul(g.MaxScore).Div(decimal.NewFromInt(100)).Round(2)
	return g, "", nil
}

func latestGradeOf(gs []model.Grade) *model.Grade {
	var best *model.Grade
	for i := range gs {
		if best == nil || gs[i].GradedAt.After(best.GradedAt) {
			best = &gs[i]
		}
	}
	return best
}

func hasFinalGrade(gs []model.Grade) bool {
	for _, g := range gs {
		if g.IsFinal {
			return true
		}
	}
	return false
}

// FinalizeAssignmentGrades chốt lô điểm của một bài (in.Rows đã lọc ở AssignmentManageService). Kiểm lại BÊN TRONG khoá lớp:
// học viên đã rời lớp -> departed; đã có điểm đã chốt -> already_final; có điểm chưa chốt (giảng viên nhập tay) -> giữ điểm
// đó, chỉ đánh dấu đã chốt (keep_manual); chưa có -> tạo điểm từ điểm tự động (create); dòng KeepManualOnly mà không còn điểm giảng
// viên nhập (thiếu hoặc chỉ là 0 tự động) -> not_auto_graded. in.DryRun: chỉ trả kết quả dự kiến,
// rollback mọi thứ.
func (s *GradeService) FinalizeAssignmentGrades(ctx context.Context, classID, actorID uuid.UUID, in AssignmentFinalizeInput) (*dto.AssignmentFinalizeResultDTO, error) {
	res := &dto.AssignmentFinalizeResultDTO{DryRun: in.DryRun, Items: []dto.AssignmentFinalizeItemDTO{}, Skipped: []dto.AssignmentFinalizeSkipDTO{}}
	errDryRun := errors.New("dry run")
	var published []model.Grade // điểm vừa được chốt: báo học viên/phụ huynh sau khi commit
	err := s.inGradeWriteTxOrg(ctx, classID, actorID, orgAssignmentGradePerms, func(r repository.GradeRepositoryInterface) error {
		members, err := activeStudentSet(ctx, r, classID)
		if err != nil {
			return err
		}
		existing, err := assignmentGradesByStudent(ctx, r, classID, in.AssignmentID)
		if err != nil {
			return err
		}
		for _, row := range in.Rows {
			name, ok := members[row.StudentID]
			if !ok {
				res.Skipped = append(res.Skipped, dto.AssignmentFinalizeSkipDTO{StudentID: row.StudentID, Reason: "departed"})
				continue
			}
			gs := existing[row.StudentID]
			if hasFinalGrade(gs) {
				res.Skipped = append(res.Skipped, dto.AssignmentFinalizeSkipDTO{StudentID: row.StudentID, Reason: "already_final"})
				continue
			}
			latest := latestGradeOf(gs)
			if row.KeepManualOnly && (latest == nil || latest.AutoZeroAt != nil) {
				// Điểm giảng viên đã nhập biến mất / bị thay bằng 0 tự động sau lúc đọc roster: không tạo điểm 0 đã chốt.
				res.Skipped = append(res.Skipped, dto.AssignmentFinalizeSkipDTO{StudentID: row.StudentID, Reason: "not_auto_graded"})
				continue
			}
			item := dto.AssignmentFinalizeItemDTO{StudentID: row.StudentID, StudentName: name, SubmissionID: row.SubmissionID, AutoScore: row.Score}
			if g := latest; g != nil && g.AutoZeroAt != nil {
				// Điểm 0 tự động (cho 0 điểm lúc chưa nộp) nhưng nay đã có bài nộp: thay bằng điểm tự động của bài nộp.
				g.Score = decimal.NewFromInt(int64(min(max(row.Score, 0), 100))).Mul(g.MaxScore).Div(decimal.NewFromInt(100)).Round(2)
				g.AutoZeroAt, g.IsFinal, g.GradedBy, g.GradedAt = nil, true, actorID, time.Now()
				if err := r.UpdateGrade(ctx, g); err != nil {
					return err
				}
				id := g.ID
				item.Action, item.GradeID = "replace_auto_zero", &id
				published = append(published, *g)
				item.Score, _ = g.Score.Float64()
				item.MaxScore, _ = g.MaxScore.Float64()
				res.ReplacedAutoZero++
			} else if g != nil {
				g.IsFinal = true
				if err := r.UpdateGrade(ctx, g); err != nil {
					return err
				}
				id := g.ID
				item.Action, item.GradeID = "keep_manual", &id
				published = append(published, *g)
				item.Score, _ = g.Score.Float64()
				item.MaxScore, _ = g.MaxScore.Float64()
				res.KeptManual++
			} else {
				g, skip, err := newAssignmentGrade(ctx, r, classID, actorID, in, row.StudentID, row.Score, true)
				if err != nil {
					return err
				}
				if skip != "" {
					res.Skipped = append(res.Skipped, dto.AssignmentFinalizeSkipDTO{StudentID: row.StudentID, Reason: skip})
					continue
				}
				if err := r.CreateGrade(ctx, g); err != nil {
					return err
				}
				id := g.ID
				item.Action, item.GradeID = "create", &id
				published = append(published, *g)
				item.Score, _ = g.Score.Float64()
				item.MaxScore, _ = g.MaxScore.Float64()
				res.Created++
			}
			res.Finalized++
			res.Items = append(res.Items, item)
		}
		if in.DryRun {
			return errDryRun // rollback: xem trước không ghi gì
		}
		return nil
	})
	if errors.Is(err, errDryRun) {
		for i := range res.Items {
			res.Items[i].GradeID = nil // id của dòng chưa tồn tại / không đổi
		}
		return res, nil
	}
	if err != nil {
		return nil, err
	}
	s.invalidateGradeCache(ctx, classID)
	s.notifyGradesPublished(ctx, published)
	return res, nil
}

// SetAssignmentZeroGrades cho 0 điểm (chưa chốt, đánh dấu auto_zero_at) học viên chưa nộp bài. Trong khoá sổ điểm lớp kiểm
// lại: đã rời lớp (departed), đã có điểm của bài (has_grade), và in.ZeroBlocked (đã nộp / còn hạn riêng).
func (s *GradeService) SetAssignmentZeroGrades(ctx context.Context, classID, actorID uuid.UUID, in AssignmentFinalizeInput) (*dto.ZeroGradesResultDTO, error) {
	res := &dto.ZeroGradesResultDTO{Affected: []uuid.UUID{}, Skipped: []dto.AssignmentFinalizeSkipDTO{}}
	err := s.inGradeWriteTxOrg(ctx, classID, actorID, orgAssignmentGradePerms, func(r repository.GradeRepositoryInterface) error {
		guard, ok := r.(assignmentZeroGuard)
		if !ok {
			return errors.New("grade repository không hỗ trợ kiểm cho 0 điểm")
		}
		members, err := activeStudentSet(ctx, r, classID)
		if err != nil {
			return err
		}
		existing, err := assignmentGradesByStudent(ctx, r, classID, in.AssignmentID)
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, 0, len(in.Rows))
		for _, row := range in.Rows {
			ids = append(ids, row.StudentID)
		}
		submitted, until, err := guard.AssignmentZeroState(ctx, in.AssignmentID, ids)
		if err != nil {
			return err
		}
		now := time.Now()
		for _, row := range in.Rows {
			if _, ok := members[row.StudentID]; !ok {
				res.Skipped = append(res.Skipped, dto.AssignmentFinalizeSkipDTO{StudentID: row.StudentID, Reason: "departed"})
				continue
			}
			if len(existing[row.StudentID]) > 0 {
				res.Skipped = append(res.Skipped, dto.AssignmentFinalizeSkipDTO{StudentID: row.StudentID, Reason: "has_grade"})
				continue
			}
			if in.ZeroBlocked != nil {
				var u *time.Time
				if t, ok := until[row.StudentID]; ok {
					u = &t
				}
				if reason := in.ZeroBlocked(submitted[row.StudentID], u); reason != "" {
					res.Skipped = append(res.Skipped, dto.AssignmentFinalizeSkipDTO{StudentID: row.StudentID, Reason: reason})
					continue
				}
			}
			g, skip, err := newAssignmentGrade(ctx, r, classID, actorID, in, row.StudentID, 0, false)
			if err != nil {
				return err
			}
			if skip != "" {
				res.Skipped = append(res.Skipped, dto.AssignmentFinalizeSkipDTO{StudentID: row.StudentID, Reason: skip})
				continue
			}
			g.AutoZeroAt = &now
			if err := r.CreateGrade(ctx, g); err != nil {
				return err
			}
			res.Affected = append(res.Affected, row.StudentID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.invalidateGradeCache(ctx, classID)
	return res, nil
}

// ClearAssignmentZeroGrades gỡ điểm 0 TỰ ĐỘNG (auto_zero_at) chưa chốt của bài cho các học viên (hoàn tác "cho 0 điểm").
// Điểm giảng viên nhập (kể cả 0) không bị đụng tới: no_auto_zero_grade. Điểm tự động đã chốt: grade_final.
func (s *GradeService) ClearAssignmentZeroGrades(ctx context.Context, classID, actorID, assignmentID uuid.UUID, studentIDs []uuid.UUID) (*dto.ZeroGradesResultDTO, error) {
	res := &dto.ZeroGradesResultDTO{Affected: []uuid.UUID{}, Skipped: []dto.AssignmentFinalizeSkipDTO{}}
	err := s.inGradeWriteTxOrg(ctx, classID, actorID, orgAssignmentGradePerms, func(r repository.GradeRepositoryInterface) error {
		existing, err := assignmentGradesByStudent(ctx, r, classID, assignmentID)
		if err != nil {
			return err
		}
		for _, sid := range studentIDs {
			removed, final := false, false
			for _, g := range existing[sid] {
				if g.AutoZeroAt == nil {
					continue
				}
				if g.IsFinal {
					final = true
					continue
				}
				if err := r.DeleteGrade(ctx, g.ID); err != nil {
					return err
				}
				removed = true
			}
			switch {
			case removed:
				res.Affected = append(res.Affected, sid)
			case final:
				res.Skipped = append(res.Skipped, dto.AssignmentFinalizeSkipDTO{StudentID: sid, Reason: "grade_final"})
			default:
				res.Skipped = append(res.Skipped, dto.AssignmentFinalizeSkipDTO{StudentID: sid, Reason: "no_auto_zero_grade"})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.invalidateGradeCache(ctx, classID)
	return res, nil
}
