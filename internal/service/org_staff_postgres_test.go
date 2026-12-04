package service

// (Postgres thật): hồ sơ nhân sự. Quyền theo từng nhánh: chủ / quản trị tổ chức (đủ), giáo vụ và kế toán (chỉ xem), giảng
// viên / học viên của tổ chức, người ngoài, chủ tổ chức khác, quản trị hệ thống; tổ chức hết hạn phí sàn chỉ đọc; tổ chức bị đình chỉ.
//
// Bỏ kiểm quyền ghi ở Create thì ca giáo vụ / kế toán ĐỎ; bỏ organization_id khỏi truy vấn Get thì ca chéo tổ chức ĐỎ; bỏ kiểm
// thành viên thì ca người chưa vào tổ chức ĐỎ; bỏ khoá phí sàn thì ca tổ chức hết hạn ĐỎ.

import (
	"context"
	"testing"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func orgStr(s string) *string { return &s }

func TestOrgStaff_PhanQuyenTheoVai(t *testing.T) {
	e := newOrgStaffEnv(t)
	svc := e.staffSvc()
	ctx := context.Background()
	type want struct{ read, write bool }
	cases := map[string]want{
		"owner": {true, true}, "admin": {true, true}, "academic": {true, false}, "accountant": {true, false},
		"teacher": {false, false}, "student": {false, false},
	}
	for key, w := range cases {
		t.Run(key, func(t *testing.T) {
			actor := e.actor(e.a[key])
			_, err := svc.List(ctx, actor, e.orgA.ID, "", "", "", 1, 20)
			if (err == nil) != w.read {
				t.Errorf("List: err=%v, muốn được=%v", err, w.read)
			}
			if !w.read {
				orgWantErr(t, "List", err, ErrOrgForbidden)
			}
			created, err := svc.Create(ctx, actor, e.orgA.ID, dto.OrgStaffCreateRequest{UserID: e.member(e.orgA).ID, Title: orgStr("Giảng viên")})
			if (err == nil) != w.write {
				t.Errorf("Create: err=%v, muốn được=%v", err, w.write)
			}
			if !w.write {
				orgWantErr(t, "Create", err, ErrOrgForbidden)
				return
			}
			if _, err := svc.Update(ctx, actor, e.orgA.ID, created.ID, dto.OrgStaffUpdateRequest{Title: orgStr("Trưởng bộ môn")}); err != nil {
				t.Errorf("Update: %v", err)
			}
			if err := svc.Delete(ctx, actor, e.orgA.ID, created.ID); err != nil {
				t.Errorf("Delete: %v", err)
			}
		})
	}

	t.Run("không có quyền ghi: Update/Delete cũng bị chặn", func(t *testing.T) {
		p := e.profile(e.orgA, e.member(e.orgA))
		_, err := svc.Update(ctx, e.actor(e.a["academic"]), e.orgA.ID, p.ID, dto.OrgStaffUpdateRequest{Title: orgStr("x")})
		orgWantErr(t, "Update giáo vụ", err, ErrOrgForbidden)
		orgWantErr(t, "Delete kế toán", svc.Delete(ctx, e.actor(e.a["accountant"]), e.orgA.ID, p.ID), ErrOrgForbidden)
		if _, err := svc.Get(ctx, e.actor(e.a["accountant"]), e.orgA.ID, p.ID); err != nil {
			t.Errorf("kế toán xem được hồ sơ: %v", err)
		}
	})

	t.Run("người ngoài, chủ tổ chức khác", func(t *testing.T) {
		for name, u := range map[string]model.User{"outsider": e.outsider, "owner-b": e.ownerB} {
			_, err := svc.List(ctx, e.actor(u), e.orgA.ID, "", "", "", 1, 20)
			orgWantErr(t, name+" List A", err, ErrOrgForbidden)
			_, err = svc.Create(ctx, e.actor(u), e.orgA.ID, dto.OrgStaffCreateRequest{UserID: e.member(e.orgA).ID})
			orgWantErr(t, name+" Create A", err, ErrOrgForbidden)
		}
	})

	t.Run("quản trị hệ thống", func(t *testing.T) {
		admin := OrgActor{UserID: e.user("sys").ID, IsAdmin: true}
		out, err := svc.Create(ctx, admin, e.orgA.ID, dto.OrgStaffCreateRequest{UserID: e.member(e.orgA).ID})
		orgNoErr(t, "admin Create", err)
		if _, err := svc.Get(ctx, admin, e.orgA.ID, out.ID); err != nil {
			t.Errorf("admin Get: %v", err)
		}
	})

	t.Run("tổ chức bị đình chỉ không cấp quyền nào", func(t *testing.T) {
		if err := e.db.Model(&model.Organization{}).Where("id = ?", e.orgB.ID).Update("status", "suspended").Error; err != nil {
			t.Fatal(err)
		}
		_, err := svc.List(ctx, e.actor(e.ownerB), e.orgB.ID, "", "", "", 1, 20)
		orgWantErr(t, "owner B bị đình chỉ", err, ErrOrgForbidden)
		_, err = svc.List(ctx, OrgActor{UserID: e.user("sys2").ID, IsAdmin: true}, e.orgB.ID, "", "", "", 1, 20)
		orgWantErr(t, "admin với tổ chức bị đình chỉ", err, ErrOrgForbidden)
	})
}

func TestOrgStaff_ChéoTổChứcVàNghiệpVụ(t *testing.T) {
	e := newOrgStaffEnv(t)
	svc := e.staffSvc()
	ctx := context.Background()
	owner := e.actor(e.a["owner"])
	member := e.member(e.orgA)

	out, err := svc.Create(ctx, owner, e.orgA.ID, dto.OrgStaffCreateRequest{UserID: member.ID, Title: orgStr(" Giảng viên "),
		Department: orgStr("Toán"), JoinedAt: orgStr("2026-09-01")})
	orgNoErr(t, "Create", err)
	if out.Status != model.OrgStaffActive || *out.Title != "Giảng viên" || *out.JoinedAt != "2026-09-01" || out.Email == "" {
		t.Fatalf("hồ sơ tạo ra sai: %+v", out)
	}

	_, err = svc.Create(ctx, owner, e.orgA.ID, dto.OrgStaffCreateRequest{UserID: member.ID})
	orgWantErr(t, "trùng hồ sơ", err, ErrOrgStaffExists)
	_, err = svc.Create(ctx, owner, e.orgA.ID, dto.OrgStaffCreateRequest{UserID: e.outsider.ID})
	orgWantErr(t, "người chưa là thành viên", err, ErrOrgStaffNotMember)
	_, err = svc.Create(ctx, owner, e.orgA.ID, dto.OrgStaffCreateRequest{UserID: e.member(e.orgA).ID, Status: "banned"})
	if err == nil {
		t.Error("trạng thái lạ phải bị từ chối")
	}
	_, err = svc.Create(ctx, owner, e.orgA.ID, dto.OrgStaffCreateRequest{UserID: e.member(e.orgA).ID, JoinedAt: orgStr("01/09/2026")})
	if err == nil {
		t.Error("ngày sai định dạng phải bị từ chối")
	}

	// Id của tổ chức A không dùng được qua đường dẫn tổ chức B (chủ B có quyền ở B).
	ownerB := e.actor(e.ownerB)
	_, err = svc.Get(ctx, ownerB, e.orgB.ID, out.ID)
	orgWantErr(t, "Get chéo tổ chức", err, ErrOrgStaffNotFound)
	_, err = svc.Update(ctx, ownerB, e.orgB.ID, out.ID, dto.OrgStaffUpdateRequest{Title: orgStr("hack")})
	orgWantErr(t, "Update chéo tổ chức", err, ErrOrgStaffNotFound)
	orgWantErr(t, "Delete chéo tổ chức", svc.Delete(ctx, ownerB, e.orgB.ID, out.ID), ErrOrgStaffNotFound)
	// Thành viên của A không được thêm vào hồ sơ của B.
	_, err = svc.Create(ctx, ownerB, e.orgB.ID, dto.OrgStaffCreateRequest{UserID: member.ID})
	orgWantErr(t, "thành viên A vào hồ sơ B", err, ErrOrgStaffNotMember)

	// Sửa thay thế toàn bộ trường; status rỗng giữ nguyên; user không đổi.
	upd, err := svc.Update(ctx, owner, e.orgA.ID, out.ID, dto.OrgStaffUpdateRequest{Department: orgStr("Lý"), Status: model.OrgStaffOnLeave})
	orgNoErr(t, "Update", err)
	if upd.Title != nil || *upd.Department != "Lý" || upd.JoinedAt != nil || upd.Status != model.OrgStaffOnLeave || upd.UserID != member.ID {
		t.Fatalf("Update không thay thế toàn bộ: %+v", upd)
	}
	// Lọc / tìm kiếm.
	list, err := svc.List(ctx, owner, e.orgA.ID, model.OrgStaffOnLeave, "Lý", "", 1, 20)
	orgNoErr(t, "List lọc", err)

	if list.Total != 1 || len(list.Items) != 1 {
		t.Fatalf("lọc trạng thái + bộ môn: total=%d", list.Total)
	}
	if list, _ = svc.List(ctx, owner, e.orgA.ID, model.OrgStaffActive, "", "", 1, 20); list.Total != 0 {
		t.Fatalf("lọc active phải rỗng, được %d", list.Total)
	}
	_, err = svc.List(ctx, owner, e.orgA.ID, "bad", "", "", 1, 20)
	if err == nil {
		t.Error("bộ lọc trạng thái lạ phải bị từ chối")
	}
	upd, err = svc.Update(ctx, owner, e.orgA.ID, out.ID, dto.OrgStaffUpdateRequest{})
	orgNoErr(t, "Update giữ trạng thái", err)
	if upd.Status != model.OrgStaffOnLeave {
		t.Fatalf("status rỗng phải giữ nguyên, được %s", upd.Status)
	}

	listB, err := svc.List(ctx, ownerB, e.orgB.ID, "", "", "", 1, 20)
	orgNoErr(t, "List B", err)
	if listB.Total != 0 {
		t.Fatalf("danh sách tổ chức B không được thấy hồ sơ của A: %d", listB.Total)
	}
}

func TestOrgStaff_ToChucHetHanPhiSanChiDoc(t *testing.T) {
	e := newOrgStaffEnv(t)
	svc := e.staffSvc()
	owner := e.actor(e.a["owner"])
	member := e.member(e.orgA)
	p := e.profile(e.orgA, member)
	locked := orgLockedCtx(e.orgA)

	_, err := svc.Create(locked, owner, e.orgA.ID, dto.OrgStaffCreateRequest{UserID: e.member(e.orgA).ID})
	orgWantErr(t, "Create khi khoá", err, ErrPartnerFeeExpiredManage)
	_, err = svc.Update(locked, owner, e.orgA.ID, p.ID, dto.OrgStaffUpdateRequest{Title: orgStr("x")})
	orgWantErr(t, "Update khi khoá", err, ErrPartnerFeeExpiredManage)
	orgWantErr(t, "Delete khi khoá", svc.Delete(locked, owner, e.orgA.ID, p.ID), ErrPartnerFeeExpiredManage)
	if _, err := svc.List(locked, owner, e.orgA.ID, "", "", "", 1, 20); err != nil {
		t.Errorf("List khi khoá vẫn đọc được: %v", err)
	}
	if _, err := svc.Get(locked, owner, e.orgA.ID, p.ID); err != nil {
		t.Errorf("Get khi khoá vẫn đọc được: %v", err)
	}
	// Tổ chức khác không bị khoá lây.
	if _, err := svc.Create(locked, e.actor(e.ownerB), e.orgB.ID, dto.OrgStaffCreateRequest{UserID: e.member(e.orgB).ID}); err != nil {
		t.Errorf("tổ chức B không khoá: %v", err)
	}
}
