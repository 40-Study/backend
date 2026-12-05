package service

// GD1 B1c sau review (Postgres thật, PermissionChecker thật):
//   - M1: lớp tổ chức — gán / gỡ / đổi vai giảng viên chỉ admin hoặc ORG_CLASSES_MANAGE; người tạo lớp / chủ khoá chỉ giữ quyền
//     khi chính họ là giảng viên chính và không đặt ai làm chính. Bỏ ensureOrgClassStaffing thì ca "hai bước" ĐỎ.
//   - M2: người tạo lớp tổ chức mất quyền chủ lớp khi không còn vai active trong tổ chức. Bỏ classCreator thì ca "rời tổ chức" ĐỎ.
//   - L5: giảng viên chính phải còn hoạt động (users.is_active) và có bản gán active (ActiveOrgMemberStrictExists).
//   - L7: khoá + tổ chức với primary_teacher_id; tổ chức bị đình chỉ -> NOT_ORG_MEMBER.

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/data"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestClassOrgStaffing_GD1B1cReview_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	fx := newOrgPermFx(t, f.db)
	org := fx.org("B1c review")
	academic, leaverAdmin := f.user("b1cr-aca"), f.user("b1cr-leaver")
	orgTeacher, coTeacher, noRowTeacher, inactiveTeacher := f.user("b1cr-tea"), f.user("b1cr-co"), f.user("b1cr-norow"), f.user("b1cr-off")
	fx.grantRole(academic, org, repository.OrgAcademicRoleName, crossOrgAcademicPerms...)
	fx.grantRole(leaverAdmin, org, repository.OrgAdminRoleName, data.OrgPermissionNames()...)
	fx.grantRole(orgTeacher, org, repository.OrgTeacherRoleName, "ORG_DASHBOARD_VIEW")
	var teacherRole model.Role
	if err := f.db.Where("organization_id = ? AND name = ?", org.ID, repository.OrgTeacherRoleName).First(&teacherRole).Error; err != nil {
		t.Fatal(err)
	}
	for _, u := range []model.User{coTeacher, noRowTeacher, inactiveTeacher} {
		mustCreate(t, f.db, &model.UserOrganizationRole{UserID: u.ID, RoleID: teacherRole.ID, OrganizationID: org.ID, Status: model.UserOrgRoleStatusActive})
	}
	f.db.Model(&model.User{}).Where("id = ?", inactiveTeacher.ID).Update("is_active", false)
	teachers := map[uuid.UUID]bool{orgTeacher.ID: true, coTeacher.ID: true, inactiveTeacher.ID: true, academic.ID: true}
	classRepo, courseRepo := repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db)
	svc := NewClassService(classRepo, courseRepo, s4TeacherRepo{teachers: teachers}, r5StudentRepo{StudentRepositoryInterface: repository.NewStudentRepository(f.db)}, nil)
	svc.WithAuthorizer(fx.checker)
	primary, assistant := repository.TeacherRolePrimary, repository.TeacherRoleAssistant

	t.Run("hai bước: ORG_TEACHER không gán / nâng người khác làm giảng viên chính", func(t *testing.T) {
		c, err := svc.CreateClass(ctx, orgTeacher.ID, false, dto.CreateClassDTO{Name: "Lớp hai bước", OrganizationID: &org.ID})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.AssignTeacherToClass(ctx, c.ID, orgTeacher.ID, false, dto.AssignTeacherDTO{TeacherID: coTeacher.ID, Role: primary}); !errors.Is(err, ErrPrimaryTeacherForbidden) {
			t.Errorf("gán làm chính: err=%v, muốn ErrPrimaryTeacherForbidden", err)
		}
		if _, err := svc.AssignTeachersToClass(ctx, c.ID, orgTeacher.ID, false, dto.AssignTeachersDTO{Teachers: []dto.AssignTeacherDTO{{TeacherID: coTeacher.ID, Role: primary}}}); !errors.Is(err, ErrPrimaryTeacherForbidden) {
			t.Errorf("gán nhiều làm chính: err=%v", err)
		}
		// Giảng viên chính vẫn thêm trợ giảng được (quyền cũ giữ nguyên) nhưng không nâng lên chính.
		if _, err := svc.AssignTeacherToClass(ctx, c.ID, orgTeacher.ID, false, dto.AssignTeacherDTO{TeacherID: coTeacher.ID}); err != nil {
			t.Fatalf("thêm trợ giảng: %v", err)
		}
		if _, err := svc.ChangeTeacherRole(ctx, c.ID, coTeacher.ID, orgTeacher.ID, false, primary); !errors.Is(err, ErrPrimaryTeacherForbidden) {
			t.Errorf("nâng trợ giảng lên chính: err=%v", err)
		}
		// ORG_CLASSES_MANAGE thì được.
		if _, err := svc.ChangeTeacherRole(ctx, c.ID, coTeacher.ID, academic.ID, false, primary); err != nil {
			t.Errorf("giáo vụ nâng lên chính: %v", err)
		}
		if role, _ := classRepo.GetTeacherRole(ctx, c.ID, coTeacher.ID); role != primary {
			t.Errorf("role=%q sau khi giáo vụ nâng", role)
		}
	})

	t.Run("người tạo không phải giảng viên chính không phân công được", func(t *testing.T) {
		c, err := svc.CreateClass(ctx, noRowTeacher.ID, false, dto.CreateClassDTO{Name: "Lớp chưa có GV chính", OrganizationID: &org.ID})
		if err != nil {
			t.Fatal(err)
		}
		if c.TeacherCount != 0 {
			t.Fatalf("ORG_TEACHER chưa có hồ sơ GV: teacher_count=%d, muốn 0", c.TeacherCount)
		}
		if _, err := svc.AssignTeacherToClass(ctx, c.ID, noRowTeacher.ID, false, dto.AssignTeacherDTO{TeacherID: orgTeacher.ID}); !errors.Is(err, ErrNotClassOwner) {
			t.Errorf("gán (vai rỗng = chính): err=%v, muốn ErrNotClassOwner", err)
		}
		if d, err := svc.GetClassByID(ctx, c.ID, noRowTeacher.ID, false); err != nil || d.CanAssignTeachers {
			t.Errorf("chi tiết lớp: %+v err=%v, muốn can_assign_teachers=false", d, err)
		}
		if _, err := svc.AssignTeacherToClass(ctx, c.ID, academic.ID, false, dto.AssignTeacherDTO{TeacherID: orgTeacher.ID}); err != nil {
			t.Errorf("giáo vụ gán: %v", err)
		}
		if err := svc.RemoveTeacherFromClass(ctx, c.ID, orgTeacher.ID, noRowTeacher.ID, false); !errors.Is(err, ErrNotClassOwner) {
			t.Errorf("người tạo gỡ giảng viên: err=%v", err)
		}
	})

	t.Run("rời tổ chức: người tạo mất quyền ghi", func(t *testing.T) {
		c, err := svc.CreateClass(ctx, leaverAdmin.ID, false, dto.CreateClassDTO{Name: "Lớp người rời", OrganizationID: &org.ID})
		if err != nil {
			t.Fatal(err)
		}
		active := "active"
		f.db.Model(&model.UserOrganizationRole{}).Where("user_id = ? AND organization_id = ?", leaverAdmin.ID, org.ID).Update("status", model.UserOrgRoleStatusInactive)
		if _, err := svc.UpdateClass(ctx, c.ID, leaverAdmin.ID, false, dto.UpdateClassDTO{Status: &active}); err == nil {
			t.Error("người đã rời tổ chức vẫn sửa được lớp mình tạo")
		}
		if _, err := svc.AssignTeacherToClass(ctx, c.ID, leaverAdmin.ID, false, dto.AssignTeacherDTO{TeacherID: orgTeacher.ID, Role: assistant}); err == nil {
			t.Error("người đã rời tổ chức vẫn gán được giảng viên")
		}
	})

	t.Run("giảng viên chính phải còn hoạt động", func(t *testing.T) {
		for name, id := range map[string]uuid.UUID{"tài khoản bị khoá": inactiveTeacher.ID} {
			id := id
			if _, err := svc.CreateClass(ctx, academic.ID, false, dto.CreateClassDTO{Name: "Lớp " + name, OrganizationID: &org.ID, PrimaryTeacherID: &id}); !errors.Is(err, ErrInvalidPrimaryTeacher) {
				t.Errorf("%s: err=%v, muốn ErrInvalidPrimaryTeacher", name, err)
			}
		}
	})

	t.Run("khoá + tổ chức với primary_teacher_id", func(t *testing.T) {
		course := f.course(academic) // giáo vụ là chủ khoá và có ORG_CLASSES_MANAGE
		f.db.Model(&model.Course{}).Where("id = ?", course.ID).Update("delivery_mode", model.CourseDeliveryModeCohort)
		got, err := svc.CreateClass(ctx, academic.ID, false, dto.CreateClassDTO{Name: "Lớp theo khoá", CourseID: &course.ID, OrganizationID: &org.ID, PrimaryTeacherID: &orgTeacher.ID})
		if err != nil {
			t.Fatalf("tạo: %v", err)
		}
		if id, _ := classRepo.GetPrimaryTeacherID(ctx, got.ID); id == nil || *id != orgTeacher.ID {
			t.Errorf("primary=%v, muốn giảng viên đã chọn", id)
		}
		own := f.course(orgTeacher) // ORG_TEACHER chủ khoá nhưng không có ORG_CLASSES_MANAGE
		f.db.Model(&model.Course{}).Where("id = ?", own.ID).Update("delivery_mode", model.CourseDeliveryModeCohort)
		if _, err := svc.CreateClass(ctx, orgTeacher.ID, false, dto.CreateClassDTO{Name: "Lớp khoá GV", CourseID: &own.ID, OrganizationID: &org.ID, PrimaryTeacherID: &coTeacher.ID}); !errors.Is(err, ErrPrimaryTeacherForbidden) {
			t.Errorf("ORG_TEACHER chọn hộ ở lớp theo khoá: err=%v", err)
		}
		ghost := uuid.New()
		if _, err := svc.CreateClass(ctx, academic.ID, false, dto.CreateClassDTO{Name: "Lớp khoá ma", CourseID: &ghost, OrganizationID: &org.ID}); !IsCourseNotFoundForClass(err) {
			t.Errorf("khoá không tồn tại: err=%v", err)
		}
	})

	t.Run("tổ chức bị đình chỉ: NOT_ORG_MEMBER", func(t *testing.T) {
		f.db.Model(&model.Organization{}).Where("id = ?", org.ID).Update("status", "suspended")
		for name, u := range map[string]model.User{"giáo vụ": academic, "ORG_TEACHER": orgTeacher} {
			if _, err := svc.CreateClass(ctx, u.ID, false, dto.CreateClassDTO{Name: "Lớp đình chỉ " + name, OrganizationID: &org.ID}); !errors.Is(err, ErrNotOrgMember) {
				t.Errorf("%s: err=%v, muốn ErrNotOrgMember", name, err)
			}
		}
	})
}
