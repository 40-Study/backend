package service

// tạo khoá dưới danh nghĩa tổ chức. organization_id chỉ được gắn khi người tạo có quyền TRONG đúng
// tổ chức đó; khoá cá nhân (không gửi organization_id) giữ nguyên hành vi cũ.

import (
	"context"
	"errors"
	"testing"

	"study.com/v1/internal/model"
)

func TestOrgCourseCreate_PhanQuyenTheoVai(t *testing.T) {
	e := newCourseOrgEnv(t)
	ctx := context.Background()
	cases := []struct {
		name      string
		who       model.User
		hasCreate bool
		allowed   bool
	}{
		{"chủ tổ chức (không COURSES_CREATE)", e.owner, false, true},
		{"quản trị tổ chức", e.admin, false, true},
		{"giáo vụ", e.academic, false, true},
		{"giảng viên ORG_TEACHER có COURSES_CREATE", e.orgTeacher, true, true},
		{"ORG_TEACHER không có COURSES_CREATE", e.orgTeacher, false, false},
		{"kế toán", e.accountant, true, false},
		{"người ngoài tổ chức", e.outsider, true, false},
		{"chủ tổ chức khác", e.ownerB, true, false},
		{"vai đã bị gỡ", e.revoked, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := e.svc().CreateCourse(ctx, freeCourseReq(tc.who, &e.orgA, tc.hasCreate))
			if !tc.allowed {
				if !errors.Is(err, ErrCourseOrgForbidden) {
					t.Fatalf("muốn ErrCourseOrgForbidden, được %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("muốn tạo được, lỗi %v", err)
			}
			if got.OrganizationID == nil || *got.OrganizationID != e.orgA.ID || got.InstructorID != tc.who.ID {
				t.Fatalf("khoá phải thuộc tổ chức A và người tạo là tác giả: %+v", got)
			}
			var stored model.Course
			if err := e.db.First(&stored, "id = ?", got.ID).Error; err != nil || stored.OrganizationID == nil || *stored.OrganizationID != e.orgA.ID {
				t.Fatalf("organization_id phải được lưu: %v %+v", err, stored.OrganizationID)
			}
		})
	}
}

func TestOrgCourseCreate_ToChucKhongTonTaiHoacDaXoa(t *testing.T) {
	e := newCourseOrgEnv(t)
	ctx := context.Background()
	gone := e.orgB
	gone.ID = [16]byte{9, 9, 9}
	if _, err := e.svc().CreateCourse(ctx, freeCourseReq(e.owner, &gone, true)); !errors.Is(err, ErrCourseOrgForbidden) {
		t.Fatalf("tổ chức không tồn tại: muốn ErrCourseOrgForbidden, được %v", err)
	}
	if err := e.db.Delete(&e.orgA).Error; err != nil { // xoá mềm
		t.Fatal(err)
	}
	if _, err := e.svc().CreateCourse(ctx, freeCourseReq(e.owner, &e.orgA, true)); !errors.Is(err, ErrCourseOrgForbidden) {
		t.Fatalf("tổ chức đã xoá mềm: muốn ErrCourseOrgForbidden, được %v", err)
	}
}

func TestOrgCourseCreate_KhoaPhiSanChanTaoKhoaToChuc(t *testing.T) {
	e := newCourseOrgEnv(t)
	if _, err := e.svc().CreateCourse(lockedCtx(e.orgA), freeCourseReq(e.owner, &e.orgA, true)); !errors.Is(err, ErrPartnerFeeExpiredManage) {
		t.Fatalf("tổ chức hết hạn phí sàn: muốn ErrPartnerFeeExpiredManage, được %v", err)
	}
	// Khoá phí sàn của tổ chức A không ảnh hưởng tổ chức B.
	if _, err := e.svc().CreateCourse(lockedCtx(e.orgA), freeCourseReq(e.ownerB, &e.orgB, true)); err != nil {
		t.Fatalf("tổ chức B không bị khoá: %v", err)
	}
}

func TestOrgCourseCreate_KhoaCaNhanGiuNguyenHanhViCu(t *testing.T) {
	e := newCourseOrgEnv(t)
	ctx := context.Background()
	// Thành viên của tổ chức tạo khoá KHÔNG gửi organization_id: vẫn là khoá cá nhân.
	got, err := e.svc().CreateCourse(ctx, freeCourseReq(e.authorTeacher, nil, true))
	if err != nil {
		t.Fatal(err)
	}
	if got.OrganizationID != nil {
		t.Fatalf("khoá cá nhân không được gắn tổ chức: %v", got.OrganizationID)
	}
	var stored model.Course
	if err := e.db.First(&stored, "id = ?", got.ID).Error; err != nil || stored.OrganizationID != nil {
		t.Fatalf("organization_id phải NULL: %v %v", err, stored.OrganizationID)
	}
	// Tổ chức hết hạn phí sàn không chặn khoá cá nhân.
	if _, err := e.svc().CreateCourse(lockedCtx(e.orgA), freeCourseReq(e.authorTeacher, nil, true)); err != nil {
		t.Fatalf("khoá cá nhân không bị khoá phí sàn của tổ chức: %v", err)
	}
}

func TestOrgCourseCreate_KhongGanAuthzThiFailClosed(t *testing.T) {
	e := newCourseOrgEnv(t)
	bare := e.svc()
	bare.WithOrgAccess(nil, nil, nil)
	if _, err := bare.CreateCourse(context.Background(), freeCourseReq(e.owner, &e.orgA, true)); !errors.Is(err, ErrCourseOrgForbidden) {
		t.Fatalf("không gắn authorizer: muốn ErrCourseOrgForbidden, được %v", err)
	}
}
