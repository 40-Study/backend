package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// GetMyClasses: GET /classes/me. Gồm lớp người gọi được phân công (teacher_classes) và lớp người đó chỉ dạy thay một buổi
// mà cửa sổ truy cập của buổi chưa đóng (đang mở hoặc sắp tới), để mọi buổi /me/timetable hiện ra đều có lớp tương ứng.
// Mỗi dòng có teacher_role và can_manage / can_assign_teachers tính theo lô (không N+1) bằng cùng luật với GET /classes/:id.
func (s *ClassService) GetMyClasses(ctx context.Context, teacherID uuid.UUID, isAdmin bool) ([]dto.ClassResponseDTO, error) {
	classes, err := s.classRepo.GetClassesByTeacher(ctx, teacherID)
	if err != nil {
		return nil, err
	}
	substituteClasses, err := s.substituteOnlyClasses(ctx, teacherID, time.Now())
	if err != nil {
		return nil, err
	}
	substituteIDs := make(map[uuid.UUID]struct{}, len(substituteClasses))
	for _, c := range substituteClasses {
		substituteIDs[c.ID] = struct{}{}
	}
	classes = append(classes, substituteClasses...)

	ids := make([]uuid.UUID, len(classes))
	for i := range classes {
		ids[i] = classes[i].ID
	}
	facts, err := s.classRepo.ClassAccessFactsForUser(ctx, teacherID, ids)
	if err != nil {
		return nil, err
	}
	locked := classesPartnerLocked(ctx, ids)
	orgManaged := map[uuid.UUID]bool{}

	result := make([]dto.ClassResponseDTO, len(classes))
	for i := range classes {
		c := &classes[i]
		f := facts[c.ID]
		out := s.toClassResponseDTO(ctx, c)
		if _, ok := substituteIDs[c.ID]; ok {
			out.TeacherRole = sessionRoleSubstitute
		} else if f.TeacherRole != nil {
			out.TeacherRole = *f.TeacherRole
		}
		managesOrg, err := s.orgManagesClassCached(ctx, teacherID, c, f, orgManaged)
		if err != nil {
			return nil, err
		}
		out.CanManage, out.CanAssignTeachers = myClassFlags(teacherID, isAdmin, c, f, locked[c.ID], managesOrg)
		result[i] = *out
	}
	return result, nil
}

// myClassFlags: cờ quyền của một dòng /classes/me từ dữ kiện đã đọc theo lô. Phải khớp từng nhánh với:
//   - CanManage = ensureClassManageWrite: admin hệ thống; hoặc lớp chưa khoá phí sàn và (người tạo lớp, giảng viên lớp,
//     instructor khoá, chủ/quản trị tổ chức của lớp).
//   - CanAssignTeachers = ensureOwner (classAccessAsAdmin + ensureClassOwner): admin hệ thống; hoặc lớp chưa khoá và
//     (chủ/quản trị tổ chức, người tạo lớp, instructor khoá). Giảng viên được gán (kể cả primary) không phải chủ lớp.
//
// Người chỉ dạy thay không thuộc teacher_classes nên không có quyền ghi nào nhờ việc dạy thay (quyền của họ chỉ là xem lớp
// và điểm danh buổi mình dạy trong cửa sổ truy cập); cờ của họ chỉ bật nếu họ có quyền theo luật khác ở trên.
func myClassFlags(userID uuid.UUID, isAdmin bool, c *model.Class, f repository.ClassAccessFacts, locked, managesOrg bool) (canManage, canAssign bool) {
	if isAdmin {
		return true, true
	}
	if locked {
		return false, false
	}
	creator := c.CreatedBy != nil && *c.CreatedBy == userID
	canManage = creator || f.TeacherRole != nil || f.CourseInstructor || managesOrg
	canAssign = creator || f.CourseInstructor || managesOrg
	return canManage, canAssign
}

// orgManagesClassCached: orgManagesClass dùng OrgLive đã đọc theo lô và nhớ kết quả theo tổ chức, nên số lần hỏi quyền
// tổ chức theo số tổ chức khác nhau, không theo số lớp. authz nil = không ai được nâng quyền (như orgManagesClass).
func (s *ClassService) orgManagesClassCached(ctx context.Context, userID uuid.UUID, c *model.Class, f repository.ClassAccessFacts, cache map[uuid.UUID]bool) (bool, error) {
	if s.authz == nil || c.OrganizationID == nil || !f.OrgLive {
		return false, nil
	}
	orgID := *c.OrganizationID
	if v, ok := cache[orgID]; ok {
		return v, nil
	}
	ok, err := s.authz.HasOrgRolePermission(ctx, userID, orgID, orgClassManagePermission)
	if err != nil {
		return false, fmt.Errorf("failed to verify organization role: %w", err)
	}
	cache[orgID] = ok
	return ok, nil
}

// substituteOnlyClasses: lớp (không thuộc teacher_classes của userID) có ít nhất một buổi userID dạy thay mà cửa sổ truy
// cập chưa đóng tại now: buổi chưa huỷ và now trước giờ kết thúc + substituteAccessGrace. Buổi đã qua cửa sổ không kéo
// lớp vào danh sách vì khi đó người dạy thay không còn xem được lớp (GET /classes/:id trả 404).
func (s *ClassService) substituteOnlyClasses(ctx context.Context, userID uuid.UUID, now time.Time) ([]model.Class, error) {
	from, _ := substituteQueryRange(now)
	sessions, err := s.classRepo.ListSubstituteSessionsSince(ctx, userID, from)
	if err != nil {
		return nil, err
	}
	seen := map[uuid.UUID]struct{}{}
	var ids []uuid.UUID
	for i := range sessions {
		sess := &sessions[i]
		if _, dup := seen[sess.ClassID]; dup || !substituteWindowNotClosed(sess, now) {
			continue
		}
		seen[sess.ClassID] = struct{}{}
		ids = append(ids, sess.ClassID)
	}
	return s.classRepo.GetByIDs(ctx, ids)
}

// substituteWindowNotClosed: buổi chưa huỷ và cửa sổ truy cập (substituteWindowOpen) đang mở hoặc chưa tới. Giờ hỏng thì
// coi như đã đóng (đóng khi lỗi, như substituteWindowOpen).
func substituteWindowNotClosed(sess *model.ClassSession, now time.Time) bool {
	if sess.Status == model.SessionCancelled {
		return false
	}
	end, err := sess.EndTime.On(sess.Date, sessionDayZone)
	if err != nil {
		return false
	}
	return now.Before(end.Add(substituteAccessGrace))
}
