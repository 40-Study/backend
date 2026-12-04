package service

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Học viên dưới 18 tuổi (hoặc chưa có ngày sinh) đã liên kết phụ huynh: không tắt được quyền xem, không
// tự huỷ liên kết; ngày sinh do phụ huynh khai ghi đè ngày con tự khai; đang liên kết thì con không tự sửa
// ngày sinh (chốt 2026-12-04). Postgres THẬT (schema tạm).

// dobYearsAgo — ngày sinh YYYY-MM-DD của người tròn `years` tuổi hôm nay (sinh nhật cách đây 1 tháng).
func dobYearsAgo(years int) string {
	return time.Now().AddDate(-years, -1, 0).Format("2006-01-02")
}

// linkWithDOB — phụ huynh gửi yêu cầu khai ngày sinh `dob`, con chấp nhận.
func (f *parentLinkFixture) linkWithDOB(parent, child model.User, dob string) {
	f.t.Helper()
	out, err := f.svc.CreateRequest(f.ctx, parent.ID, linkReqDOB(child.Email, dob))
	if err != nil {
		f.t.Fatalf("gửi yêu cầu liên kết: %v", err)
	}
	if err := f.svc.Respond(f.ctx, child.ID, uuid.MustParse(out.ID), "accept"); err != nil {
		f.t.Fatalf("con xác nhận: %v", err)
	}
}

func (f *parentLinkFixture) setDOB(userID uuid.UUID, dob *time.Time) {
	f.t.Helper()
	if err := f.db.Model(&model.User{}).Where("id = ?", userID).Update("date_of_birth", dob).Error; err != nil {
		f.t.Fatalf("đặt ngày sinh: %v", err)
	}
}

func (f *parentLinkFixture) dobOf(userID uuid.UUID) string {
	f.t.Helper()
	var u model.User
	if err := f.db.First(&u, "id = ?", userID).Error; err != nil {
		f.t.Fatalf("đọc user: %v", err)
	}
	if u.DateOfBirth == nil {
		return ""
	}
	return u.DateOfBirth.Format("2006-01-02")
}

func TestParentLink_Postgres_ConDuoi18KhongTatQuyenKhongTuHuy(t *testing.T) {
	f := newParentLinkFixture(t)
	parent := f.user("parent", "PARENT")
	child := f.user("child", "STUDENT")
	f.linkWithDOB(parent, child, dobYearsAgo(15))

	if p := f.linkedParent(child.ID, parent.ID); !p.ManagedByParent {
		t.Fatalf("con 15 tuổi phải có managed_by_parent=true, nhận %+v", p)
	}
	// Tắt bất kỳ quyền nào: 403, không đổi gì.
	_, err := f.svc.UpdateParentPermissions(f.ctx, child.ID, parent.ID, dto.UpdateParentPermissionsDto{CanViewGrades: boolPtr(false)})
	wantLinkCode(t, err, "MINOR_PERMISSIONS_LOCKED")
	_, err = f.svc.UpdateParentPermissions(f.ctx, child.ID, parent.ID,
		dto.UpdateParentPermissionsDto{CanViewProgress: boolPtr(true), CanViewAttendance: boolPtr(false)})
	wantLinkCode(t, err, "MINOR_PERMISSIONS_LOCKED")
	if p := f.linkedParent(child.ID, parent.ID); !p.CanViewProgress || !p.CanViewGrades || !p.CanViewAttendance {
		t.Fatalf("bị từ chối mà quyền vẫn đổi: %+v", p)
	}
	// Bật (gửi true) vẫn cho.
	if _, err := f.svc.UpdateParentPermissions(f.ctx, child.ID, parent.ID, dto.UpdateParentPermissionsDto{CanViewGrades: boolPtr(true)}); err != nil {
		t.Fatalf("con dưới 18 bật quyền phải được: %v", err)
	}
	// Tự huỷ: 403, liên kết còn nguyên.
	wantLinkCode(t, f.svc.UnlinkByStudent(f.ctx, child.ID, parent.ID), "MINOR_CANNOT_UNLINK")
	if !f.canSeeChild(parent.ID, child.ID) {
		t.Fatal("con bị chặn huỷ mà phụ huynh mất quyền xem")
	}
	// Phụ huynh huỷ được.
	if err := f.svc.UnlinkByParent(f.ctx, parent.ID, child.ID); err != nil {
		t.Fatalf("phụ huynh huỷ liên kết với con dưới 18: %v", err)
	}
	if f.canSeeChild(parent.ID, child.ID) {
		t.Fatal("phụ huynh đã huỷ mà vẫn xem được dữ liệu con")
	}
	// Liên kết không còn: con huỷ nhận 404 như cũ, không phải lỗi tuổi.
	wantLinkCode(t, f.svc.UnlinkByStudent(f.ctx, child.ID, parent.ID), "LINK_NOT_FOUND")
}

func TestParentLink_Postgres_ChuaCoNgaySinhCoiNhuDuoi18(t *testing.T) {
	f := newParentLinkFixture(t)
	parent := f.user("parent", "PARENT")
	child := f.user("child", "STUDENT")
	f.linkWithDOB(parent, child, adultLinkDOB)
	f.setDOB(child.ID, nil) // vd dữ liệu cũ, hoặc liên kết qua luồng lời mời khi con chưa khai

	_, err := f.svc.UpdateParentPermissions(f.ctx, child.ID, parent.ID, dto.UpdateParentPermissionsDto{CanViewGrades: boolPtr(false)})
	wantLinkCode(t, err, "MINOR_PERMISSIONS_LOCKED")
	wantLinkCode(t, f.svc.UnlinkByStudent(f.ctx, child.ID, parent.ID), "MINOR_CANNOT_UNLINK")
	if p := f.linkedParent(child.ID, parent.ID); !p.ManagedByParent {
		t.Fatalf("chưa có ngày sinh phải managed_by_parent=true, nhận %+v", p)
	}
}

func TestParentLink_Postgres_ConTu18TuoiGiuHanhViCu(t *testing.T) {
	f := newParentLinkFixture(t)
	parent := f.user("parent", "PARENT")
	child := f.user("child", "STUDENT")
	f.linkWithDOB(parent, child, dobYearsAgo(18))

	if p := f.linkedParent(child.ID, parent.ID); p.ManagedByParent {
		t.Fatalf("con 18 tuổi không bị khoá, nhận %+v", p)
	}
	if _, err := f.svc.UpdateParentPermissions(f.ctx, child.ID, parent.ID, dto.UpdateParentPermissionsDto{CanViewGrades: boolPtr(false)}); err != nil {
		t.Fatalf("con 18 tuổi tắt quyền: %v", err)
	}
	if err := f.svc.UnlinkByStudent(f.ctx, child.ID, parent.ID); err != nil {
		t.Fatalf("con 18 tuổi tự huỷ: %v", err)
	}
	// Cooldown 7 ngày sau khi con huỷ vẫn giữ.
	_, err := f.svc.CreateRequest(f.ctx, parent.ID, linkReq(child.Email))
	wantLinkCode(t, err, "LINK_REQUEST_COOLDOWN")
}

func TestParentLink_Postgres_NgaySinhPhuHuynhKhaiGhiDeKhiConChapNhan(t *testing.T) {
	f := newParentLinkFixture(t)
	parent := f.user("parent", "PARENT")
	child := f.user("child", "STUDENT")
	selfDeclared := time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC)
	f.setDOB(child.ID, &selfDeclared) // con tự khai đã lớn

	dob := dobYearsAgo(14)
	out, err := f.svc.CreateRequest(f.ctx, parent.ID, linkReqDOB(child.Email, dob))
	if err != nil {
		t.Fatalf("gửi yêu cầu: %v", err)
	}
	// Con thấy ngày sinh phụ huynh khai trong danh sách yêu cầu đến.
	incoming, err := f.svc.ListIncoming(f.ctx, child.ID)
	if err != nil || len(incoming) != 1 || incoming[0].StudentDateOfBirth == nil || *incoming[0].StudentDateOfBirth != dob {
		t.Fatalf("yêu cầu đến phải có student_date_of_birth=%s, nhận %+v (err %v)", dob, incoming, err)
	}
	// Từ chối: không ghi đè.
	if err := f.svc.Respond(f.ctx, child.ID, uuid.MustParse(out.ID), "reject"); err != nil {
		t.Fatalf("con từ chối: %v", err)
	}
	if got := f.dobOf(child.ID); got != "1990-01-01" {
		t.Fatalf("từ chối mà ngày sinh bị đổi thành %s", got)
	}

	// Phụ huynh khác gửi, con chấp nhận: ghi đè, con thành dưới 18.
	parent2 := f.user("parent2", "PARENT")
	f.linkWithDOB(parent2, child, dob)
	if got := f.dobOf(child.ID); got != dob {
		t.Fatalf("chấp nhận phải ghi đè ngày sinh thành %s, nhận %s", dob, got)
	}
	wantLinkCode(t, f.svc.UnlinkByStudent(f.ctx, child.ID, parent2.ID), "MINOR_CANNOT_UNLINK")
}

func TestParentLink_Postgres_NgaySinhKhongHopLe(t *testing.T) {
	f := newParentLinkFixture(t)
	parent := f.user("parent", "PARENT")
	child := f.user("child", "STUDENT")
	for _, dob := range []string{"", "20-05-2011", time.Now().AddDate(0, 0, 1).Format("2006-01-02"), dobYearsAgo(1), "1900-01-01"} {
		_, err := f.svc.CreateRequest(f.ctx, parent.ID, linkReqDOB(child.Email, dob))
		wantLinkCode(t, err, "INVALID_STUDENT_DOB")
	}
}

// Đang liên kết phụ huynh thì con không tự sửa ngày sinh; gửi lại đúng ngày cũ thì qua; không liên kết
// thì sửa tự do.
func TestAuth_Postgres_KhoaSuaNgaySinhKhiDangLienKet(t *testing.T) {
	f := newParentLinkFixture(t)
	auth := &AuthService{userRepo: repository.NewUserRepository(f.db)}
	auth.SetActiveParentLinkReader(repository.NewParentStudentRepository(f.db))
	parent := f.user("parent", "PARENT")
	child := f.user("child", "STUDENT")
	loner := f.user("loner", "STUDENT")

	strp := func(s string) *string { return &s }
	if _, err := auth.UpdateMe(f.ctx, loner.ID, dto.UpdateMeRequestDto{DateOfBirth: strp("2005-03-04")}); err != nil {
		t.Fatalf("không liên kết phải sửa được ngày sinh: %v", err)
	}

	dob := dobYearsAgo(15)
	f.linkWithDOB(parent, child, dob)
	me, err := auth.GetMe(f.ctx, child.ID)
	if err != nil || !me.DateOfBirthLocked {
		t.Fatalf("GetMe phải có date_of_birth_locked=true, nhận %+v (err %v)", me, err)
	}
	_, err = auth.UpdateMe(f.ctx, child.ID, dto.UpdateMeRequestDto{DateOfBirth: strp("1990-01-01")})
	wantKnown(t, err, 403, "DOB_LOCKED_BY_PARENT_LINK")
	if got := f.dobOf(child.ID); got != dob {
		t.Fatalf("bị chặn mà ngày sinh vẫn đổi thành %s", got)
	}
	// Form gửi lại đúng ngày cũ cùng tên mới: qua, tên đổi.
	if _, err := auth.UpdateMe(f.ctx, child.ID, dto.UpdateMeRequestDto{DateOfBirth: strp(dob), FullName: strp("Tên mới")}); err != nil {
		t.Fatalf("gửi lại ngày sinh cũ phải qua: %v", err)
	}
	// Chỉ gửi lại ngày cũ: không lỗi "no fields to update".
	if _, err := auth.UpdateMe(f.ctx, child.ID, dto.UpdateMeRequestDto{DateOfBirth: strp(dob)}); err != nil {
		t.Fatalf("chỉ gửi lại ngày sinh cũ phải qua: %v", err)
	}
	// Phụ huynh huỷ liên kết: con sửa lại được.
	if err := f.svc.UnlinkByParent(f.ctx, parent.ID, child.ID); err != nil {
		t.Fatalf("phụ huynh huỷ: %v", err)
	}
	if _, err := auth.UpdateMe(f.ctx, child.ID, dto.UpdateMeRequestDto{DateOfBirth: strp("2008-08-08")}); err != nil {
		t.Fatalf("hết liên kết phải sửa được ngày sinh: %v", err)
	}
}
