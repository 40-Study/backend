package service

import (
	"context"
	"errors"
	"math"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type GradeServiceInterface interface {
	// GradeColumn
	CreateGradeColumn(ctx context.Context, classID, actorUserID uuid.UUID, req dto.CreateGradeColumnDTO) (*dto.GradeColumnResponseDTO, error)
	GetGradeColumns(ctx context.Context, classID, actorUserID uuid.UUID) ([]dto.GradeColumnResponseDTO, error)
	UpdateGradeColumn(ctx context.Context, classID, id, actorUserID uuid.UUID, req dto.UpdateGradeColumnDTO) (*dto.GradeColumnResponseDTO, error)
	DeleteGradeColumn(ctx context.Context, classID, id, actorUserID uuid.UUID) error
	ReorderGradeColumns(ctx context.Context, classID, actorUserID uuid.UUID, req dto.ReorderGradeColumnsDTO) error

	// Grade
	CreateGrade(ctx context.Context, classID, gradedBy uuid.UUID, req dto.CreateGradeDTO) (*dto.GradeResponseDTO, error)
	GetGradesByClass(ctx context.Context, classID, actorUserID uuid.UUID) (*dto.GradeBookDTO, error)
	GetStudentGrades(ctx context.Context, classID, studentID, requesterID uuid.UUID) ([]dto.GradeResponseDTO, error)
	UpdateGrade(ctx context.Context, id, gradedBy uuid.UUID, req dto.UpdateGradeDTO) (*dto.GradeResponseDTO, error)
	DeleteGrade(ctx context.Context, id, actorUserID uuid.UUID) error
	BulkCreateGrades(ctx context.Context, classID, gradedBy uuid.UUID, req dto.BulkCreateGradesDTO) ([]dto.GradeResponseDTO, error)

	// FinalGrade
	CalculateFinalGrades(ctx context.Context, classID, actorUserID uuid.UUID) ([]dto.FinalGradeResponseDTO, error)
	GetFinalGrades(ctx context.Context, classID, actorUserID uuid.UUID) ([]dto.FinalGradeResponseDTO, error)
	UpdateFinalGrade(ctx context.Context, classID, id, actorUserID uuid.UUID, req dto.UpdateFinalGradeDTO) (*dto.FinalGradeResponseDTO, error)
	FinalizeFinalGrades(ctx context.Context, classID, userID uuid.UUID) error

	// My grades
	GetMyGrades(ctx context.Context, studentID uuid.UUID) ([]dto.GradeResponseDTO, error)
	GetMyGradesByClass(ctx context.Context, studentID, classID uuid.UUID) ([]dto.GradeResponseDTO, error)
}

// ErrNotClassTeacher: C-13 (audit 260909) — trước đây CreateGrade/UpdateGrade/DeleteGrade
// chỉ dùng user_id để ghi GradedBy, không kiểm tra người gọi có thực sự dạy lớp đó không.
var ErrNotClassTeacher = errors.New("forbidden: not the teacher of this class")

// ErrGradeScoreOutOfRange: điểm phải nằm trong [0, max_score]. Trước đây điểm 15/10 vẫn được ghi, kéo điểm
// trung bình có trọng số của cả lớp lên theo.
var ErrGradeScoreOutOfRange = errors.New("score must be between 0 and max_score")

func validateScoreRange(score, maxScore decimal.Decimal) error {
	if score.IsNegative() || !maxScore.IsPositive() || score.GreaterThan(maxScore) {
		return ErrGradeScoreOutOfRange
	}
	return nil
}

type GradeService struct {
	repo       repository.GradeRepositoryInterface
	classRepo  repository.ClassRepositoryInterface
	courseRepo repository.CourseRepositoryInterface
	authz      ClassAuthorizer
	redis      *redis.Client
	publisher  gradePublishNotifier
}

// authz có thể nil (test, hoặc môi trường không có PermissionChecker): khi đó không ai được nâng quyền
// ngoài người quản lý lớp theo dữ liệu lớp/khoá.
func NewGradeService(repo repository.GradeRepositoryInterface, classRepo repository.ClassRepositoryInterface, courseRepo repository.CourseRepositoryInterface, authz ClassAuthorizer, redis *redis.Client) *GradeService {
	return &GradeService{repo: repo, classRepo: classRepo, courseRepo: courseRepo, authz: authz, redis: redis}
}

// requireClassGrader: ai được chấm điểm và quản bảng điểm của lớp — xem ensureClassGrade (giảng viên lớp,
// người tạo lớp, instructor khoá, admin hệ thống, chủ/quản trị tổ chức của lớp). Trước đây chỉ tra
// teacher_classes nên chủ khoá, người tạo lớp và chủ tổ chức đều bị chặn (rà soát phân quyền, câu hỏi 7).
func (s *GradeService) requireClassGrader(ctx context.Context, classID, userID uuid.UUID) error {
	return ensureClassGrade(ctx, s.classRepo, s.courseRepo, s.authz, userID, classID)
}

// requireClassGraderWritable: requireClassGrader rồi lớp chưa lưu trữ. Dùng cho thao tác GHI điểm (tạo/sửa/xoá cột,
// điểm, tính và chốt điểm tổng kết); đọc bảng điểm dùng requireClassGrader trần nên lớp lưu trữ vẫn xem được.
func (s *GradeService) requireClassGraderWritable(ctx context.Context, classID, userID uuid.UUID) error {
	if err := s.requireClassGrader(ctx, classID, userID); err != nil {
		return err
	}
	return ensureClassWritable(ctx, s.classRepo, classID)
}

// requireStudentInClass (lane P): điểm chỉ ghi được cho học viên đang học lớp đó. Trước đây giảng viên
// của lớp ghi điểm cho student_id bất kỳ, và điểm hiện ra trong bảng điểm cá nhân (GetMyGrades) của
// người không hề thuộc lớp. Dùng ErrStudentNotInClass như điểm danh lớp (attendance_service.go).
func (s *GradeService) requireStudentInClass(ctx context.Context, classID, studentID uuid.UUID) error {
	in, err := s.classRepo.StudentClassExists(ctx, classID, studentID)
	if err != nil {
		return err
	}
	if !in {
		return ErrStudentNotInClass
	}
	return nil
}

// gradeBookCachePrefix: khoá cache sổ điểm cũ. Sổ điểm không còn được cache (xem GetGradesByClass) nhưng vẫn xoá
// khoá này khi ghi để bản cache còn sót trên Redis của bản trước không được phục vụ.
const gradeBookCachePrefix = "gradebook:class:"

func (s *GradeService) invalidateGradeCache(ctx context.Context, classID uuid.UUID) {
	if s.redis != nil {
		s.redis.Del(ctx, gradeBookCachePrefix+classID.String())
	}
}

// ============================================================================
// FINAL GRADE
// ============================================================================

// GetFinalGrades (H-04 residual, review vòng 1): TRƯỚC ĐÂY không kiểm actorUserID -> rò rỉ
// điểm tổng kết toàn lớp cho bất kỳ user nào đã đăng nhập. Cùng lỗ hổng như GetGradeColumns.
func (s *GradeService) GetFinalGrades(ctx context.Context, classID, actorUserID uuid.UUID) ([]dto.FinalGradeResponseDTO, error) {
	if err := s.requireClassGrader(ctx, classID, actorUserID); err != nil {
		return nil, err
	}
	fgs, err := s.repo.GetFinalGradesByClassID(ctx, classID)
	if err != nil {
		return nil, err
	}
	members, err := s.repo.GetActiveClassStudents(ctx, classID)
	if err != nil {
		return nil, err
	}
	active := make(map[uuid.UUID]bool, len(members))
	for _, m := range members {
		active[m.ID] = true
	}

	// Chỉ học viên đang học, khớp với kết quả tính/chốt: dòng cũ của người đã rời lớp vẫn nằm trong DB (không xoá dữ
	// liệu giảng viên) nhưng không thuộc bảng xếp hạng của lớp.
	result := make([]dto.FinalGradeResponseDTO, 0, len(fgs))
	for i := range fgs {
		if active[fgs[i].StudentID] {
			result = append(result, *s.mapFinalGradeToDTO(&fgs[i]))
		}
	}
	return result, nil
}

func (s *GradeService) GetMyGrades(ctx context.Context, studentID uuid.UUID) ([]dto.GradeResponseDTO, error) {
	grades, err := s.repo.GetFinalGradesByStudentID(ctx, studentID)
	if err != nil {
		return nil, err
	}

	result := make([]dto.GradeResponseDTO, len(grades))
	for i, g := range grades {
		result[i] = *s.mapGradeToDTO(&g)
	}
	return result, nil
}

func (s *GradeService) GetMyGradesByClass(ctx context.Context, studentID, classID uuid.UUID) ([]dto.GradeResponseDTO, error) {
	return s.GetStudentGrades(ctx, classID, studentID, studentID)
}

// ============================================================================
// HELPERS
// ============================================================================

func (s *GradeService) calculateLetterGrade(avg decimal.Decimal) string {
	f, _ := avg.Float64()
	switch {
	case f >= 9.0:
		return "A+"
	case f >= 8.5:
		return "A"
	case f >= 8.0:
		return "B+"
	case f >= 7.0:
		return "B"
	case f >= 6.5:
		return "C+"
	case f >= 5.5:
		return "C"
	case f >= 5.0:
		return "D+"
	case f >= 4.0:
		return "D"
	default:
		return "F"
	}
}

func (s *GradeService) calculateGPA(avg decimal.Decimal) decimal.Decimal {
	f, _ := avg.Float64()
	gpa := f / 10.0 * 4.0
	gpa = math.Round(gpa*100) / 100
	return decimal.NewFromFloat(gpa)
}

// ============================================================================
// MAPPERS
// ============================================================================

// graderDisplayName: tên hiển thị của người chấm (họ tên, không có thì username). Rỗng khi Grader chưa
// được Preload — không bịa tên.
func graderDisplayName(u *model.User) string {
	if u == nil || u.ID == uuid.Nil {
		return ""
	}
	if u.FullName != nil && *u.FullName != "" {
		return *u.FullName
	}
	return u.UserName
}

func (s *GradeService) mapColumnToDTO(col *model.GradeColumn) *dto.GradeColumnResponseDTO {
	return &dto.GradeColumnResponseDTO{
		ID:           col.ID,
		ClassID:      col.ClassID,
		Name:         col.Name,
		GradeType:    string(col.GradeType),
		Weight:       col.Weight,
		MaxScore:     col.MaxScore,
		DisplayOrder: col.DisplayOrder,
		IsRequired:   col.IsRequired,
	}
}

func (s *GradeService) mapGradeToDTO(g *model.Grade) *dto.GradeResponseDTO {
	name := ""
	if g.Student.FullName != nil {
		name = *g.Student.FullName
	} else {
		name = g.Student.UserName
	}

	return &dto.GradeResponseDTO{
		GradedByName: graderDisplayName(&g.Grader),
		ID:           g.ID,
		StudentID:    g.StudentID,
		StudentName:  name,
		ClassID:      g.ClassID,
		ClassName:    g.Class.Name,
		AssignmentID: g.AssignmentID,
		QuizID:       g.QuizID,
		SessionID:    g.SessionID,
		ColumnID:     g.ColumnID,
		GradeType:    string(g.GradeType),
		Title:        g.Title,
		Score:        g.Score,
		MaxScore:     g.MaxScore,
		Weight:       g.Weight,
		GradedBy:     g.GradedBy,
		GradedAt:     g.GradedAt,
		Feedback:     g.Feedback,
		IsFinal:      g.IsFinal,
	}
}

func (s *GradeService) mapFinalGradeToDTO(fg *model.FinalGrade) *dto.FinalGradeResponseDTO {
	name := ""
	if fg.Student.FullName != nil {
		name = *fg.Student.FullName
	} else {
		name = fg.Student.UserName
	}

	return &dto.FinalGradeResponseDTO{
		ID:              fg.ID,
		StudentID:       fg.StudentID,
		StudentName:     name,
		ClassID:         fg.ClassID,
		WeightedAverage: fg.WeightedAverage,
		LetterGrade:     fg.LetterGrade,
		GPA:             fg.GPA,
		Rank:            fg.Rank,
		Status:          fg.Status,
		Notes:           fg.Notes,
		CalculatedAt:    fg.CalculatedAt,
		FinalizedAt:     fg.FinalizedAt,

		LetterGradeOverridden: fg.LetterGradeOverridden,
		GPAOverridden:         fg.GPAOverridden,
	}
}
