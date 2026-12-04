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
// chưa qua cửa sổ truy cập, để mọi buổi /me/timetable có lớp tương ứng. Lớp dạy thay mà cửa sổ đang mở (cùng luật
// substituteWindowOpen với GET /classes/:id) là dòng đủ; cửa sổ chưa mở là dòng tối giản kèm access_opens_at (chi tiết lớp
// còn 404 tới lúc đó, nên dòng không lộ mô tả, ngày, sĩ số). Mỗi dòng có teacher_role và can_manage / can_assign_teachers
// tính theo lô (không N+1) bằng cùng luật với GET /classes/:id. Thứ tự: mới tạo trước.
func (s *ClassService) GetMyClasses(ctx context.Context, teacherID uuid.UUID, isAdmin bool) ([]dto.ClassResponseDTO, error) {
	classes, err := s.classRepo.GetClassesByTeacher(ctx, teacherID)
	if err != nil {
		return nil, err
	}
	substituteClasses, opensAt, err := s.substituteOnlyClasses(ctx, teacherID, time.Now())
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
		if at, pending := opensAt[c.ID]; pending {
			opens := at.In(sessionDayZone).Format(time.RFC3339)
			result[i] = dto.ClassResponseDTO{ID: c.ID, Name: c.Name, CourseID: c.CourseID, CourseName: f.CourseName,
				TeacherRole: sessionRoleSubstitute, AccessOpensAt: &opens}
			continue
		}
		out := s.toClassResponseDTO(ctx, c)
		out.CourseName = f.CourseName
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
	// Cờ CanManage/CanAssignTeachers = quyền GHI lớp (orgClassWritePerms), như ensureClassManageWrite / ensureOwner. Khoá phí
	// sàn đã có ở myClassFlags (locked) nên không cần orgManagesClass.
	ok, err := orgAllows(ctx, knownOrgLive(f.OrgLive), s.authz, userID, &orgID, orgClassWritePerms...)
	if err != nil {
		log.Printf("[CLASSES-ME] tra vai tổ chức %s của %s lỗi (tắt cờ quản trị tổ chức): %v", orgID, userID, err)
		ok = false
	}
	cache[orgID] = ok
	return ok
}

// substituteOnlyClasses: lớp (không thuộc teacher_classes của userID) có ít nhất một buổi userID dạy thay mà cửa sổ truy
// cập chưa đóng tại now. opensAt chứa lớp CHƯA có buổi nào đang mở cửa sổ, với lúc mở sớm nhất (giờ bắt đầu buổi sắp tới
// trừ substituteAccessLead); lớp có buổi đang mở (substituteWindowOpen) không có trong opensAt. Buổi huỷ, buổi đã qua cửa
// sổ không kéo lớp vào danh sách.
func (s *ClassService) substituteOnlyClasses(ctx context.Context, userID uuid.UUID, now time.Time) ([]model.Class, map[uuid.UUID]time.Time, error) {
	from, _ := substituteQueryRange(now)
	sessions, err := s.classRepo.ListSubstituteOnlySessionsSince(ctx, userID, from)
	if err != nil {
		return nil, nil, err
	}
	open := map[uuid.UUID]bool{}
	opensAt := map[uuid.UUID]time.Time{}
	var ids []uuid.UUID
	for i := range sessions {
		sess := &sessions[i]
		if sess.Status == model.SessionCancelled {
			continue
		}
		start, startErr := sess.StartTime.On(sess.Date, sessionDayZone)
		end, endErr := sess.EndTime.On(sess.Date, sessionDayZone)
		if startErr != nil || endErr != nil || !now.Before(end.Add(substituteAccessGrace)) {
			continue // giờ hỏng (đóng khi lỗi) hoặc cửa sổ đã đóng
		}
		if _, seen := open[sess.ClassID]; !seen {
			ids = append(ids, sess.ClassID)
			open[sess.ClassID] = false
		}
		if substituteWindowOpen(sess, now) {
			open[sess.ClassID] = true
			continue
		}
		at := start.Add(-substituteAccessLead)
		if cur, ok := opensAt[sess.ClassID]; !ok || at.Before(cur) {
			opensAt[sess.ClassID] = at
		}
	}
	for id, isOpen := range open {
		if isOpen {
			delete(opensAt, id)
		}
	}
	classes, err := s.classRepo.GetByIDs(ctx, ids)
	return classes, opensAt, err
}
