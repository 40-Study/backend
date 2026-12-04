package service

// Postgres thật): hợp đồng nhân sự. Quyền từng nhánh (chủ / quản trị: đủ; kế toán: chỉ xem; giáo vụ, giảng viên, học
// viên, người ngoài, chủ tổ chức khác: không), nhân sự xem hợp đồng của CHÍNH mình, cảnh báo sắp hết hạn, tệp ở kho private
// qua link ký, tổ chức hết hạn phí sàn chỉ đọc.
//
// Bỏ nhánh "chủ hồ sơ" ở visible thì ca nhân sự xem hợp đồng mình ĐỎ; bỏ so khớp UserID thì ca xem hợp đồng người khác ĐỎ; bỏ
// organization_id khỏi truy vấn Get thì ca chéo tổ chức ĐỎ; đổi ngưỡng ngày thì ca sắp hết hạn ĐỎ.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

var orgPDFBytes = []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n")

func (e *orgContractEnv) contractReq(staffID model.OrgStaffProfile, endInDays *int) dto.OrgContractRequest {
	r := dto.OrgContractRequest{
		StaffProfileID: staffID.ID, ContractType: model.OrgContractFullTime, StartDate: "2026-01-01",
		PayScheme: model.OrgPayMonthlySalary, Amount: decimal.NewFromInt(15000000),
	}
	if endInDays != nil {
		end := orgToday(time.Now()).AddDate(0, 0, *endInDays).Format("2006-01-02")
		r.EndDate = &end
	}
	return r
}

func orgPtrInt(v int) *int { return &v }

func TestOrgContract_PhanQuyenTheoVai(t *testing.T) {
	e := newOrgContractEnv(t)
	svc := e.contractSvc()
	ctx := context.Background()
	holder := e.member(e.orgA)
	profile := e.profile(e.orgA, holder)
	seed, err := svc.Create(ctx, e.actor(e.a["owner"]), e.orgA.ID, e.contractReq(profile, nil))
	orgNoErr(t, "seed", err)

	type want struct{ read, write bool }
	cases := map[string]want{
		"owner": {true, true}, "admin": {true, true}, "accountant": {true, false},
		"academic": {false, false}, "teacher": {false, false}, "student": {false, false},
	}
	for key, w := range cases {
		t.Run(key, func(t *testing.T) {
			actor := e.actor(e.a[key])
			_, err := svc.List(ctx, actor, e.orgA.ID, OrgContractListQuery{})
			if (err == nil) != w.read {
				t.Errorf("List: err=%v, muốn được=%v", err, w.read)
			}
			_, err = svc.Get(ctx, actor, e.orgA.ID, seed.ID)
			if (err == nil) != w.read {
				t.Errorf("Get: err=%v, muốn được=%v", err, w.read)
			}
			_, err = svc.Summary(ctx, actor, e.orgA.ID)
			if (err == nil) != w.read {
				t.Errorf("Summary: err=%v, muốn được=%v", err, w.read)
			}
			_, err = svc.Create(ctx, actor, e.orgA.ID, e.contractReq(profile, nil))
			if (err == nil) != w.write {
				t.Errorf("Create: err=%v, muốn được=%v", err, w.write)
			}
			if !w.write {
				orgWantErr(t, "Create", err, ErrOrgForbidden)
				_, err = svc.Update(ctx, actor, e.orgA.ID, seed.ID, e.contractReq(profile, nil))
				orgWantErr(t, "Update", err, ErrOrgForbidden)
				_, err = svc.Terminate(ctx, actor, e.orgA.ID, seed.ID)
				orgWantErr(t, "Terminate", err, ErrOrgForbidden)
				orgWantErr(t, "Delete", svc.Delete(ctx, actor, e.orgA.ID, seed.ID), ErrOrgForbidden)
				_, err = svc.UploadFile(ctx, actor, e.orgA.ID, seed.ID, orgFileHeader(t, "hd.pdf", orgPDFBytes))
				orgWantErr(t, "UploadFile", err, ErrOrgForbidden)
			}
		})
	}

	for name, u := range map[string]model.User{"outsider": e.outsider, "owner-b": e.ownerB} {
		_, err := svc.List(ctx, e.actor(u), e.orgA.ID, OrgContractListQuery{})
		orgWantErr(t, name+" List", err, ErrOrgForbidden)
		_, err = svc.Get(ctx, e.actor(u), e.orgA.ID, seed.ID)
		orgWantErr(t, name+" Get", err, ErrOrgForbidden)
		_, err = svc.FileURL(ctx, e.actor(u), e.orgA.ID, seed.ID)
		orgWantErr(t, name+" FileURL", err, ErrOrgForbidden)
	}
	// Chủ B đọc tổ chức B nhưng id hợp đồng của A: không thấy.
	_, err = svc.Get(ctx, e.actor(e.ownerB), e.orgB.ID, seed.ID)
	orgWantErr(t, "Get chéo tổ chức", err, ErrOrgContractNotFound)
	_, err = svc.Update(ctx, e.actor(e.ownerB), e.orgB.ID, seed.ID, e.contractReq(profile, nil))
	orgWantErr(t, "Update chéo tổ chức", err, ErrOrgContractNotFound)

	admin := OrgActor{UserID: e.user("sys").ID, IsAdmin: true}
	if _, err := svc.Create(ctx, admin, e.orgA.ID, e.contractReq(profile, nil)); err != nil {
		t.Errorf("admin hệ thống Create: %v", err)
	}
	// Hồ sơ của tổ chức khác không dùng để tạo hợp đồng.
	otherProfile := e.profile(e.orgB, e.member(e.orgB))
	_, err = svc.Create(ctx, e.actor(e.a["owner"]), e.orgA.ID, e.contractReq(otherProfile, nil))
	orgWantErr(t, "hồ sơ tổ chức khác", err, ErrOrgStaffNotFound)
}

func TestOrgContract_NhanSuXemHopDongCuaChinhMinh(t *testing.T) {
	e := newOrgContractEnv(t)
	svc := e.contractSvc()
	ctx := context.Background()
	owner := e.actor(e.a["owner"])
	me, other := e.member(e.orgA), e.member(e.orgA)
	myProfile, otherProfile := e.profile(e.orgA, me), e.profile(e.orgA, other)
	mine, err := svc.Create(ctx, owner, e.orgA.ID, e.contractReq(myProfile, nil))
	orgNoErr(t, "hợp đồng của tôi", err)
	theirs, err := svc.Create(ctx, owner, e.orgA.ID, e.contractReq(otherProfile, nil))
	orgNoErr(t, "hợp đồng người khác", err)
	_, err = svc.UploadFile(ctx, owner, e.orgA.ID, mine.ID, orgFileHeader(t, "hd.pdf", orgPDFBytes))
	orgNoErr(t, "upload", err)

	meActor := e.actor(me)
	list, err := svc.ListMine(ctx, meActor, e.orgA.ID, OrgContractListQuery{})
	orgNoErr(t, "ListMine", err)
	if list.Total != 1 || list.Items[0].ID != mine.ID {
		t.Fatalf("ListMine phải chỉ có hợp đồng của mình: %+v", list)
	}
	// ListMine bỏ qua staff_profile_id người khác truyền vào.
	list, err = svc.ListMine(ctx, meActor, e.orgA.ID, OrgContractListQuery{StaffProfileID: &otherProfile.ID})
	orgNoErr(t, "ListMine với staff_profile_id lạ", err)
	if list.Total != 1 || list.Items[0].ID != mine.ID {
		t.Fatalf("ListMine bị đổi chủ bằng staff_profile_id: %+v", list)
	}
	if _, err := svc.Get(ctx, meActor, e.orgA.ID, mine.ID); err != nil {
		t.Errorf("xem hợp đồng của mình: %v", err)
	}
	url, err := svc.FileURL(ctx, meActor, e.orgA.ID, mine.ID)
	orgNoErr(t, "FileURL của mình", err)
	if !strings.Contains(url.URL, "private-bucket/org-contracts/"+e.orgA.ID.String()) || url.FileName != "hd.pdf" || !url.URLExpiresAt.After(time.Now()) {
		t.Errorf("link tải sai: %+v", url)
	}
	_, err = svc.Get(ctx, meActor, e.orgA.ID, theirs.ID)
	orgWantErr(t, "xem hợp đồng người khác", err, ErrOrgForbidden)
	_, err = svc.FileURL(ctx, meActor, e.orgA.ID, theirs.ID)
	orgWantErr(t, "tải tệp người khác", err, ErrOrgForbidden)
	// Nhân sự không sửa được hợp đồng của chính mình.
	_, err = svc.Update(ctx, meActor, e.orgA.ID, mine.ID, e.contractReq(myProfile, nil))
	orgWantErr(t, "tự sửa", err, ErrOrgForbidden)
	_, err = svc.UploadFile(ctx, meActor, e.orgA.ID, mine.ID, orgFileHeader(t, "x.pdf", orgPDFBytes))
	orgWantErr(t, "tự upload", err, ErrOrgForbidden)

	// Ở tổ chức B (nơi người này không có hồ sơ) ListMine rỗng, không lẫn hợp đồng ở A.
	listB, err := svc.ListMine(ctx, meActor, e.orgB.ID, OrgContractListQuery{})
	orgNoErr(t, "ListMine ở tổ chức khác", err)
	if listB.Total != 0 {
		t.Errorf("ListMine ở B lẫn hợp đồng của A: %d", listB.Total)
	}
}

func TestOrgContract_CanhBaoSapHetHanVaSummary(t *testing.T) {
	e := newOrgContractEnv(t)
	svc := e.contractSvc()
	ctx := context.Background()
	owner := e.actor(e.a["owner"])
	profile := e.profile(e.orgA, e.member(e.orgA))
	mk := func(days *int) *dto.OrgContractResponse {
		out, err := svc.Create(ctx, owner, e.orgA.ID, e.contractReq(profile, days))
		orgNoErr(t, "Create", err)
		return out
	}
	noEnd, soon, edge, ok, expired := mk(nil), mk(orgPtrInt(10)), mk(orgPtrInt(OrgContractExpiringDays)), mk(orgPtrInt(OrgContractExpiringDays+1)), mk(orgPtrInt(-1))
	terminatedSoon := mk(orgPtrInt(5))
	_, err := svc.Terminate(ctx, owner, e.orgA.ID, terminatedSoon.ID)
	orgNoErr(t, "Terminate", err)

	state := func(c *dto.OrgContractResponse) string { return c.ExpiryState }
	for c, want := range map[*dto.OrgContractResponse]string{noEnd: "none", soon: "expiring_soon", edge: "expiring_soon", ok: "ok", expired: "expired"} {
		if state(c) != want {
			t.Errorf("hợp đồng %s: expiry_state=%s, muốn %s", c.ID, state(c), want)
		}
	}
	if *soon.DaysUntilExpiry != 10 || *expired.DaysUntilExpiry != -1 {
		t.Errorf("days_until_expiry sai: soon=%d expired=%d", *soon.DaysUntilExpiry, *expired.DaysUntilExpiry)
	}
	got, err := svc.Get(ctx, owner, e.orgA.ID, terminatedSoon.ID)
	orgNoErr(t, "Get terminated", err)
	if got.ExpiryState != "terminated" || got.Status != model.OrgContractTerminated || got.TerminatedAt == nil || got.DaysUntilExpiry != nil {
		t.Errorf("hợp đồng đã chấm dứt không còn cảnh báo: %+v", got)
	}

	list, err := svc.List(ctx, owner, e.orgA.ID, OrgContractListQuery{Expiry: "expiring_soon"})
	orgNoErr(t, "List expiring_soon", err)
	if list.Total != 2 || list.Items[0].ID != soon.ID || list.Items[1].ID != edge.ID {
		t.Fatalf("lọc sắp hết hạn: total=%d items=%+v (muốn soon rồi edge, sắp theo end_date)", list.Total, list.Items)
	}
	list, err = svc.List(ctx, owner, e.orgA.ID, OrgContractListQuery{Expiry: "expired"})
	orgNoErr(t, "List expired", err)
	if list.Total != 1 || list.Items[0].ID != expired.ID {
		t.Fatalf("lọc đã hết hạn: %+v", list.Items)
	}
	list, err = svc.List(ctx, owner, e.orgA.ID, OrgContractListQuery{Status: model.OrgContractTerminated})
	orgNoErr(t, "List terminated", err)
	if list.Total != 1 {
		t.Fatalf("lọc status terminated: %d", list.Total)
	}
	if _, err := svc.List(ctx, owner, e.orgA.ID, OrgContractListQuery{Expiry: "x"}); err == nil {
		t.Error("expiry lạ phải bị từ chối")
	}

	sum, err := svc.Summary(ctx, owner, e.orgA.ID)
	orgNoErr(t, "Summary", err)
	// active = chưa chấm dứt và chưa quá hạn: noEnd, soon, edge, ok. Đã chấm dứt và đã quá hạn không tính.
	if sum.ExpiringSoon != 2 || sum.Expired != 1 || sum.Active != 4 || sum.WindowDays != OrgContractExpiringDays {
		t.Errorf("summary sai: %+v", sum)
	}
	// Tổ chức khác không thấy số của A.
	sumB, err := svc.Summary(ctx, e.actor(e.ownerB), e.orgB.ID)
	orgNoErr(t, "Summary B", err)
	if sumB.ExpiringSoon != 0 || sumB.Expired != 0 || sumB.Active != 0 {
		t.Errorf("summary B lẫn dữ liệu A: %+v", sumB)
	}
}

func TestOrgContract_NghiepVuVaTep(t *testing.T) {
	e := newOrgContractEnv(t)
	svc := e.contractSvc()
	ctx := context.Background()
	owner := e.actor(e.a["owner"])
	profile := e.profile(e.orgA, e.member(e.orgA))

	bad := []dto.OrgContractRequest{
		{StaffProfileID: profile.ID, ContractType: "x", StartDate: "2026-01-01", PayScheme: model.OrgPayMonthlySalary, Amount: decimal.NewFromInt(1)},
		{StaffProfileID: profile.ID, ContractType: model.OrgContractVisiting, StartDate: "2026-01-01", PayScheme: "x", Amount: decimal.NewFromInt(1)},
		{StaffProfileID: profile.ID, ContractType: model.OrgContractVisiting, StartDate: "bad", PayScheme: model.OrgPayPerSession, Amount: decimal.NewFromInt(1)},
		{StaffProfileID: profile.ID, ContractType: model.OrgContractVisiting, StartDate: "2026-02-01", EndDate: orgStr("2026-01-01"), PayScheme: model.OrgPayPerSession, Amount: decimal.NewFromInt(1)},
		{StaffProfileID: profile.ID, ContractType: model.OrgContractVisiting, StartDate: "2026-01-01", PayScheme: model.OrgPayPerSession, Amount: decimal.Zero},
		{StaffProfileID: profile.ID, ContractType: model.OrgContractVisiting, StartDate: "2026-01-01", PayScheme: model.OrgPayRevenueShare, RevenueSharePercent: decimal.NewFromInt(101)},
		{StaffProfileID: profile.ID, ContractType: model.OrgContractVisiting, StartDate: "2026-01-01", PayScheme: model.OrgPayRevenueShare},
	}
	for i, r := range bad {
		if _, err := svc.Create(ctx, owner, e.orgA.ID, r); err == nil {
			t.Errorf("yêu cầu sai #%d phải bị từ chối", i)
		}
	}

	share, err := svc.Create(ctx, owner, e.orgA.ID, dto.OrgContractRequest{StaffProfileID: profile.ID, ContractType: model.OrgContractCollaborator,
		StartDate: "2026-01-01", PayScheme: model.OrgPayRevenueShare, RevenueSharePercent: decimal.RequireFromString("12.5"), Amount: decimal.NewFromInt(999)})
	orgNoErr(t, "revenue_share", err)
	if !share.Amount.IsZero() || !share.RevenueSharePercent.Equal(decimal.RequireFromString("12.5")) {
		t.Errorf("trả theo doanh thu phải đặt amount = 0: %+v", share)
	}
	c, err := svc.Create(ctx, owner, e.orgA.ID, e.contractReq(profile, nil))
	orgNoErr(t, "monthly", err)

	// Hồ sơ còn hợp đồng thì không xoá được.
	staffSvc := e.staffSvc()
	orgWantErr(t, "xoá hồ sơ còn hợp đồng", staffSvc.Delete(ctx, owner, e.orgA.ID, profile.ID), ErrOrgStaffHasContact)

	// Tệp: sai nội dung (đuôi pdf, ruột HTML) bị từ chối; đúng thì lưu ở bucket private; thay tệp xoá object cũ.
	_, err = svc.UploadFile(ctx, owner, e.orgA.ID, c.ID, orgFileHeader(t, "hd.pdf", []byte("<html><script>alert(1)</script></html>")))
	orgWantErr(t, "tệp giả pdf", err, ErrAttachmentTypeNotAllowed)
	_, err = svc.UploadFile(ctx, owner, e.orgA.ID, c.ID, nil)
	orgWantErr(t, "thiếu tệp", err, ErrAttachmentFileRequired)
	if e.store.count() != 0 {
		t.Fatalf("upload bị từ chối không được để object: %d", e.store.count())
	}
	withFile, err := svc.UploadFile(ctx, owner, e.orgA.ID, c.ID, orgFileHeader(t, "../../hd-1.pdf", orgPDFBytes))
	orgNoErr(t, "upload", err)
	if !withFile.HasFile || *withFile.FileName != "hd-1.pdf" || e.store.count() != 1 {
		t.Fatalf("sau upload: %+v objects=%d", withFile, e.store.count())
	}
	if _, err = svc.UploadFile(ctx, owner, e.orgA.ID, c.ID, orgFileHeader(t, "hd-2.pdf", orgPDFBytes)); err != nil || e.store.count() != 1 {
		t.Fatalf("thay tệp phải xoá object cũ: err=%v objects=%d", err, e.store.count())
	}
	if _, err := svc.FileURL(ctx, owner, e.orgA.ID, share.ID); err == nil {
		t.Error("hợp đồng chưa có tệp phải 404")
	}
	if _, err := svc.DeleteFile(ctx, owner, e.orgA.ID, c.ID); err != nil || e.store.count() != 0 {
		t.Fatalf("DeleteFile: err=%v objects=%d", err, e.store.count())
	}
	if _, err = svc.UploadFile(ctx, owner, e.orgA.ID, c.ID, orgFileHeader(t, "hd-3.pdf", orgPDFBytes)); err != nil {
		t.Fatal(err)
	}

	// Chấm dứt: không sửa nữa nhưng vẫn bổ sung tệp; xoá hợp đồng dọn tệp.
	_, err = svc.Terminate(ctx, owner, e.orgA.ID, c.ID)
	orgNoErr(t, "Terminate", err)
	_, err = svc.Update(ctx, owner, e.orgA.ID, c.ID, e.contractReq(profile, nil))
	orgWantErr(t, "sửa hợp đồng đã chấm dứt", err, ErrOrgContractTerminated)
	if again, err := svc.Terminate(ctx, owner, e.orgA.ID, c.ID); err != nil || again.TerminatedAt == nil {
		t.Errorf("chấm dứt lại phải idempotent: %v", err)
	}
	orgNoErr(t, "Delete", svc.Delete(ctx, owner, e.orgA.ID, c.ID))
	if e.store.count() != 0 {
		t.Errorf("xoá hợp đồng phải xoá tệp: %d object", e.store.count())
	}
	orgWantErr(t, "Delete lại", svc.Delete(ctx, owner, e.orgA.ID, c.ID), ErrOrgContractNotFound)
}

func TestOrgContract_ToChucHetHanPhiSanChiDoc(t *testing.T) {
	e := newOrgContractEnv(t)
	svc := e.contractSvc()
	owner := e.actor(e.a["owner"])
	holder := e.member(e.orgA)
	profile := e.profile(e.orgA, holder)
	c, err := svc.Create(context.Background(), owner, e.orgA.ID, e.contractReq(profile, nil))
	orgNoErr(t, "seed", err)
	locked := orgLockedCtx(e.orgA)

	_, err = svc.Create(locked, owner, e.orgA.ID, e.contractReq(profile, nil))
	orgWantErr(t, "Create khi khoá", err, ErrPartnerFeeExpiredManage)
	_, err = svc.Update(locked, owner, e.orgA.ID, c.ID, e.contractReq(profile, nil))
	orgWantErr(t, "Update khi khoá", err, ErrPartnerFeeExpiredManage)
	_, err = svc.Terminate(locked, owner, e.orgA.ID, c.ID)
	orgWantErr(t, "Terminate khi khoá", err, ErrPartnerFeeExpiredManage)
	_, err = svc.UploadFile(locked, owner, e.orgA.ID, c.ID, orgFileHeader(t, "hd.pdf", orgPDFBytes))
	orgWantErr(t, "UploadFile khi khoá", err, ErrPartnerFeeExpiredManage)
	orgWantErr(t, "Delete khi khoá", svc.Delete(locked, owner, e.orgA.ID, c.ID), ErrPartnerFeeExpiredManage)
	if _, err := svc.List(locked, owner, e.orgA.ID, OrgContractListQuery{}); err != nil {
		t.Errorf("List khi khoá vẫn đọc: %v", err)
	}
	if _, err := svc.ListMine(locked, e.actor(holder), e.orgA.ID, OrgContractListQuery{}); err != nil {
		t.Errorf("nhân sự vẫn xem hợp đồng của mình khi khoá: %v", err)
	}
	if _, err := svc.Summary(locked, owner, e.orgA.ID); err != nil {
		t.Errorf("Summary khi khoá vẫn đọc: %v", err)
	}
}
