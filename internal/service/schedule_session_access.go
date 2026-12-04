package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Quyền điểm danh của một buổi tách làm hai (SSOT: sessionAccess).
//
//   - ĐỌC: giảng viên chính, trợ giảng, người được chỉ định dạy thay đúng buổi này, admin hệ thống, chủ/quản trị tổ chức
//     của lớp, và người quản lý lớp không được phân công dạy (người tạo lớp, chủ khoá).
//   - GHI: giảng viên chính, người dạy thay của buổi đó, admin hệ thống và chủ/quản trị tổ chức của lớp. Ghi được cả sau
//     khi buổi kết thúc (bổ sung), nhưng không trước giờ bắt đầu (requireSessionStarted).
//
// Trợ giảng, người tạo lớp và chủ khoá chỉ xem: trước đây mọi người trong teacher_classes và mọi người
// quản lý lớp đều ghi được, không phân biệt vai. Người không có quan hệ nào nhận 403 kèm mã ổn định (không còn 404).
var (
	// ErrAttendanceReadForbidden: người gọi không có quan hệ nào với buổi (học viên, giảng viên lớp khác, ...).
	ErrAttendanceReadForbidden = apperr.ForbiddenCode("ATTENDANCE_READ_FORBIDDEN", "Bạn không có quyền xem điểm danh của buổi học này.")
	// ErrAttendanceWriteForbidden: người gọi xem được điểm danh nhưng không có quyền ghi.
	ErrAttendanceWriteForbidden = apperr.ForbiddenCode("ATTENDANCE_WRITE_FORBIDDEN", "Bạn chỉ có quyền xem điểm danh của buổi học này.")
)

// Vai của người gọi trên một buổi (dto.SessionViewerDTO.TeacherRole).
const (
	sessionRolePrimary    = "primary"
	sessionRoleAssistant  = "assistant"
	sessionRoleSubstitute = "substitute"
	sessionRoleAdmin      = "admin"
	sessionRoleManager    = "manager"
)

type sessionActorAccess struct {
	role     string
	canRead  bool
	canWrite bool
	// feeLocked: lớp khoá phí sàn, người gọi chỉ đọc nhờ vai tổ chức; ghi trả 403 PLATFORM_FEE_EXPIRED.
	feeLocked bool
}

func (a sessionActorAccess) viewer() *dto.SessionViewerDTO {
	return &dto.SessionViewerDTO{TeacherRole: a.role, CanReadAttendance: a.canRead, CanMarkAttendance: a.canWrite}
}

// sessionAccess tính quyền của actorID trên buổi. isAdmin là cờ admin hệ thống từ handler. Lỗi đọc dữ liệu trả lỗi (không
// bao giờ thành "cho phép").
func (s *ScheduleService) sessionAccess(ctx context.Context, session *model.ClassSession, actorID uuid.UUID, isAdmin bool) (sessionActorAccess, error) {
	base, err := s.classTeachingAccess(ctx, session.ClassID, actorID, isAdmin)
	if err != nil {
		return sessionActorAccess{}, err
	}
	return substituteAccess(base, session, actorID, time.Now()), nil
}

// substituteAccess: người được chỉ định dạy thay đúng buổi này có đủ quyền đọc/ghi điểm danh buổi đó (trừ admin giữ vai admin).
func substituteAccess(base sessionActorAccess, session *model.ClassSession, actorID uuid.UUID, now time.Time) sessionActorAccess {
	if base.feeLocked { // lớp khoá phí sàn: người dạy thay không được mở khoá ghi
		return base
	}
	if isActiveSubstitute(session, actorID, now) && base.role != sessionRoleAdmin {
		return sessionActorAccess{role: sessionRoleSubstitute, canRead: true, canWrite: true}
	}
	return base
}

// classTeachingAccess: quyền của actorID theo quan hệ với LỚP (chưa tính người dạy thay của từng buổi).
func (s *ScheduleService) classTeachingAccess(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool) (sessionActorAccess, error) {
	if isAdmin {
		return sessionActorAccess{role: sessionRoleAdmin, canRead: true, canWrite: true}, nil
	}
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil {
		return sessionActorAccess{}, fmt.Errorf("failed to load class: %w", err)
	}
	if class == nil {
		return sessionActorAccess{}, ErrClassNotFound
	}
	// GD0 B0b: quyền tổ chức trên lớp, đọc và ghi trong một lượt — quản lý lịch / lớp (orgScheduleWritePerms) đọc và ghi
	// điểm danh; chỉ xem lớp (orgScheduleReadPerms) thì chỉ đọc.
	orgRead, orgWrite, err := orgRights(ctx, s.classRepo, s.authz, actorID, class.OrganizationID, orgScheduleReadPerms, orgScheduleWritePerms)
	if err != nil {
		return sessionActorAccess{}, err
	}
	// Phí sàn: lớp của đối tác hết hạn -> giảng viên, trợ giảng, người dạy thay và người quản lý lớp không đọc / ghi điểm
	// danh, bất kể vai đang chọn trong token. Vai tổ chức có quyền đọc thì CHỈ ĐỌC (quyết định 04/12), ghi 403.
	if classPartnerLocked(ctx, classID) {
		if orgRead {
			return sessionActorAccess{role: sessionRoleManager, canRead: true, feeLocked: true}, nil
		}
		return sessionActorAccess{}, ErrPartnerFeeExpiredManage
	}
	role, err := s.repo.GetTeacherClassRole(ctx, classID, actorID)
	if err != nil {
		return sessionActorAccess{}, fmt.Errorf("load teacher role: %w", err)
	}
	if role == sessionRolePrimary {
		return sessionActorAccess{role: sessionRolePrimary, canRead: true, canWrite: true}, nil
	}
	// Quyền ghi của tổ chức xét TRƯỚC vai trợ giảng: trợ giảng đồng thời quản lý lịch của tổ chức thì ghi được.
	if orgWrite {
		return sessionActorAccess{role: sessionRoleManager, canRead: true, canWrite: true}, nil
	}
	if role != "" {
		return sessionActorAccess{role: sessionRoleAssistant, canRead: true}, nil
	}
	if orgRead {
		return sessionActorAccess{role: sessionRoleManager, canRead: true}, nil
	}
	// Người tạo lớp hoặc chủ khoá chưa được phân công dạy: chỉ xem.
	manages, err := classTeacherOrInstructor(ctx, s.classRepo, s.courseRepo, actorID, class)
	if err != nil {
		return sessionActorAccess{}, err
	}
	if manages {
		return sessionActorAccess{role: sessionRoleManager, canRead: true}, nil
	}
	return sessionActorAccess{}, nil
}

// requireAttendanceAccess nạp buổi (404 khi không tồn tại) và kiểm quyền đọc hoặc ghi điểm danh. Ghi vào lớp đã lưu trữ 409.
func (s *ScheduleService) requireAttendanceAccess(ctx context.Context, sessionID, actorID uuid.UUID, isAdmin, write bool) (*model.ClassSession, error) {
	session, err := s.sessionClass(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	access, err := s.sessionAccess(ctx, session, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	if !access.canRead {
		return nil, ErrAttendanceReadForbidden
	}
	if write {
		if access.feeLocked {
			return nil, ErrPartnerFeeExpiredManage
		}
		if !access.canWrite {
			return nil, ErrAttendanceWriteForbidden
		}
		if err := ensureClassWritable(ctx, s.classRepo, session.ClassID); err != nil {
			return nil, err
		}
	}
	return session, nil
}

// archivedAdjusted: lớp đã lưu trữ chỉ đọc nên can_mark_attendance=false (khớp 409 CLASS_ARCHIVED của thao tác ghi).
func (a sessionActorAccess) archivedAdjusted(archived bool) sessionActorAccess {
	if archived {
		a.canWrite = false
	}
	return a
}

func (s *ScheduleService) classArchived(ctx context.Context, classID uuid.UUID) (bool, error) {
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil {
		return false, fmt.Errorf("failed to load class: %w", err)
	}
	return class != nil && class.Status == classStatusArchived, nil
}
