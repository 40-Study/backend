package service

// grade_write_service.go: tạo/sửa/xoá điểm và sửa điểm tổng kết. Mọi thao tác chạy trong inGradeWriteTx (khoá lớp,
// kiểm đã chốt bên trong khoá); trùng (học viên, cột) do unique index chặn và trả 409 GRADE_ALREADY_IN_COLUMN.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func (s *GradeService) CreateGrade(ctx context.Context, classID, gradedBy uuid.UUID, req dto.CreateGradeDTO) (*dto.GradeResponseDTO, error) {
	var out *dto.GradeResponseDTO
	err := s.inGradeWriteTx(ctx, classID, gradedBy, func(r repository.GradeRepositoryInterface) error {
		grade, err := s.buildGrade(ctx, r, classID, gradedBy, req)
		if err != nil {
			return err
		}
		if grade.ColumnID != nil {
			if err := requireNoGradeInColumn(ctx, r, grade.StudentID, *grade.ColumnID, nil); err != nil {
				return err
			}
		}
		if err := r.CreateGrade(ctx, grade); err != nil {
			return err
		}
		out = s.mapGradeToDTO(grade)
		if created, _ := r.GetGradeByID(ctx, grade.ID); created != nil {
			out = s.mapGradeToDTO(created)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.invalidateGradeCache(ctx, classID)
	return out, nil
}

// buildGrade kiểm học viên thuộc lớp, tìm cột, kiểm khoảng điểm rồi dựng bản ghi điểm CHƯA ghi. Tách khỏi CreateGrade
// để BulkCreateGrades validate được cả lô trước khi ghi dòng nào.
func (s *GradeService) buildGrade(ctx context.Context, r repository.GradeRepositoryInterface, classID, gradedBy uuid.UUID, req dto.CreateGradeDTO) (*model.Grade, error) {
	studentID, err := uuid.Parse(req.StudentID)
	if err != nil {
		return nil, errors.New("invalid student_id")
	}
	if err := s.requireStudentInClass(ctx, classID, studentID); err != nil {
		return nil, err
	}
	// Service có thể được gọi không qua handler (không qua validate): thiếu score là lỗi, không phải điểm 0.
	if req.Score == nil {
		return nil, errors.New("score is required")
	}
	col, err := resolveColumnForNewGrade(ctx, r, classID, req.ColumnID, req.Title, req.GradeType)
	if err != nil {
		return nil, err
	}
	if col == nil && (req.Title == "" || req.GradeType == "") {
		return nil, errors.New("title and grade_type are required when column_id is absent")
	}

	grade := &model.Grade{
		StudentID: studentID,
		ClassID:   classID,
		GradeType: model.GradeType(req.GradeType),
		Title:     req.Title,
		Score:     decimal.NewFromFloat(*req.Score),
		MaxScore:  decimal.NewFromFloat(req.MaxScore),
		Weight:    decimal.NewFromFloat(1.0),
		GradedBy:  gradedBy,
		GradedAt:  time.Now(),
	}
	if req.Weight > 0 {
		grade.Weight = decimal.NewFromFloat(req.Weight)
	}
	if col != nil {
		applyColumnToGrade(grade, col)
	}
	// Kiểm theo max hiệu lực: max của cột khi điểm gắn cột, không thì max gửi kèm.
	if err := validateScoreRange(grade.Score, grade.MaxScore); err != nil {
		return nil, err
	}
	if req.Feedback != "" {
		grade.Feedback = &req.Feedback
	}
	if req.AssignmentID != "" {
		id, _ := uuid.Parse(req.AssignmentID)
		grade.AssignmentID = &id
	}
	if req.QuizID != "" {
		id, _ := uuid.Parse(req.QuizID)
		grade.QuizID = &id
	}
	if req.SessionID != "" {
		id, _ := uuid.Parse(req.SessionID)
		grade.SessionID = &id
	}
	return grade, nil
}

// BulkCreateGrades: validate cả lô rồi ghi bằng MỘT câu INSERT (nguyên tử). Dòng gắn cột mà học viên đã có điểm ở
// cột đó thì GHI ĐÈ điểm đang có (upsert theo uq_grades_student_column): lưu lại cả bảng điểm không tạo bộ thứ hai.
// Hai dòng cùng (học viên, cột) trong một lô là lỗi.
func (s *GradeService) BulkCreateGrades(ctx context.Context, classID, gradedBy uuid.UUID, req dto.BulkCreateGradesDTO) ([]dto.GradeResponseDTO, error) {
	var results []dto.GradeResponseDTO
	err := s.inGradeWriteTx(ctx, classID, gradedBy, func(r repository.GradeRepositoryInterface) error {
		grades := make([]model.Grade, 0, len(req.Grades))
		inLot := make(map[[2]uuid.UUID]bool)
		for i, gReq := range req.Grades {
			grade, err := s.buildGrade(ctx, r, classID, gradedBy, gReq)
			if err != nil {
				return fmt.Errorf("dòng %d: %w", i+1, err)
			}
			if grade.ColumnID != nil {
				key := [2]uuid.UUID{grade.StudentID, *grade.ColumnID}
				if inLot[key] {
					return fmt.Errorf("dòng %d: %w", i+1, ErrGradeAlreadyInColumn)
				}
				inLot[key] = true
			}
			grades = append(grades, *grade)
		}
		if err := r.UpsertGradesByColumn(ctx, grades); err != nil {
			return err
		}
		results = make([]dto.GradeResponseDTO, 0, len(grades))
		for i := range grades {
			// Nạp lại: dòng gắn cột có thể là dòng cũ vừa được ghi đè (id khác id vừa sinh).
			var loaded *model.Grade
			if grades[i].ColumnID != nil {
				loaded, _ = r.GetGradeByStudentAndColumn(ctx, grades[i].StudentID, *grades[i].ColumnID)
			} else {
				loaded, _ = r.GetGradeByID(ctx, grades[i].ID)
			}
			if loaded == nil {
				loaded = &grades[i]
			}
			results = append(results, *s.mapGradeToDTO(loaded))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.invalidateGradeCache(ctx, classID)
	return results, nil
}

func (s *GradeService) UpdateGrade(ctx context.Context, id, gradedBy uuid.UUID, req dto.UpdateGradeDTO) (*dto.GradeResponseDTO, error) {
	existing, err := s.repo.GetGradeByID(ctx, id)
	if err != nil || existing == nil {
		return nil, errors.New("grade not found")
	}
	var out *dto.GradeResponseDTO
	var published []model.Grade // điểm vừa chuyển sang đã chốt: báo học viên/phụ huynh sau khi commit
	err = s.inGradeWriteTx(ctx, existing.ClassID, gradedBy, func(r repository.GradeRepositoryInterface) error {
		grade, err := r.GetGradeByID(ctx, id) // đọc lại trong khoá
		if err != nil || grade == nil {
			return errors.New("grade not found")
		}
		wasFinal := grade.IsFinal
		if req.Score != nil {
			grade.Score = decimal.NewFromFloat(*req.Score)
			grade.AutoZeroAt = nil // giảng viên nhập điểm: không còn là điểm 0 tự động
		}
		if req.MaxScore != nil {
			grade.MaxScore = decimal.NewFromFloat(*req.MaxScore)
		}
		if req.Weight != nil {
			grade.Weight = decimal.NewFromFloat(*req.Weight)
		}
		// Điểm gắn cột: max/trọng số luôn theo cột HIỆN TẠI (không theo max lưu trên dòng điểm lúc nhập), nên đổi
		// max của cột 10 -> 20 rồi sửa điểm thành 15 là hợp lệ. column_id gửi kèm thì gắn/chuyển điểm sang cột đó.
		if err := applyCurrentColumn(ctx, r, grade, req.ColumnID); err != nil {
			return err
		}
		if req.Feedback != nil {
			grade.Feedback = req.Feedback
		}
		if req.IsFinal != nil {
			grade.IsFinal = *req.IsFinal
		}
		// Kiểm trên giá trị SAU khi áp thay đổi: chỉ sửa max_score xuống thấp hơn điểm đang có cũng phải bị chặn.
		if err := validateScoreRange(grade.Score, grade.MaxScore); err != nil {
			return err
		}
		grade.GradedBy = gradedBy
		grade.GradedAt = time.Now()
		if err := r.UpdateGrade(ctx, grade); err != nil {
			return err
		}
		if !wasFinal && grade.IsFinal {
			published = append(published, *grade)
		}
		out = s.mapGradeToDTO(grade)
		// Nạp lại để Grader là người vừa chấm (grade.Grader đang giữ người chấm cũ).
		if updated, _ := r.GetGradeByID(ctx, grade.ID); updated != nil {
			out = s.mapGradeToDTO(updated)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.invalidateGradeCache(ctx, existing.ClassID)
	s.notifyGradesPublished(ctx, published)
	return out, nil
}

func (s *GradeService) DeleteGrade(ctx context.Context, id, actorUserID uuid.UUID) error {
	grade, err := s.repo.GetGradeByID(ctx, id)
	if err != nil || grade == nil {
		return errors.New("grade not found")
	}
	if err := s.inGradeWriteTx(ctx, grade.ClassID, actorUserID, func(r repository.GradeRepositoryInterface) error {
		return r.DeleteGrade(ctx, id)
	}); err != nil {
		return err
	}
	s.invalidateGradeCache(ctx, grade.ClassID)
	return nil
}

// validateFinalGradeOverride: điểm chữ 1-5 ký tự (cột varchar(5); trước đây chuỗi dài hơn rơi thành lỗi DB thô), GPA trong [0, 4]
// (thang của calculateGPA). Chuẩn hoá điểm chữ (bỏ khoảng trắng hai đầu) ngay trên req; chỉ toàn khoảng trắng coi như
// "" (bỏ sửa tay), cùng quy ước với chuỗi rỗng.
func validateFinalGradeOverride(req *dto.UpdateFinalGradeDTO) error {
	if req.LetterGrade != nil {
		letter := strings.TrimSpace(*req.LetterGrade)
		if letter == "" {
			req.LetterGrade, req.LetterGradeCleared = nil, true
		} else if utf8.RuneCountInString(letter) > 5 {
			return ErrFinalGradeOverrideInvalid
		} else {
			req.LetterGrade = &letter
		}
	}
	if req.GPA != nil && (*req.GPA < 0 || *req.GPA > 4 || math.IsNaN(*req.GPA)) {
		return ErrFinalGradeOverrideInvalid
	}
	return nil
}

// applyFinalGradeOverride: giá trị gửi lên là sửa tay (đặt cờ để tính lại/chốt không ghi đè); null/"" bỏ sửa tay và
// trả về giá trị tính từ weighted_average hiện có (học viên chưa có điểm tính được: để trống, như khi tính).
func (s *GradeService) applyFinalGradeOverride(fg *model.FinalGrade, req dto.UpdateFinalGradeDTO) {
	hasComputed := fg.Status == "passed" || fg.Status == "failed"
	switch {
	case req.LetterGrade != nil:
		fg.LetterGrade, fg.LetterGradeOverridden = req.LetterGrade, true
	case req.LetterGradeCleared:
		fg.LetterGrade, fg.LetterGradeOverridden = nil, false
		if hasComputed {
			letter := s.calculateLetterGrade(fg.WeightedAverage)
			fg.LetterGrade = &letter
		}
	}
	switch {
	case req.GPA != nil:
		gpa := decimal.NewFromFloat(*req.GPA)
		fg.GPA, fg.GPAOverridden = &gpa, true
	case req.GPACleared:
		fg.GPA, fg.GPAOverridden = nil, false
		if hasComputed {
			gpa := s.calculateGPA(fg.WeightedAverage)
			fg.GPA = &gpa
		}
	}
}

func (s *GradeService) UpdateFinalGrade(ctx context.Context, classID, id, actorUserID uuid.UUID, req dto.UpdateFinalGradeDTO) (*dto.FinalGradeResponseDTO, error) {
	if err := validateFinalGradeOverride(&req); err != nil {
		return nil, err
	}
	var out *dto.FinalGradeResponseDTO
	err := s.inGradeWriteTx(ctx, classID, actorUserID, func(r repository.GradeRepositoryInterface) error {
		fg, err := r.GetFinalGradeByID(ctx, id)
		if err != nil || fg == nil {
			return errors.New("final grade not found")
		}
		if fg.ClassID != classID {
			return errors.New("final grade does not belong to this class")
		}
		s.applyFinalGradeOverride(fg, req)
		if req.Notes != nil {
			fg.Notes = req.Notes
		}
		if err := r.UpdateFinalGrade(ctx, fg); err != nil {
			return err
		}
		out = s.mapFinalGradeToDTO(fg)
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.invalidateGradeCache(ctx, classID)
	return out, nil
}
