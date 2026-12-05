package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

// Mỗi lớp có đúng MỘT giảng viên chính (teacher_classes.role = 'primary'); các giảng viên còn lại là trợ giảng. Lớp cá nhân
// (organization_id NULL) chỉ được thêm trợ giảng: giảng viên chính của nó là người tạo lớp và không đổi được. Lớp tổ chức đổi
// giảng viên chính bằng ChangeTeacherRole (hoán vai trong một transaction). Luồng duyệt phân công của tổ chức chưa nằm ở đây.
var (
	// ErrPrimaryTeacherExists: gán thêm giảng viên chính khi lớp tổ chức đã có người. 409.
	ErrPrimaryTeacherExists = apperr.ConflictCode("PRIMARY_TEACHER_EXISTS", "Lớp đã có giảng viên chính. Hãy đổi giảng viên chính thay vì thêm một người nữa.")
	// ErrPersonalClassAssistantOnly: lớp cá nhân chỉ thêm được trợ giảng. 409.
	ErrPersonalClassAssistantOnly = apperr.ConflictCode("PERSONAL_CLASS_ASSISTANT_ONLY", "Lớp cá nhân chỉ thêm được trợ giảng, không đổi hay thêm giảng viên chính.")
	// ErrPrimaryTeacherRequired: hạ hoặc gỡ giảng viên chính khi lớp còn giảng viên khác, làm lớp không còn ai chính. 409.
	ErrPrimaryTeacherRequired = apperr.ConflictCode("PRIMARY_TEACHER_REQUIRED", "Lớp phải có một giảng viên chính. Hãy chọn giảng viên chính mới trước.")
)

// teacherRoleResolver cấp vai cho các giảng viên được thêm vào một lớp, theo thứ tự, nhớ lớp đã có giảng viên chính chưa.
type teacherRoleResolver struct {
	personal   bool
	hasPrimary bool
}

func (s *ClassService) newTeacherRoleResolver(ctx context.Context, classID uuid.UUID) (*teacherRoleResolver, error) {
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil {
		return nil, err
	}
	if class == nil {
		return nil, ErrClassNotFound
	}
	primary, err := s.classRepo.GetPrimaryTeacherID(ctx, classID)
	if err != nil {
		return nil, err
	}
	return &teacherRoleResolver{personal: class.OrganizationID == nil, hasPrimary: primary != nil}, nil
}

// resolve: vai rỗng = giảng viên chính nếu lớp chưa có, ngược lại trợ giảng (trước đây luôn là chính nên một lớp có nhiều
// giảng viên chính).
func (r *teacherRoleResolver) resolve(requested string) (string, error) {
	switch requested {
	case "":
		if r.hasPrimary {
			return repository.TeacherRoleAssistant, nil
		}
		r.hasPrimary = true
		return repository.TeacherRolePrimary, nil
	case repository.TeacherRoleAssistant:
		return repository.TeacherRoleAssistant, nil
	case repository.TeacherRolePrimary:
		if r.hasPrimary {
			if r.personal {
				return "", ErrPersonalClassAssistantOnly
			}
			return "", ErrPrimaryTeacherExists
		}
		r.hasPrimary = true
		return repository.TeacherRolePrimary, nil
	}
	return "", apperr.BadRequest("role must be primary or assistant")
}

// mapPrimaryUniqueViolation: hai request đồng thời cùng gán giảng viên chính, DB (unique index một giảng viên chính) từ chối
// bên sau -> cùng lỗi như kiểm ở service.
func mapPrimaryUniqueViolation(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "uq_teacher_classes_one_primary" {
		return ErrPrimaryTeacherExists
	}
	return err
}

// ChangeTeacherRole đổi vai của một giảng viên đã được gán vào lớp. Nâng một trợ giảng lên giảng viên chính thì giảng viên chính
// cũ thành trợ giảng, cùng một transaction. Hạ giảng viên chính xuống trợ giảng trực tiếp bị từ chối (lớp sẽ không còn ai chính).
func (s *ClassService) ChangeTeacherRole(ctx context.Context, classID, teacherID, actorUserID uuid.UUID, isAdmin bool, role string) (*dto.TeacherClassResponseDTO, error) {
	if err := s.ensureOwnerWritable(ctx, classID, actorUserID, isAdmin); err != nil {
		return nil, err
	}
	if err := s.ensureOrgClassStaffing(ctx, classID, actorUserID, isAdmin, role == repository.TeacherRolePrimary); err != nil {
		return nil, err
	}
	if role != repository.TeacherRolePrimary && role != repository.TeacherRoleAssistant {
		return nil, apperr.BadRequest("role must be primary or assistant")
	}
	current, err := s.classRepo.GetTeacherRole(ctx, classID, teacherID)
	if err != nil {
		return nil, err
	}
	if current == "" {
		return nil, errTeacherNotInClass
	}
	if current != role {
		if err := s.applyRoleChange(ctx, classID, teacherID, role); err != nil {
			return nil, err
		}
	}
	return s.teacherClassResponse(ctx, classID, teacherID)
}

var errTeacherNotInClass = apperr.NotFound("Giảng viên này chưa được gán vào lớp.")

// applyRoleChange: lớp cá nhân không đổi vai nào; lớp tổ chức nâng một trợ giảng lên giảng viên chính bằng hoán vai. Hạ giảng
// viên chính xuống trợ giảng chỉ được khi lớp còn một giảng viên chính khác (dữ liệu cũ có nhiều hơn một); không thì lớp sẽ không
// còn ai chính. Hạ người thừa trong lớp cá nhân cũng được, để dọn dữ liệu cũ.
func (s *ClassService) applyRoleChange(ctx context.Context, classID, teacherID uuid.UUID, newRole string) error {
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil {
		return err
	}
	if class == nil {
		return ErrClassNotFound
	}
	if newRole == repository.TeacherRoleAssistant {
		others, err := s.classRepo.CountOtherPrimaryTeachers(ctx, classID, teacherID)
		if err != nil {
			return err
		}
		if others == 0 {
			if class.OrganizationID == nil {
				return ErrPersonalClassAssistantOnly
			}
			return ErrPrimaryTeacherRequired
		}
		ok, err := s.classRepo.SetTeacherRole(ctx, classID, teacherID, repository.TeacherRoleAssistant)
		if err != nil {
			return err
		}
		if !ok {
			return errTeacherNotInClass
		}
		return nil
	}
	if class.OrganizationID == nil {
		return ErrPersonalClassAssistantOnly
	}
	if err := s.classRepo.SwapPrimaryTeacher(ctx, classID, teacherID); err != nil {
		if errors.Is(err, repository.ErrTeacherNotInClass) {
			return errTeacherNotInClass
		}
		return mapPrimaryUniqueViolation(err)
	}
	return nil
}

func (s *ClassService) teacherClassResponse(ctx context.Context, classID, teacherID uuid.UUID) (*dto.TeacherClassResponseDTO, error) {
	role, err := s.classRepo.GetTeacherRole(ctx, classID, teacherID)
	if err != nil {
		return nil, fmt.Errorf("load teacher role: %w", err)
	}
	return &dto.TeacherClassResponseDTO{TeacherID: teacherID, ClassID: classID, Role: role}, nil
}

// ensureTeacherRemovableRole: không gỡ giảng viên chính khi lớp còn giảng viên khác mà không còn ai chính (lớp sẽ không còn người
// chịu trách nhiệm); gỡ người duy nhất của lớp, hoặc gỡ một giảng viên chính thừa của dữ liệu cũ, vẫn được.
func (s *ClassService) ensureTeacherRemovableRole(ctx context.Context, classID, teacherID uuid.UUID) error {
	role, err := s.classRepo.GetTeacherRole(ctx, classID, teacherID)
	if err != nil {
		return err
	}
	if role != repository.TeacherRolePrimary {
		return nil
	}
	count, err := s.classRepo.GetTeacherCount(ctx, classID)
	if err != nil {
		return err
	}
	if count <= 1 {
		return nil
	}
	others, err := s.classRepo.CountOtherPrimaryTeachers(ctx, classID, teacherID)
	if err != nil {
		return err
	}
	if others == 0 {
		return ErrPrimaryTeacherRequired
	}
	return nil
}
