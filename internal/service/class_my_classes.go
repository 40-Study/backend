package service

import (
	"context"
	"log"
	"sort"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// GetMyClasses: GET /classes/me. Gồm lớp người gọi được phân công (teacher_classes) và lớp người đó chỉ dạy thay một buổi
// mà cửa sổ truy cập của buổi ĐANG MỞ (cùng luật substituteWindowOpen với GET /classes/:id), nên mọi dòng đều mở được
// trang chi tiết và danh sách không lộ lớp mà chi tiết còn giấu. Buổi dạy thay sắp tới vẫn hiện qua /me/timetable.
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
	// Một thứ tự cho cả danh sách: mới tạo trước, như GetClassesByTeacher (lớp dạy thay không dồn xuống cuối).
	sort.SliceStable(classes, func(i, j int) bool { return classes[i].CreatedAt.After(classes[j].CreatedAt) })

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
		managesOrg := s.orgManagesClassCached(ctx, teacherID, c, f, orgManaged)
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
// Lỗi tra vai tổ chức: coi là không quản trị (đóng khi lỗi) và ghi log, như GET /classes/:id (lỗi kiểm quyền -> cờ tắt),
// thay vì làm hỏng cả danh sách.
func (s *ClassService) orgManagesClassCached(ctx context.Context, userID uuid.UUID, c *model.Class, f repository.ClassAccessFacts, cache map[uuid.UUID]bool) bool {
	if s.authz == nil || c.OrganizationID == nil || !f.OrgLive {
		return false
	}
	orgID := *c.OrganizationID
	if v, ok := cache[orgID]; ok {
		return v
	}
	ok, err := s.authz.HasOrgRolePermission(ctx, userID, orgID, orgClassManagePermission)
	if err != nil {
		log.Printf("[CLASSES-ME] tra vai tổ chức %s của %s lỗi (tắt cờ quản trị tổ chức): %v", orgID, userID, err)
		ok = false
	}
	cache[orgID] = ok
	return ok
}

// substituteOnlyClasses: lớp (không thuộc teacher_classes của userID) có ít nhất một buổi userID dạy thay mà cửa sổ truy
// cập đang mở tại now (substituteWindowOpen, đúng luật hasOpenSubstituteInClass của GET /classes/:id). Buổi chưa tới
// cửa sổ hoặc đã qua cửa sổ không kéo lớp vào danh sách vì khi đó người dạy thay không xem được lớp (chi tiết trả 404).
func (s *ClassService) substituteOnlyClasses(ctx context.Context, userID uuid.UUID, now time.Time) ([]model.Class, error) {
	from, to := substituteQueryRange(now)
	sessions, err := s.classRepo.ListSubstituteOnlySessions(ctx, userID, from, to)
	if err != nil {
		return nil, err
	}
	seen := map[uuid.UUID]struct{}{}
	var ids []uuid.UUID
	for i := range sessions {
		sess := &sessions[i]
		if _, dup := seen[sess.ClassID]; dup || !substituteWindowOpen(sess, now) {
			continue
		}
		seen[sess.ClassID] = struct{}{}
		ids = append(ids, sess.ClassID)
	}
	return s.classRepo.GetByIDs(ctx, ids)
}
