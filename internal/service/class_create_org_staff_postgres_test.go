package service

// GD1 B1c (Postgres thật, PermissionChecker thật, vai tạo bằng quyền thật): tạo lớp tổ chức không đòi hồ sơ giảng viên khi
// người tạo có quyền tạo lớp của tổ chức; người có ORG_CLASSES_MANAGE chọn được giảng viên chính (primary_teacher_id) là
// giảng viên đang có vai trong chính tổ chức đó; không chọn thì người tạo là giảng viên chính chỉ khi là giảng viên, không
// thì lớp chưa có giảng viên chính. Tổ chức hết hạn phí sàn: vai tổ chức nhận PLATFORM_FEE_EXPIRED dù token ở ngữ cảnh khác.
// Quay về kiểm teacherRepo.Exists trước quyền tổ chức thì ca ORG_ADMIN ĐỎ; bỏ kiểm tổ chức của primary_teacher_id thì ca
// "tổ chức khác" ĐỎ; bỏ orgFeeLocked thì ca phí sàn ĐỎ.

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

func TestCreateClass_NhanSuToChuc_GD1B1c_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	fx := newOrgPermFx(t, f.db)
	org, other := fx.org("B1c"), fx.org("B1c khác")
	orgAdmin, academic, accountant := f.user("b1c-admin"), f.user("b1c-aca"), f.user("b1c-acc")
	orgTeacher, orgTeacherNoRow, foreignTeacher, personalTeacher, nobody, sysAdmin :=
		f.user("b1c-tea"), f.user("b1c-tea-norow"), f.user("b1c-foreign"), f.user("b1c-personal"), f.user("b1c-none"), f.user("b1c-sys")
	fx.grantRole(orgAdmin, org, repository.OrgAdminRoleName, data.OrgPermissionNames()...)
	fx.grantRole(academic, org, repository.OrgAcademicRoleName, crossOrgAcademicPerms...)
	fx.grantRole(accountant, org, repository.OrgAccountantRoleName, crossOrgAccountantPerms...)
	fx.grantRole(orgTeacher, org, repository.OrgTeacherRoleName, "ORG_DASHBOARD_VIEW")
	fx.grantRole(orgTeacherNoRow, org, "GV_CHUA_HO_SO", "ORG_DASHBOARD_VIEW") // thành viên chưa có hồ sơ giảng viên
	fx.grantRole(foreignTeacher, other, repository.OrgTeacherRoleName, "ORG_DASHBOARD_VIEW")
	// Hồ sơ giảng viên (vai hệ thống TEACHER): chỉ giảng viên. ORG_ADMIN, giáo vụ, kế toán không có.
	teachers := map[uuid.UUID]bool{orgTeacher.ID: true, foreignTeacher.ID: true, personalTeacher.ID: true}
	classRepo, courseRepo := repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db)
	svc := NewClassService(classRepo, courseRepo, s4TeacherRepo{teachers: teachers}, r5StudentRepo{StudentRepositoryInterface: repository.NewStudentRepository(f.db)}, nil)
	svc.WithAuthorizer(fx.checker)

	primaryOf := func(classID uuid.UUID) []uuid.UUID {
		var ids []uuid.UUID
		f.db.Model(&model.TeacherClass{}).Where("class_id = ? AND role = ?", classID, repository.TeacherRolePrimary).Pluck("teacher_id", &ids)
		return ids
	}
	inMyClasses := func(user uuid.UUID, classID uuid.UUID) bool {
		mine, err := svc.GetMyClasses(ctx, user, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range mine {
			if m.ID == classID {
				return true
			}
		}
		return false
	}
	orgReq := func(name string, primary *uuid.UUID) dto.CreateClassDTO {
		return dto.CreateClassDTO{Name: name, OrganizationID: &org.ID, PrimaryTeacherID: primary}
	}

	t.Run("ORG_ADMIN không có hồ sơ giảng viên tạo lớp, chưa có giảng viên chính", func(t *testing.T) {
		got, err := svc.CreateClass(ctx, orgAdmin.ID, false, orgReq("Lớp của quản trị", nil))
		if err != nil {
			t.Fatalf("tạo lớp: %v", err)
		}
		if got.TeacherCount != 0 || len(primaryOf(got.ID)) != 0 {
			t.Errorf("teacher_count=%d primary=%v, muốn lớp chưa có giảng viên", got.TeacherCount, primaryOf(got.ID))
		}
		var c model.Class
		f.db.First(&c, "id = ?", got.ID)
		if c.CreatedBy == nil || *c.CreatedBy != orgAdmin.ID || c.OrganizationID == nil || *c.OrganizationID != org.ID {
			t.Errorf("created_by=%v org=%v, muốn quản trị + tổ chức", c.CreatedBy, c.OrganizationID)
		}
		// Lớp không giảng viên chính vẫn xem / quản lý được qua quyền tổ chức.
		if d, err := svc.GetClassByID(ctx, got.ID, orgAdmin.ID, false); err != nil || !d.CanManage || !d.CanAssignTeachers {
			t.Errorf("chi tiết lớp: %+v err=%v, muốn quản lý được", d, err)
		}
	})

	t.Run("giáo vụ chọn giảng viên chính là giảng viên của tổ chức", func(t *testing.T) {
		got, err := svc.CreateClass(ctx, academic.ID, false, orgReq("Lớp giao cho giảng viên", &orgTeacher.ID))
		if err != nil {
			t.Fatalf("tạo lớp: %v", err)
		}
		if p := primaryOf(got.ID); len(p) != 1 || p[0] != orgTeacher.ID || got.TeacherCount != 1 {
			t.Errorf("primary=%v teacher_count=%d, muốn đúng giảng viên đã chọn", p, got.TeacherCount)
		}
		if !inMyClasses(orgTeacher.ID, got.ID) {
			t.Error("lớp không hiện trong /classes/me của giảng viên chính")
		}
	})

	t.Run("giảng viên chính không hợp lệ", func(t *testing.T) {
		for name, id := range map[string]uuid.UUID{
			"giảng viên của tổ chức khác":      foreignTeacher.ID,
			"thành viên không phải giảng viên": accountant.ID,
			"giảng viên không có vai tổ chức":  personalTeacher.ID,
			"thành viên chưa có hồ sơ GV":      orgTeacherNoRow.ID,
			"user không tồn tại":               uuid.New(),
			"uuid rỗng":                        uuid.Nil,
		} {
			id := id
			if _, err := svc.CreateClass(ctx, orgAdmin.ID, false, orgReq("Lớp sai GV "+name, &id)); !errors.Is(err, ErrInvalidPrimaryTeacher) {
				t.Errorf("%s: err=%v, muốn ErrInvalidPrimaryTeacher", name, err)
			}
		}
		// Admin hệ thống cũng theo cùng luật tổ chức.
		if _, err := svc.CreateClass(ctx, sysAdmin.ID, true, orgReq("Lớp admin sai GV", &foreignTeacher.ID)); !errors.Is(err, ErrInvalidPrimaryTeacher) {
			t.Errorf("admin + giảng viên tổ chức khác: err=%v", err)
		}
		// Lớp cá nhân không nhận primary_teacher_id.
		if _, err := svc.CreateClass(ctx, personalTeacher.ID, false, dto.CreateClassDTO{Name: "Lớp cá nhân", PrimaryTeacherID: &orgTeacher.ID}); !errors.Is(err, ErrInvalidPrimaryTeacher) {
			t.Errorf("lớp cá nhân + primary: err=%v", err)
		}
		var n int64
		f.db.Model(&model.Class{}).Where("name LIKE ?", "Lớp sai GV%").Count(&n)
		if n != 0 {
			t.Errorf("còn %d lớp được tạo dù giảng viên chính sai", n)
		}
	})

	t.Run("kế toán và người ngoài bị từ chối", func(t *testing.T) {
		for name, u := range map[string]model.User{"kế toán": accountant, "không vai": nobody, "giảng viên tổ chức khác": foreignTeacher} {
			if _, err := svc.CreateClass(ctx, u.ID, false, orgReq("Lớp "+name, nil)); !errors.Is(err, ErrNotOrgMember) {
				t.Errorf("%s: err=%v, muốn ErrNotOrgMember", name, err)
			}
		}
	})

	t.Run("ORG_TEACHER tự mở lớp thành giảng viên chính, không chọn hộ được", func(t *testing.T) {
		got, err := svc.CreateClass(ctx, orgTeacher.ID, false, orgReq("Lớp GV tự mở", nil))
		if err != nil {
			t.Fatalf("tạo lớp: %v", err)
		}
		if p := primaryOf(got.ID); len(p) != 1 || p[0] != orgTeacher.ID {
			t.Errorf("primary=%v, muốn chính ORG_TEACHER", p)
		}
		if _, err := svc.CreateClass(ctx, orgTeacher.ID, false, orgReq("Lớp GV chọn hộ", &orgTeacher.ID)); !errors.Is(err, ErrPrimaryTeacherForbidden) {
			t.Errorf("ORG_TEACHER gửi primary_teacher_id: err=%v, muốn ErrPrimaryTeacherForbidden", err)
		}
	})

	t.Run("lớp cá nhân giữ nguyên", func(t *testing.T) {
		got, err := svc.CreateClass(ctx, personalTeacher.ID, false, dto.CreateClassDTO{Name: "Lớp cá nhân GV"})
		if err != nil {
			t.Fatalf("giảng viên tạo lớp cá nhân: %v", err)
		}
		if p := primaryOf(got.ID); len(p) != 1 || p[0] != personalTeacher.ID || got.OrganizationID != nil {
			t.Errorf("primary=%v org=%v, muốn giảng viên, không tổ chức", p, got.OrganizationID)
		}
		// ORG_ADMIN không phải giảng viên: lớp cá nhân vẫn đòi hồ sơ giảng viên.
		if _, err := svc.CreateClass(ctx, orgAdmin.ID, false, dto.CreateClassDTO{Name: "Lớp cá nhân QT"}); !errors.Is(err, ErrNotTeacher) {
			t.Errorf("ORG_ADMIN tạo lớp cá nhân: err=%v, muốn ErrNotTeacher", err)
		}
	})

	t.Run("admin hệ thống: tổ chức không tồn tại", func(t *testing.T) {
		ghost := uuid.New()
		if _, err := svc.CreateClass(ctx, sysAdmin.ID, true, dto.CreateClassDTO{Name: "Lớp ma", OrganizationID: &ghost}); !errors.Is(err, ErrOrgNotFound) {
			t.Errorf("err=%v, muốn ErrOrgNotFound", err)
		}
		got, err := svc.CreateClass(ctx, sysAdmin.ID, true, orgReq("Lớp admin giao GV", &orgTeacher.ID))
		if err != nil {
			t.Fatalf("admin chọn giảng viên chính: %v", err)
		}
		if p := primaryOf(got.ID); len(p) != 1 || p[0] != orgTeacher.ID {
			t.Errorf("primary=%v", p)
		}
	})

	t.Run("tổ chức hết hạn phí sàn: PLATFORM_FEE_EXPIRED cho vai tổ chức", func(t *testing.T) {
		locked := WithPartnerGate(ctx, manageLockGate{db: f.db, orgs: map[uuid.UUID]bool{org.ID: true}})
		for name, u := range map[string]model.User{"ORG_ADMIN": orgAdmin, "giáo vụ": academic, "ORG_TEACHER": orgTeacher} {
			if _, err := svc.CreateClass(locked, u.ID, false, orgReq("Lớp khoá "+name, nil)); !errors.Is(err, ErrPartnerFeeExpiredManage) {
				t.Errorf("%s: err=%v, muốn PLATFORM_FEE_EXPIRED", name, err)
			}
		}
		// Người không có quyền vẫn nhận 403 quyền (không lộ trạng thái phí của tổ chức).
		if _, err := svc.CreateClass(locked, accountant.ID, false, orgReq("Lớp khoá kế toán", nil)); !errors.Is(err, ErrNotOrgMember) {
			t.Errorf("kế toán trên tổ chức khoá: err=%v", err)
		}
		// Tổ chức khác không khoá: vẫn tạo được; admin hệ thống không bị khoá.
		if _, err := svc.CreateClass(locked, foreignTeacher.ID, false, dto.CreateClassDTO{Name: "Lớp tổ chức khác", OrganizationID: &other.ID}); err != nil {
			t.Errorf("tổ chức không khoá: %v", err)
		}
		if _, err := svc.CreateClass(locked, sysAdmin.ID, true, orgReq("Lớp admin khi khoá", nil)); err != nil {
			t.Errorf("admin hệ thống: %v", err)
		}
	})
}
