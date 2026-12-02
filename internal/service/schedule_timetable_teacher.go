package service

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// withSubstituteSessions thêm vào sessions các buổi giảng viên được chỉ định dạy thay (lớp không nằm trong teacher_classes
// của họ) trong [from, to], đã lọc theo nguồn lớp như các buổi khác và không trùng buổi đã có.
func (s *ScheduleService) withSubstituteSessions(ctx context.Context, userID uuid.UUID, sessions []model.ClassSession, from, to string, filter dto.TimetableOrgFilter) ([]model.ClassSession, error) {
	subs, err := s.repo.GetSubstituteSessionsByDateRange(ctx, userID, from, to)
	if err != nil || len(subs) == 0 {
		return sessions, err
	}
	classIDs := make([]uuid.UUID, 0, len(subs))
	for _, sub := range subs {
		classIDs = append(classIDs, sub.ClassID)
	}
	allowed, err := s.repo.FilterClassIDsByOrganization(ctx, classIDs, filter)
	if err != nil {
		return nil, err
	}
	allowedSet := make(map[uuid.UUID]struct{}, len(allowed))
	for _, id := range allowed {
		allowedSet[id] = struct{}{}
	}
	have := make(map[uuid.UUID]struct{}, len(sessions))
	for _, sess := range sessions {
		have[sess.ID] = struct{}{}
	}
	for _, sub := range subs {
		if _, ok := allowedSet[sub.ClassID]; !ok {
			continue
		}
		if _, dup := have[sub.ID]; !dup {
			sessions = append(sessions, sub)
		}
	}
	return sessions, nil
}

// finishTimetableEntries: phần bổ sung chung cho mọi đường dựng thời khoá biểu — thông tin lớp, và với giảng viên thì vai
// dạy + tiến độ điểm danh của từng buổi. Không đi qua cache vì vai và điểm danh đổi theo từng thao tác.
// Trả về danh sách mới (đã bỏ mục của lớp đã xoá); người gọi PHẢI dùng nó.
func (s *ScheduleService) finishTimetableEntries(ctx context.Context, userID uuid.UUID, isTeacher bool, entries []dto.TimetableEntryDTO) ([]dto.TimetableEntryDTO, error) {
	entries, err := annotateTimetableClassInfo(ctx, s.repo, entries)
	if err != nil {
		return nil, err
	}
	if !isTeacher {
		return entries, nil
	}
	roles, err := s.repo.GetTeacherClassRoles(ctx, userID)
	if err != nil {
		return nil, err
	}
	var sessionIDs []uuid.UUID
	for i := range entries {
		e := &entries[i]
		if e.SubstituteTeacherID != nil && *e.SubstituteTeacherID == userID {
			e.TeacherRole = sessionRoleSubstitute
		} else {
			e.TeacherRole = roles[e.ClassID]
		}
		if e.SessionID != nil {
			sessionIDs = append(sessionIDs, *e.SessionID)
		}
	}
	progress, err := s.repo.GetSessionAttendanceProgress(ctx, sessionIDs)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		e := &entries[i]
		if e.SessionID == nil {
			continue
		}
		p := progress[*e.SessionID]
		count, total, complete := p.AttendanceCount, p.StudentCount, p.StudentCount > 0 && p.AttendanceCount >= p.StudentCount
		e.AttendanceCount, e.StudentCount, e.AttendanceComplete = &count, &total, &complete
	}
	return entries, nil
}
