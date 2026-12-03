package service

// grade_column_link.go: điểm gắn chặt vào cột điểm (grades.column_id) và khoá sổ điểm sau khi chốt.
//
// Trước đây điểm không có column_id: client nối điểm với cột theo title + grade_type, nên đổi tên cột làm mọi
// điểm thành "Chưa nhập", nhập lại tạo bộ điểm thứ hai và tổng kết cộng cả hai. Giờ:
//   - Tạo điểm có column_id: tên/loại/max/trọng số lấy theo cột.
//   - Client cũ chỉ gửi title + grade_type: nối vào cột còn sống cùng tên + loại (đúng một cột); nhiều cột trùng
//     thì từ chối (ErrGradeColumnAmbiguous), không cột nào thì là điểm rời như cũ (column_id NULL).
//   - Mỗi học viên chỉ có một điểm mỗi cột (ErrGradeAlreadyInColumn); sửa điểm thì dùng PUT /grades/:id.
//   - Sửa cột đồng bộ title/grade_type/max_score/weight sang các điểm gắn cột.

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
)

var (
	// ErrGradesFinalized: điểm tổng kết của lớp đã chốt, không sửa điểm/cột/tổng kết được nữa (409).
	ErrGradesFinalized = errors.New("grades of this class are finalized and can no longer be changed")
	// ErrGradeColumnNotFound: column_id không phải cột còn sống của lớp này (400).
	ErrGradeColumnNotFound = errors.New("grade column not found in this class")
	// ErrGradeColumnAmbiguous: client cũ gửi title + grade_type khớp nhiều cột; phải gửi column_id (400).
	ErrGradeColumnAmbiguous = errors.New("several grade columns match this title and grade_type; send column_id")
	// ErrGradeAlreadyInColumn: học viên đã có điểm ở cột này; sửa điểm đó thay vì tạo điểm thứ hai (409).
	ErrGradeAlreadyInColumn = errors.New("student already has a grade in this column; update it instead")
	// ErrGradeColumnMaxBelowScores: hạ max_score của cột xuống dưới điểm đã nhập (400).
	ErrGradeColumnMaxBelowScores = errors.New("max_score is lower than an existing grade in this column")
)

// Mã lỗi máy đọc được cho client (trường "code" của body lỗi).
const (
	GradesFinalizedCode           = "GRADES_FINALIZED"
	GradeColumnNotFoundCode       = "GRADE_COLUMN_NOT_FOUND"
	GradeColumnAmbiguousCode      = "GRADE_COLUMN_AMBIGUOUS"
	GradeAlreadyInColumnCode      = "GRADE_ALREADY_IN_COLUMN"
	GradeColumnMaxBelowScoresCode = "GRADE_COLUMN_MAX_BELOW_SCORES"
)

// requireGradesNotFinalized chặn mọi thao tác ghi lên điểm, cột và tổng kết sau khi lớp đã chốt điểm.
func (s *GradeService) requireGradesNotFinalized(ctx context.Context, classID uuid.UUID) error {
	locked, err := s.repo.IsClassGradesFinalized(ctx, classID)
	if err != nil {
		return err
	}
	if locked {
		return ErrGradesFinalized
	}
	return nil
}

// requireGradeWritable = quyền chấm + lớp chưa lưu trữ + chưa chốt điểm. Dùng cho mọi thao tác ghi điểm/cột.
func (s *GradeService) requireGradeWritable(ctx context.Context, classID, userID uuid.UUID) error {
	if err := s.requireClassGraderWritable(ctx, classID, userID); err != nil {
		return err
	}
	return s.requireGradesNotFinalized(ctx, classID)
}

// columnOfClass nạp cột còn sống theo id và kiểm cột thuộc lớp.
func (s *GradeService) columnOfClass(ctx context.Context, classID uuid.UUID, rawID string) (*model.GradeColumn, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return nil, errors.New("invalid column_id")
	}
	col, err := s.repo.GetGradeColumnByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if col == nil || col.ClassID != classID {
		return nil, ErrGradeColumnNotFound
	}
	return col, nil
}

// resolveColumnForNewGrade tìm cột cho điểm sắp tạo: theo column_id nếu có, không thì theo title + grade_type
// (client cũ). Trả nil khi không có cột nào khớp (điểm rời).
func (s *GradeService) resolveColumnForNewGrade(ctx context.Context, classID uuid.UUID, columnID, title, gradeType string) (*model.GradeColumn, error) {
	if columnID != "" {
		return s.columnOfClass(ctx, classID, columnID)
	}
	cols, err := s.repo.FindLiveGradeColumnsByNameAndType(ctx, classID, title, model.GradeType(gradeType))
	if err != nil {
		return nil, err
	}
	switch len(cols) {
	case 0:
		return nil, nil
	case 1:
		return &cols[0], nil
	default:
		return nil, ErrGradeColumnAmbiguous
	}
}

// requireNoGradeInColumn: mỗi học viên một điểm mỗi cột.
func (s *GradeService) requireNoGradeInColumn(ctx context.Context, studentID, columnID uuid.UUID, excludeGradeID *uuid.UUID) error {
	exists, err := s.repo.GradeExistsForStudentInColumn(ctx, studentID, columnID, excludeGradeID)
	if err != nil {
		return err
	}
	if exists {
		return ErrGradeAlreadyInColumn
	}
	return nil
}

// applyColumnToGrade: điểm gắn cột lấy tên/loại/max/trọng số theo cột.
func applyColumnToGrade(g *model.Grade, col *model.GradeColumn) {
	g.ColumnID = &col.ID
	g.Title = col.Name
	g.GradeType = col.GradeType
	g.MaxScore = col.MaxScore
	g.Weight = col.Weight
}

// requireColumnMaxCoversScores: không hạ max_score của cột xuống dưới điểm đã nhập trong cột.
func (s *GradeService) requireColumnMaxCoversScores(ctx context.Context, columnID uuid.UUID, newMax decimal.Decimal) error {
	if !newMax.IsPositive() {
		return ErrGradeScoreOutOfRange
	}
	top, err := s.repo.MaxScoreInColumn(ctx, columnID)
	if err != nil {
		return err
	}
	if top != nil && decimal.NewFromFloat(*top).GreaterThan(newMax) {
		return ErrGradeColumnMaxBelowScores
	}
	return nil
}

// applyCurrentColumn (PUT /grades/:id): gắn/chuyển điểm sang rawColumnID nếu có, rồi với điểm gắn cột thì lấy
// tên/loại/max/trọng số theo cột HIỆN TẠI. Điểm rời giữ max/weight của chính nó.
func (s *GradeService) applyCurrentColumn(ctx context.Context, g *model.Grade, rawColumnID *string) error {
	var col *model.GradeColumn
	var err error
	switch {
	case rawColumnID != nil && *rawColumnID != "":
		if col, err = s.columnOfClass(ctx, g.ClassID, *rawColumnID); err != nil {
			return err
		}
		if g.ColumnID == nil || *g.ColumnID != col.ID {
			if err := s.requireNoGradeInColumn(ctx, g.StudentID, col.ID, &g.ID); err != nil {
				return err
			}
		}
	case g.ColumnID != nil:
		if col, err = s.repo.GetGradeColumnByID(ctx, *g.ColumnID); err != nil {
			return err
		}
	}
	if col != nil {
		applyColumnToGrade(g, col)
	}
	return nil
}
