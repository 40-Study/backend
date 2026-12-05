package service

// Postgres thật: người quản lý tổ chức sửa / lưu trữ / đổi người phụ trách khoá của tổ chức, và đọc khoá nháp của tổ chức.
// Vai thật theo bộ vai mặc định. Bỏ nhánh orgManagesCourse ở UpdateCourse thì ca chủ/quản trị/giáo vụ ĐỎ; nâng quyền cho cả
// khoá cá nhân của thành viên thì ca "khoá cá nhân" ĐỎ; bỏ kiểm tổ chức sở hữu thì ca "chủ tổ chức khác" ĐỎ.

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func renamed(title string) dto.UpdateCourseDTO { return dto.UpdateCourseDTO{Title: &title} }

func TestOrgCourseUpdate_PhanQuyenTheoVai(t *testing.T) {
	e := newCourseOrgEnv(t)
	ctx := context.Background()
	cases := []struct {
		name  string
		who   model.User
		isSys bool
		want  error
	}{
		{"chủ tổ chức", e.owner, false, nil},
		{"quản trị tổ chức", e.admin, false, nil},
		{"giáo vụ", e.academic, false, nil},
		{"tác giả (giảng viên tạo khoá)", e.authorTeacher, false, nil},
		{"admin hệ thống", e.outsider, true, nil},
		{"kế toán", e.accountant, false, ErrNotCourseOwner},
		{"giảng viên khác của tổ chức", e.orgTeacher, false, ErrNotCourseOwner},
		{"người ngoài", e.outsider, false, ErrNotCourseOwner},
		{"chủ tổ chức khác", e.ownerB, false, ErrNotCourseOwner},
		{"vai đã bị gỡ", e.revoked, false, ErrNotCourseOwner},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusDraft)
			got, err := e.svc().UpdateCourse(ctx, c.ID, tc.who.ID, tc.isSys, renamed("Tên mới "+uuid.NewString()[:6]))
			if !errors.Is(err, tc.want) {
				t.Fatalf("muốn %v, được %v", tc.want, err)
			}
			if tc.want == nil {
				if got.OrganizationID == nil || *got.OrganizationID != e.orgA.ID {
					t.Fatalf("sửa không được làm mất tổ chức sở hữu: %+v", got.OrganizationID)
				}
				if e.reload(c).Title != got.Title {
					t.Fatal("tên mới phải được lưu")
				}
			} else if e.reload(c).Title != c.Title {
				t.Fatal("bị từ chối thì không được ghi gì")
			}
		})
	}
}

func TestOrgCourseUpdate_KhoaCaNhanKhongBiNangQuyen(t *testing.T) {
	e := newCourseOrgEnv(t)
	personal := e.course(e.authorTeacher) // khoá cá nhân của thành viên tổ chức A (organization_id NULL)
	for name, who := range map[string]model.User{"chủ tổ chức": e.owner, "quản trị": e.admin, "giáo vụ": e.academic} {
		if _, err := e.svc().UpdateCourse(context.Background(), personal.ID, who.ID, false, renamed("x")); !errors.Is(err, ErrNotCourseOwner) {
			t.Fatalf("%s sửa khoá cá nhân: muốn ErrNotCourseOwner, được %v", name, err)
		}
	}
	if _, err := e.svc().UpdateCourse(context.Background(), personal.ID, e.authorTeacher.ID, false, renamed("Tên của tác giả")); err != nil {
		t.Fatalf("chủ khoá cá nhân vẫn sửa được: %v", err)
	}
}

func TestOrgCourseUpdate_KhoaPhiSanVaChoDuyet(t *testing.T) {
	e := newCourseOrgEnv(t)
	c := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusDraft)
	// Tổ chức hết hạn phí sàn: người quản lý tổ chức và cả tác giả đều chỉ đọc; admin hệ thống vẫn sửa được.
	for name, who := range map[string]model.User{"chủ tổ chức": e.owner, "giáo vụ": e.academic, "tác giả": e.authorTeacher} {
		if _, err := e.svc().UpdateCourse(lockedCtx(e.orgA), c.ID, who.ID, false, renamed("x")); !errors.Is(err, ErrPartnerFeeExpiredManage) {
			t.Fatalf("%s khi tổ chức hết hạn: muốn PLATFORM_FEE_EXPIRED, được %v", name, err)
		}
	}
	if _, err := e.svc().UpdateCourse(lockedCtx(e.orgA), c.ID, e.outsider.ID, true, renamed("admin sửa")); err != nil {
		t.Fatalf("admin không bị khoá phí sàn: %v", err)
	}
	// Người ngoài vẫn nhận 403 chủ khoá (không lộ trạng thái khoá phí sàn).
	if _, err := e.svc().UpdateCourse(lockedCtx(e.orgA), c.ID, e.outsider.ID, false, renamed("x")); !errors.Is(err, ErrNotCourseOwner) {
		t.Fatalf("người ngoài: muốn ErrNotCourseOwner, được %v", err)
	}

	// Khoá đang chờ duyệt: không ai sửa, kể cả người quản lý tổ chức.
	pending := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusPendingReview)
	if _, err := e.svc().UpdateCourse(context.Background(), pending.ID, e.owner.ID, false, renamed("x")); !errors.Is(err, ErrCourseLockedForReview) {
		t.Fatalf("khoá chờ duyệt: muốn ErrCourseLockedForReview, được %v", err)
	}
}

func TestOrgCourseUpdate_LuuTruAnKhoa(t *testing.T) {
	e := newCourseOrgEnv(t)
	ctx := context.Background()
	archived := model.CourseStatusArchived
	for name, tc := range map[string]struct {
		who  model.User
		want error
	}{
		"chủ tổ chức": {e.owner, nil}, "quản trị": {e.admin, nil}, "giáo vụ (không COURSES_DELETE_ORG)": {e.academic, ErrCourseArchiveForbidden},
		"tác giả": {e.authorTeacher, nil},
	} {
		c := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusPublished)
		_, err := e.svc().UpdateCourse(ctx, c.ID, tc.who.ID, false, dto.UpdateCourseDTO{Status: &archived})
		if !errors.Is(err, tc.want) {
			t.Fatalf("%s lưu trữ: muốn %v, được %v", name, tc.want, err)
		}
		if (tc.want == nil) != (e.reload(c).Status == model.CourseStatusArchived) {
			t.Fatalf("%s: trạng thái sau lưu trữ sai: %s", name, e.reload(c).Status)
		}
	}
	// Mở lại khoá đã lưu trữ (archived -> draft) là việc sửa, giáo vụ làm được.
	c := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusArchived)
	draft := model.CourseStatusDraft
	if _, err := e.svc().UpdateCourse(ctx, c.ID, e.academic.ID, false, dto.UpdateCourseDTO{Status: &draft}); err != nil {
		t.Fatalf("giáo vụ mở lại khoá lưu trữ: %v", err)
	}
	// Không có đường tự xuất bản dù là người quản lý tổ chức.
	published := model.CourseStatusPublished
	if _, err := e.svc().UpdateCourse(ctx, c.ID, e.owner.ID, false, dto.UpdateCourseDTO{Status: &published}); !errors.Is(err, ErrCourseStatusChangeNotAllowed) {
		t.Fatalf("PUT không được xuất bản: %v", err)
	}
}

func TestOrgCourseUpdate_DoiGiangVienPhuTrach(t *testing.T) {
	e := newCourseOrgEnv(t)
	ctx := context.Background()
	to := func(id uuid.UUID) dto.UpdateCourseDTO { return dto.UpdateCourseDTO{InstructorID: &id} }

	for name, who := range map[string]model.User{"chủ tổ chức": e.owner, "giáo vụ": e.academic} {
		c := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusDraft)
		got, err := e.svc().UpdateCourse(ctx, c.ID, who.ID, false, to(e.newTeacher.ID))
		if err != nil {
			t.Fatalf("%s đổi giảng viên: %v", name, err)
		}
		if got.InstructorID != e.newTeacher.ID || e.reload(c).InstructorID != e.newTeacher.ID {
			t.Fatalf("%s: người phụ trách mới phải được lưu (response %v, DB %v)", name, got.InstructorID, e.reload(c).InstructorID)
		}
		if got.Instructor == nil || got.Instructor.ID != e.newTeacher.ID {
			t.Fatalf("%s: response phải mang giảng viên mới: %+v", name, got.Instructor)
		}
		if e.reload(c).OrganizationID == nil {
			t.Fatalf("%s: đổi giảng viên không làm khoá thành khoá cá nhân", name)
		}
	}

	c := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusDraft)
	cases := []struct {
		name string
		who  model.User
		isOK bool
		to   uuid.UUID
		want error
	}{
		{"người mới là giảng viên nhưng ngoài tổ chức", e.owner, false, e.outsider.ID, ErrCourseInstructorNotOrgMember},
		{"người mới không phải giảng viên", e.owner, false, e.accountant.ID, ErrCourseInstructorNotTeacher},
		{"tác giả không tự chuyển khoá", e.authorTeacher, false, e.newTeacher.ID, ErrCourseReassignNotAllowed},
		{"người ngoài", e.outsider, false, e.newTeacher.ID, ErrNotCourseOwner},
		{"chủ tổ chức khác", e.ownerB, false, e.newTeacher.ID, ErrNotCourseOwner},
		{"admin hệ thống giao cho giảng viên ngoài tổ chức", e.outsider, true, e.outsider.ID, nil},
	}
	for _, tc := range cases {
		if _, err := e.svc().UpdateCourse(ctx, c.ID, tc.who.ID, tc.isOK, to(tc.to)); !errors.Is(err, tc.want) {
			t.Fatalf("%s: muốn %v, được %v", tc.name, tc.want, err)
		}
	}

	personal := e.course(e.authorTeacher)
	if _, err := e.svc().UpdateCourse(ctx, personal.ID, e.authorTeacher.ID, false, to(e.newTeacher.ID)); !errors.Is(err, ErrCoursePersonalReassign) {
		t.Fatalf("khoá cá nhân không đổi người phụ trách: %v", err)
	}
	if _, err := e.svc().UpdateCourse(lockedCtx(e.orgA), e.orgCourse(e.orgA, e.authorTeacher, "draft").ID, e.owner.ID, false, to(e.newTeacher.ID)); !errors.Is(err, ErrPartnerFeeExpiredManage) {
		t.Fatalf("tổ chức hết hạn không đổi người phụ trách: %v", err)
	}
}

// Người phụ trách mới phải là thành viên còn hoạt động theo luật chặt: tài khoản bị vô hiệu, bản gán vai bị gỡ hoặc vai bị
// khoá đều không nhận được khoá. Dùng ActiveOrgMemberExists (luật lỏng) thì ba ca này ĐỎ.
func TestOrgCourseUpdate_DoiGiangVienChiChoThanhVienConHoatDong(t *testing.T) {
	e := newCourseOrgEnv(t)
	ctx := context.Background()
	c := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusDraft)

	newTeacher := func(name string) model.User {
		u := e.user(name)
		e.grant(u, e.orgA, e.defaultRole(e.orgA, "ORG_TEACHER"))
		e.teachers[u.ID] = true
		return u
	}
	inactiveUser := newTeacher("inactive-user")
	if err := e.db.Model(&model.User{}).Where("id = ?", inactiveUser.ID).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	inactiveAssign := newTeacher("inactive-assignment")
	if err := e.db.Model(&model.UserOrganizationRole{}).Where("user_id = ?", inactiveAssign.ID).
		Update("status", model.UserOrgRoleStatusInactive).Error; err != nil {
		t.Fatal(err)
	}
	inactiveRole := newTeacher("inactive-role")
	if err := e.db.Model(&model.Role{}).Where("id IN (?)",
		e.db.Model(&model.UserOrganizationRole{}).Select("role_id").Where("user_id = ?", inactiveRole.ID)).
		Update("status", "inactive").Error; err != nil {
		t.Fatal(err)
	}

	for name, u := range map[string]model.User{"tài khoản bị vô hiệu": inactiveUser, "bản gán vai bị gỡ": inactiveAssign, "vai bị khoá": inactiveRole} {
		id := u.ID
		if _, err := e.svc().UpdateCourse(ctx, c.ID, e.owner.ID, false, dto.UpdateCourseDTO{InstructorID: &id}); !errors.Is(err, ErrCourseInstructorNotOrgMember) {
			t.Fatalf("%s: muốn %v, được %v", name, ErrCourseInstructorNotOrgMember, err)
		}
	}
	if got := e.reload(c).InstructorID; got != e.authorTeacher.ID {
		t.Fatalf("giao thất bại không được đổi người phụ trách, DB đang là %v", got)
	}
}

func TestOrgCourseRead_KhoaNhapCuaToChuc(t *testing.T) {
	e := newCourseOrgEnv(t)
	ctx := context.Background()
	for _, status := range []string{model.CourseStatusDraft, model.CourseStatusPendingReview, model.CourseStatusRejected, model.CourseStatusArchived} {
		c := e.orgCourse(e.orgA, e.authorTeacher, status)
		for name, tc := range map[string]struct {
			who     model.User
			visible bool
		}{
			"chủ tổ chức": {e.owner, true}, "quản trị": {e.admin, true}, "giáo vụ": {e.academic, true}, "tác giả": {e.authorTeacher, true},
			"kế toán": {e.accountant, false}, "giảng viên khác": {e.orgTeacher, false}, "người ngoài": {e.outsider, false},
			"chủ tổ chức khác": {e.ownerB, false}, "vai đã bị gỡ": {e.revoked, false},
		} {
			_, errID := e.svc().GetCourseByID(ctx, c.ID, tc.who.ID, false)
			_, errSlug := e.svc().GetCourseBySlug(ctx, c.Slug, tc.who.ID, false)
			if tc.visible && (errID != nil || errSlug != nil) {
				t.Fatalf("%s/%s phải xem được khoá của tổ chức: id=%v slug=%v", status, name, errID, errSlug)
			}
			if !tc.visible && (!errors.Is(errID, ErrCourseHidden) || !errors.Is(errSlug, ErrCourseHidden)) {
				t.Fatalf("%s/%s không được thấy khoá nháp của tổ chức: id=%v slug=%v", status, name, errID, errSlug)
			}
		}
	}
	// Khoá nháp CÁ NHÂN của thành viên tổ chức không thuộc quyền đọc của chủ tổ chức.
	personal := e.course(e.authorTeacher)
	e.db.Model(&model.Course{}).Where("id = ?", personal.ID).Update("status", model.CourseStatusDraft)
	if _, err := e.svc().GetCourseByID(ctx, personal.ID, e.owner.ID, false); !errors.Is(err, ErrCourseHidden) {
		t.Fatalf("khoá cá nhân: muốn ẩn với chủ tổ chức, được %v", err)
	}
}

func TestOrgCourseList_ChiTraKhoaCuaDungToChuc(t *testing.T) {
	e := newCourseOrgEnv(t)
	ctx := context.Background()
	a1 := e.orgCourse(e.orgA, e.authorTeacher, model.CourseStatusDraft)
	a2 := e.orgCourse(e.orgA, e.newTeacher, model.CourseStatusPublished)
	b1 := e.orgCourse(e.orgB, e.outsider, model.CourseStatusDraft)
	personal := e.course(e.authorTeacher)

	got, err := e.svc().GetAllCourses(ctx, dto.CourseFilterParams{OrganizationID: &e.orgA.ID})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[uuid.UUID]bool{}
	for _, c := range got.Courses {
		ids[c.ID] = true
	}
	if !ids[a1.ID] || !ids[a2.ID] || ids[b1.ID] || ids[personal.ID] || got.Total != 2 {
		t.Fatalf("danh sách tổ chức A phải gồm đúng 2 khoá của A (kể cả nháp): total=%d ids=%v", got.Total, ids)
	}
	got, _ = e.svc().GetAllCourses(ctx, dto.CourseFilterParams{OrganizationID: &e.orgA.ID, Status: model.CourseStatusDraft})
	if got.Total != 1 || got.Courses[0].ID != a1.ID {
		t.Fatalf("lọc status=draft: %+v", got)
	}
	got, _ = e.svc().GetAllCourses(ctx, dto.CourseFilterParams{OrganizationID: &e.orgA.ID, InstructorID: &e.newTeacher.ID})
	if got.Total != 1 || got.Courses[0].ID != a2.ID {
		t.Fatalf("lọc instructor: %+v", got)
	}
}
