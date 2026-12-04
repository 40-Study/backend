package service

// grade_column_link.go: điểm gắn chặt vào cột điểm (grades.column_id), khoá lớp khi ghi điểm và khoá sổ điểm sau khi
// chốt.
//
// Trước đây điểm không có column_id: client nối điểm với cột theo title + grade_type, nên đổi tên cột làm mọi
// điểm thành "Chưa nhập", nhập lại tạo bộ điểm thứ hai và tổng kết cộng cả hai. Giờ:
//   - Tạo điểm có column_id: tên/loại/max/trọng số lấy theo cột.
//   - Client cũ chỉ gửi title + grade_type: nối vào cột còn sống cùng tên + loại (đúng một cột); nhiều cột trùng
//     thì từ chối (ErrGradeColumnAmbiguous), không cột nào thì là điểm rời như cũ (column_id NULL).
//   - Mỗi học viên một điểm mỗi cột: unique index uq_grades_student_column ở DB; POST đơn lẻ trả 409
//     GRADE_ALREADY_IN_COLUMN, POST bulk thì ghi đè điểm đang có (upsert).
//   - Sửa cột đồng bộ title/grade_type/max_score/weight sang các điểm gắn cột.
//
// Mọi thao tác ghi điểm/cột/tổng kết và chốt điểm chạy trong inGradeWriteTx: một transaction khoá dòng lớp, kiểm
// "đã chốt" BÊN TRONG khoá rồi mới ghi, nên không có khe giữa kiểm và ghi.

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

var (
	// ErrGradesFinalized: điểm tổng kết của lớp đã chốt, không sửa điểm/cột/tổng kết được nữa (409).
	ErrGradesFinalized = errors.New("grades of this class are finalized and can no longer be changed")
	// ErrNoGradesToFinalize: chốt điểm khi chưa học viên nào có điểm tính được (409).
	ErrNoGradesToFinalize = errors.New("no student in this class has a grade to finalize")
	// ErrGradeColumnNotFound: column_id không phải cột còn sống của lớp này (400).
	ErrGradeColumnNotFound = errors.New("grade column not found in this class")
	// ErrGradeColumnAmbiguous: client cũ gửi title + grade_type khớp nhiều cột; phải gửi column_id (400).
	ErrGradeColumnAmbiguous = errors.New("several grade columns match this title and grade_type; send column_id")
	// ErrGradeAlreadyInColumn: học viên đã có điểm ở cột này; sửa điểm đó thay vì tạo điểm thứ hai (409).
	ErrGradeAlreadyInColumn = errors.New("student already has a grade in this column; update it instead")
	// ErrGradeColumnMaxBelowScores: hạ max_score của cột xuống dưới điểm đã nhập (400).
	ErrGradeColumnMaxBelowScores = errors.New("max_score is lower than an existing grade in this column")
	// ErrGradeColumnMaxChangeHasGrades: đổi max_score của cột đã có điểm mà không gửi force=true (409). Điểm đã
	// nhập GIỮ NGUYÊN số, nên 8 trên thang 10 sẽ thành 8 trên thang mới; giảng viên phải xác nhận.
	ErrGradeColumnMaxChangeHasGrades = errors.New("column already has grades; changing max_score keeps the entered scores as they are, resend with force=true to confirm")
	// ErrGradeColumnDeleteHasGrades: xoá cột đang có điểm (409). Xoá điểm trước, hoặc giữ cột.
	ErrGradeColumnDeleteHasGrades = errors.New("column has grades; delete or move them before deleting the column")
	// ErrGradeColumnWeightOutOfRange: trọng số cột là PHÂN SỐ trong (0, 1] (0.3 = 30%) (400). Gửi 30/70 trước đây tràn
	// cột decimal(5,4) và thành 500. Câu tiếng Việt vì web/mobile hiện thẳng cho giảng viên.
	ErrGradeColumnWeightOutOfRange = errors.New("Trọng số cột phải lớn hơn 0 và không quá 1 (vd 0.3 = 30%).")
	// ErrFinalGradeOverrideInvalid: sửa tay điểm tổng kết với điểm chữ dài quá 5 ký tự hoặc GPA ngoài [0, 4] (400).
	// Câu tiếng Việt vì web/mobile hiện thẳng cho giảng viên.
	ErrFinalGradeOverrideInvalid = errors.New("Điểm chữ phải có 1-5 ký tự và GPA phải trong khoảng 0-4.")
)

// Mã lỗi máy đọc được cho client (trường "code" của body lỗi).
const (
	GradesFinalizedCode           = "GRADES_FINALIZED"
	NoGradesToFinalizeCode        = "NO_GRADES_TO_FINALIZE"
	GradeColumnNotFoundCode       = "GRADE_COLUMN_NOT_FOUND"
	GradeColumnAmbiguousCode      = "GRADE_COLUMN_AMBIGUOUS"
	GradeAlreadyInColumnCode      = "GRADE_ALREADY_IN_COLUMN"
	GradeColumnMaxBelowScoresCode = "GRADE_COLUMN_MAX_BELOW_SCORES"
	GradeColumnHasGradesCode      = "GRADE_COLUMN_HAS_GRADES"
	GradeColumnWeightInvalidCode  = "GRADE_COLUMN_WEIGHT_INVALID"
	FinalGradeOverrideInvalidCode = "FINAL_GRADE_OVERRIDE_INVALID"
)

// inGradeWriteTx: quyền chấm + lớp chưa lưu trữ (ngoài transaction), rồi fn chạy trong transaction đã khoá dòng
// lớp, sau khi kiểm lớp chưa chốt điểm bên trong khoá. fn nhận repository gắn transaction.
func (s *GradeService) inGradeWriteTx(ctx context.Context, classID, userID uuid.UUID, fn func(r repository.GradeRepositoryInterface) error) error {
	return s.inGradeWriteTxOrg(ctx, classID, userID, orgClassWritePerms, fn)
}

// inGradeWriteTxOrg: inGradeWriteTx với tập quyền tổ chức của thao tác (chốt điểm / điểm 0 của bài tập:
// orgAssignmentGradePerms, khớp can_write của trang quản lý bài tập).
func (s *GradeService) inGradeWriteTxOrg(ctx context.Context, classID, userID uuid.UUID, orgPerms []string, fn func(r repository.GradeRepositoryInterface) error) error {
	if err := ensureClassGradeOrg(ctx, s.classRepo, s.courseRepo, s.authz, userID, classID, orgPerms); err != nil {
		return err
	}
	if err := ensureClassWritable(ctx, s.classRepo, classID); err != nil {
		return err
	}
	err := s.repo.WithClassLock(ctx, classID, func(r repository.GradeRepositoryInterface) error {
		locked, err := r.IsClassGradesFinalized(ctx, classID)
		if err != nil {
			return err
		}
		if locked {
			return ErrGradesFinalized
		}
		return fn(r)
	})
	if repository.IsDuplicateKey(err) {
		return ErrGradeAlreadyInColumn // chỉ uq_grades_student_column có thể trùng trên bảng grades
	}
	return err
}

// columnOfClass nạp cột còn sống theo id và kiểm cột thuộc lớp.
func columnOfClass(ctx context.Context, r repository.GradeRepositoryInterface, classID uuid.UUID, rawID string) (*model.GradeColumn, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return nil, errors.New("invalid column_id")
	}
	col, err := r.GetGradeColumnByID(ctx, id)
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
func resolveColumnForNewGrade(ctx context.Context, r repository.GradeRepositoryInterface, classID uuid.UUID, columnID, title, gradeType string) (*model.GradeColumn, error) {
	if columnID != "" {
		return columnOfClass(ctx, r, classID, columnID)
	}
	cols, err := r.FindLiveGradeColumnsByNameAndType(ctx, classID, title, model.GradeType(gradeType))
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

// requireNoGradeInColumn: mỗi học viên một điểm mỗi cột (unique index là chốt chặn cuối).
func requireNoGradeInColumn(ctx context.Context, r repository.GradeRepositoryInterface, studentID, columnID uuid.UUID, excludeGradeID *uuid.UUID) error {
	exists, err := r.GradeExistsForStudentInColumn(ctx, studentID, columnID, excludeGradeID)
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

// requireColumnMaxChangeAllowed: đổi max_score của cột. Cột chưa có điểm: đổi tự do. Cột đã có điểm: phải gửi
// force=true (điểm đã nhập giữ nguyên số, không quy đổi), và không bao giờ được hạ xuống dưới điểm đã nhập.
func requireColumnMaxChangeAllowed(ctx context.Context, r repository.GradeRepositoryInterface, col *model.GradeColumn, newMax decimal.Decimal, force bool) error {
	if !newMax.IsPositive() {
		return ErrGradeScoreOutOfRange
	}
	if newMax.Equal(col.MaxScore) {
		return nil
	}
	top, err := r.MaxScoreInColumn(ctx, col.ID)
	if err != nil || top == nil {
		return err
	}
	if decimal.NewFromFloat(*top).GreaterThan(newMax) {
		return ErrGradeColumnMaxBelowScores
	}
	if !force {
		return ErrGradeColumnMaxChangeHasGrades
	}
	return nil
}

// applyCurrentColumn (PUT /grades/:id): gắn/chuyển điểm sang rawColumnID nếu có, rồi với điểm gắn cột thì lấy
// tên/loại/max/trọng số theo cột HIỆN TẠI. Điểm rời giữ max/weight của chính nó.
func applyCurrentColumn(ctx context.Context, r repository.GradeRepositoryInterface, g *model.Grade, rawColumnID *string) error {
	var col *model.GradeColumn
	var err error
	switch {
	case rawColumnID != nil && *rawColumnID != "":
		if col, err = columnOfClass(ctx, r, g.ClassID, *rawColumnID); err != nil {
			return err
		}
		if g.ColumnID == nil || *g.ColumnID != col.ID {
			if err := requireNoGradeInColumn(ctx, r, g.StudentID, col.ID, &g.ID); err != nil {
				return err
			}
		}
	case g.ColumnID != nil:
		if col, err = r.GetGradeColumnByID(ctx, *g.ColumnID); err != nil {
			return err
		}
	}
	if col != nil {
		applyColumnToGrade(g, col)
	}
	return nil
}
