package service

// grade_column_write_service.go: tạo/sửa/xoá/sắp xếp cột điểm. Mọi thao tác chạy trong inGradeWriteTx (khoá lớp,
// kiểm đã chốt bên trong khoá).

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func (s *GradeService) CreateGradeColumn(ctx context.Context, classID, actorUserID uuid.UUID, req dto.CreateGradeColumnDTO) (*dto.GradeColumnResponseDTO, error) {
	if !gradeColumnWeightValid(req.Weight) {
		return nil, ErrGradeColumnWeightOutOfRange
	}
	col := &model.GradeColumn{
		ClassID:      classID,
		Name:         req.Name,
		GradeType:    model.GradeType(req.GradeType),
		Weight:       decimal.NewFromFloat(req.Weight),
		MaxScore:     decimal.NewFromFloat(10.0),
		DisplayOrder: req.DisplayOrder,
		IsRequired:   true,
	}
	if req.MaxScore > 0 {
		col.MaxScore = decimal.NewFromFloat(req.MaxScore)
	}
	if req.IsRequired != nil {
		col.IsRequired = *req.IsRequired
	}
	if err := s.inGradeWriteTx(ctx, classID, actorUserID, func(r repository.GradeRepositoryInterface) error {
		return r.CreateGradeColumn(ctx, col)
	}); err != nil {
		return nil, err
	}
	s.invalidateGradeCache(ctx, classID)
	return s.mapColumnToDTO(col), nil
}

// UpdateGradeColumn: weight phải > 0. Đổi max_score của cột đã có điểm cần force=true (điểm đã nhập giữ nguyên số,
// không quy đổi theo thang mới) và không được hạ dưới điểm đã nhập. Tên/loại/max/trọng số đồng bộ sang điểm gắn cột.
func (s *GradeService) UpdateGradeColumn(ctx context.Context, classID, id, actorUserID uuid.UUID, req dto.UpdateGradeColumnDTO) (*dto.GradeColumnResponseDTO, error) {
	if req.Weight != nil && !gradeColumnWeightValid(*req.Weight) {
		return nil, ErrGradeColumnWeightOutOfRange
	}
	var col *model.GradeColumn
	err := s.inGradeWriteTx(ctx, classID, actorUserID, func(r repository.GradeRepositoryInterface) error {
		var err error
		if col, err = s.liveColumnOfClass(ctx, r, classID, id); err != nil {
			return err
		}
		if req.MaxScore != nil {
			newMax := decimal.NewFromFloat(*req.MaxScore)
			if err := requireColumnMaxChangeAllowed(ctx, r, col, newMax, req.Force); err != nil {
				return err
			}
			col.MaxScore = newMax
		}
		if req.Name != nil {
			col.Name = *req.Name
		}
		if req.GradeType != nil {
			col.GradeType = model.GradeType(*req.GradeType)
		}
		if req.Weight != nil {
			col.Weight = decimal.NewFromFloat(*req.Weight)
		}
		if req.DisplayOrder != nil {
			col.DisplayOrder = *req.DisplayOrder
		}
		if req.IsRequired != nil {
			col.IsRequired = *req.IsRequired
		}
		return r.UpdateGradeColumnAndLinkedGrades(ctx, col)
	})
	if err != nil {
		return nil, err
	}
	s.invalidateGradeCache(ctx, classID)
	return s.mapColumnToDTO(col), nil
}

// DeleteGradeColumn: cột đang có điểm thì không xoá được (409 GRADE_COLUMN_HAS_GRADES). Cột bị xoá mềm nên khoá
// ngoại ON DELETE SET NULL không chạy; trước đây điểm của cột đã xoá lặng lẽ rơi khỏi tổng kết.
func (s *GradeService) DeleteGradeColumn(ctx context.Context, classID, id, actorUserID uuid.UUID) error {
	err := s.inGradeWriteTx(ctx, classID, actorUserID, func(r repository.GradeRepositoryInterface) error {
		if _, err := s.liveColumnOfClass(ctx, r, classID, id); err != nil {
			return err
		}
		n, err := r.CountGradesInColumn(ctx, id)
		if err != nil {
			return err
		}
		if n > 0 {
			return ErrGradeColumnDeleteHasGrades
		}
		return r.DeleteGradeColumn(ctx, id)
	})
	if err != nil {
		return err
	}
	s.invalidateGradeCache(ctx, classID)
	return nil
}

func (s *GradeService) ReorderGradeColumns(ctx context.Context, classID, actorUserID uuid.UUID, req dto.ReorderGradeColumnsDTO) error {
	ids := make([]uuid.UUID, len(req.ColumnIDs))
	for i, idStr := range req.ColumnIDs {
		id, err := uuid.Parse(idStr)
		if err != nil {
			return errors.New("invalid column_id: " + idStr)
		}
		ids[i] = id
	}
	if err := s.inGradeWriteTx(ctx, classID, actorUserID, func(r repository.GradeRepositoryInterface) error {
		return r.ReorderGradeColumns(ctx, classID, ids)
	}); err != nil {
		return err
	}
	s.invalidateGradeCache(ctx, classID)
	return nil
}

// liveColumnOfClass: cột còn sống theo id, thuộc lớp. Giữ thông điệp lỗi cũ của route cột.
func (s *GradeService) liveColumnOfClass(ctx context.Context, r repository.GradeRepositoryInterface, classID, id uuid.UUID) (*model.GradeColumn, error) {
	col, err := r.GetGradeColumnByID(ctx, id)
	if err != nil || col == nil {
		return nil, errors.New("grade column not found")
	}
	if col.ClassID != classID {
		return nil, errors.New("column does not belong to this class")
	}
	return col, nil
}

// gradeColumnWeightValid: trọng số cột là phân số trong (0, 1].
func gradeColumnWeightValid(w float64) bool { return w > 0 && w <= 1 }
