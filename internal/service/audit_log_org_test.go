package service

// GD0 B0c: phần thuần của nhật ký tổ chức (repo giả) — Record chép organization_id, ListForOrganization ép bộ lọc tổ chức
// và chỉ nhận mã hành động thuộc model.OrgAuditActions.

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestAuditService_Record_ChepOrganizationID(t *testing.T) {
	repo := &auditFakeRepo{}
	svc := NewAuditLogService(repo)
	org := uuid.New()
	nilOrg := uuid.Nil
	for _, e := range []model.AuditEntry{
		{ActorID: uuid.New(), Action: model.AuditActionOrgRoleCreate, OrganizationID: &org},
		{ActorID: uuid.New(), Action: model.AuditActionUserLock},
		{ActorID: uuid.New(), Action: model.AuditActionUserLock, OrganizationID: &nilOrg},
	} {
		if err := svc.Record(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	if got := repo.created[0].OrganizationID; got == nil || *got != org {
		t.Fatalf("dòng tổ chức: organization_id = %v, muốn %s", got, org)
	}
	if repo.created[1].OrganizationID != nil || repo.created[2].OrganizationID != nil {
		t.Fatalf("dòng không tổ chức (hoặc uuid.Nil) phải NULL: %v %v", repo.created[1].OrganizationID, repo.created[2].OrganizationID)
	}
}

func TestAuditService_ListForOrganization_EpToChucVaMaHanhDong(t *testing.T) {
	repo := &auditFakeRepo{}
	svc := NewAuditLogService(repo)
	org, actor := uuid.New(), uuid.New()
	_, err := svc.ListForOrganization(t.Context(), org, dto.AuditLogFilterDTO{
		Action: model.AuditActionOrgRoleCreate, ActorID: actor.String(), From: "2026-12-01", To: "2026-12-04",
	})
	if err != nil {
		t.Fatal(err)
	}
	f := repo.filter
	if f.OrganizationID == nil || *f.OrganizationID != org {
		t.Fatalf("bộ lọc tổ chức = %v, muốn %s", f.OrganizationID, org)
	}
	if f.Action != model.AuditActionOrgRoleCreate || f.ActorID == nil || *f.ActorID != actor || f.From == nil || f.To == nil {
		t.Fatalf("bộ lọc actor/action/ngày phải giữ nguyên: %+v", f)
	}

	// Mã hành động hệ thống (không ghi kèm tổ chức) là 400 trên nhật ký tổ chức.
	var bad *InvalidAuditFilterError
	if _, err := svc.ListForOrganization(t.Context(), org, dto.AuditLogFilterDTO{Action: model.AuditActionUserLock}); !errors.As(err, &bad) || bad.Field != "action" {
		t.Fatalf("action user.lock trên nhật ký tổ chức: err = %v, muốn InvalidAuditFilterError{action}", err)
	}
	if _, err := svc.ListForOrganization(t.Context(), uuid.Nil, dto.AuditLogFilterDTO{}); !errors.As(err, &bad) {
		t.Fatalf("tổ chức uuid.Nil: err = %v, muốn InvalidAuditFilterError", err)
	}

	// Danh sách admin không bị ép tổ chức.
	if _, err := svc.List(t.Context(), dto.AuditLogFilterDTO{}); err != nil {
		t.Fatal(err)
	}
	if repo.filter.OrganizationID != nil {
		t.Fatalf("GET /admin/audit-logs không được lọc theo tổ chức, có %v", repo.filter.OrganizationID)
	}
}

func TestOrgAuditActions_ThuocAuditActionsVaLaBanSao(t *testing.T) {
	for _, a := range model.OrgAuditActions {
		if !slices.Contains(model.AuditActions, a) {
			t.Errorf("%s nằm trong OrgAuditActions nhưng không có trong AuditActions", a)
		}
	}
	svc := NewAuditLogService(&auditFakeRepo{})
	got := svc.OrgActions()
	if !slices.Equal(got, model.OrgAuditActions) {
		t.Fatalf("OrgActions = %v", got)
	}
	got[0] = "x"
	if model.OrgAuditActions[0] == "x" {
		t.Fatal("OrgActions phải trả bản sao")
	}
}

type orgMaskFakeRepo struct {
	auditFakeRepo
	rows    []repository.AuditLogRow
	members []uuid.UUID
	// userNames: TargetName("user", id) cho id có trong bảng users.
	userNames map[uuid.UUID]string
	asked     []uuid.UUID
}

func (f *orgMaskFakeRepo) List(_ context.Context, flt repository.AuditLogFilter) ([]repository.AuditLogRow, int64, error) {
	f.filter = flt
	return f.rows, int64(len(f.rows)), nil
}

func (f *orgMaskFakeRepo) OrgMemberIDs(_ context.Context, _ uuid.UUID, ids []uuid.UUID) ([]uuid.UUID, error) {
	f.asked = ids
	return f.members, nil
}

func TestAuditService_ListForOrganization_AnThongTinNguoiNgoaiToChuc(t *testing.T) {
	member, outsider, admin := uuid.New(), uuid.New(), uuid.New()
	str := func(s string) *string { return &s }
	row := func(actor uuid.UUID, targetType string, targetID *string, meta string) repository.AuditLogRow {
		return repository.AuditLogRow{
			AuditLog:  model.AuditLog{ID: uuid.New(), ActorID: actor, Action: model.AuditActionUserOrgRoleAssign, TargetType: targetType, TargetID: targetID, IP: str("1.2.3.4"), Metadata: []byte(meta)},
			ActorName: str("Tên thật"), ActorEmail: str("a@x.test"),
		}
	}
	repo := &orgMaskFakeRepo{members: []uuid.UUID{member}, rows: []repository.AuditLogRow{
		// 0: thành viên làm, đối tượng là thành viên: giữ nguyên.
		row(member, "user", str(member.String()), `{"target_user_id":"`+member.String()+`","target_user_name":"TV","target_name":"TV"}`),
		// 1: quản trị hệ thống (ngoài tổ chức) làm, đối tượng ngoài tổ chức: che hết.
		row(admin, "user", str(outsider.String()), `{"target_user_id":"`+outsider.String()+`","target_user_name":"Người ngoài","target_name":"Người ngoài","role_name":"r"}`),
		// 2: target_user_name không kèm id: bỏ.
		row(member, "org_role", nil, `{"target_user_name":"Không rõ","target_name":"Vai"}`),
	}}
	out, err := NewAuditLogService(repo).ListForOrganization(t.Context(), uuid.New(), dto.AuditLogFilterDTO{})
	if err != nil {
		t.Fatal(err)
	}
	it := out.Items
	if it[0].Actor.Name != "Tên thật" || it[0].Actor.Email != "a@x.test" || it[0].IP == nil ||
		it[0].Metadata["target_user_name"] != "TV" || it[0].Metadata["target_name"] != "TV" {
		t.Errorf("dòng của thành viên bị che nhầm: %+v %+v", it[0].Actor, it[0].Metadata)
	}
	if it[1].Actor == nil || it[1].Actor.ID != nil || it[1].Actor.Name != "Quản trị hệ thống" || it[1].Actor.Email != "" || it[1].IP != nil || !it[1].ActorMasked {
		t.Errorf("người thực hiện ngoài tổ chức phải bị che (kể cả id): %+v ip=%v masked=%v", it[1].Actor, it[1].IP, it[1].ActorMasked)
	}
	// GD0 B0d: đối tượng ngoài tổ chức: không lộ id (target_id, metadata.target_user_id), có cờ target_masked.
	if !it[1].TargetMasked || it[1].TargetID != nil || it[1].Metadata["target_user_id"] != nil {
		t.Errorf("đối tượng ngoài tổ chức phải bị che id: masked=%v target_id=%v meta=%v", it[1].TargetMasked, it[1].TargetID, it[1].Metadata)
	}
	if it[0].ActorMasked || it[0].TargetMasked || it[0].Actor.ID == nil || *it[0].Actor.ID != member || it[0].TargetID == nil {
		t.Errorf("dòng thành viên không được gắn cờ che: %+v", it[0])
	}
	if it[2].TargetMasked {
		t.Errorf("dòng 2 không có người dùng là đối tượng, không gắn target_masked")
	}
	if _, ok := it[1].Metadata["target_user_name"]; ok {
		t.Errorf("tên người ngoài tổ chức lộ: %v", it[1].Metadata)
	}
	if _, ok := it[1].Metadata["target_name"]; ok || it[1].Metadata["role_name"] != "r" {
		t.Errorf("target_name của người ngoài phải bỏ, khoá khác giữ: %v", it[1].Metadata)
	}
	if _, ok := it[2].Metadata["target_user_name"]; ok || it[2].Metadata["target_name"] != "Vai" {
		t.Errorf("dòng 2: %v", it[2].Metadata)
	}

	// Danh sách admin không che gì.
	repo.asked = nil
	adminOut, err := NewAuditLogService(repo).List(t.Context(), dto.AuditLogFilterDTO{})
	if err != nil {
		t.Fatal(err)
	}
	if a := adminOut.Items[1]; a.ActorMasked || a.TargetMasked || a.Actor.ID == nil || *a.Actor.ID != admin || a.TargetID == nil {
		t.Errorf("GET /admin/audit-logs không được che id / gắn cờ: %+v", a)
	}
	if repo.asked != nil || adminOut.Items[1].Actor.Email != "a@x.test" || adminOut.Items[1].Metadata["target_user_name"] != "Người ngoài" {
		t.Errorf("GET /admin/audit-logs không được che: %+v %v", adminOut.Items[1].Actor, adminOut.Items[1].Metadata)
	}
}

// GD0 B0d: lọc actor_id là người ngoài tổ chức trả rỗng (không chạm bảng nhật ký), để không dò được id quản trị hệ thống;
// lọc theo thành viên vẫn chạy bình thường. Nhật ký admin không bị giới hạn.
func TestAuditService_ListForOrganization_LocActorNgoaiToChucTraRong(t *testing.T) {
	member, outsider := uuid.New(), uuid.New()
	repo := &orgMaskFakeRepo{members: []uuid.UUID{member}, rows: []repository.AuditLogRow{
		{AuditLog: model.AuditLog{ID: uuid.New(), ActorID: outsider, Action: model.AuditActionOrganizationUpdate, TargetType: "organization"}},
	}}
	svc := NewAuditLogService(repo)
	out, err := svc.ListForOrganization(t.Context(), uuid.New(), dto.AuditLogFilterDTO{ActorID: outsider.String()})
	if err != nil {
		t.Fatal(err)
	}
	if out.Total != 0 || len(out.Items) != 0 || repo.filter.ActorID != nil {
		t.Errorf("lọc actor ngoài tổ chức: total=%d items=%d (đã gọi List=%v), muốn rỗng và không truy vấn", out.Total, len(out.Items), repo.filter.ActorID != nil)
	}
	if _, err := svc.ListForOrganization(t.Context(), uuid.New(), dto.AuditLogFilterDTO{ActorID: member.String()}); err != nil {
		t.Fatal(err)
	}
	if repo.filter.ActorID == nil || *repo.filter.ActorID != member {
		t.Errorf("lọc actor là thành viên phải truy vấn với actor_id: %+v", repo.filter.ActorID)
	}
	repo.filter = repository.AuditLogFilter{}
	adminOut, err := svc.List(t.Context(), dto.AuditLogFilterDTO{ActorID: outsider.String()})
	if err != nil || adminOut.Total != 1 || repo.filter.ActorID == nil {
		t.Errorf("nhật ký admin lọc actor bất kỳ: %+v err=%v", adminOut, err)
	}
}

func (f *orgMaskFakeRepo) TargetName(_ context.Context, targetType string, id uuid.UUID) (string, error) {
	if targetType != "user" {
		return "", nil
	}
	return f.userNames[id], nil
}

// Review L7: lọc target_id là người dùng ngoài tổ chức (target_type = user, hoặc bỏ trống mà id là tài khoản) trả rỗng; id
// không phải tài khoản (vai trò, tổ chức) hoặc là thành viên thì lọc bình thường.
func TestAuditService_ListForOrganization_LocTargetNguoiNgoaiTraRong(t *testing.T) {
	member, outsider, roleID := uuid.New(), uuid.New(), uuid.New()
	repo := &orgMaskFakeRepo{members: []uuid.UUID{member}, userNames: map[uuid.UUID]string{member: "TV", outsider: "Ngoài"},
		rows: []repository.AuditLogRow{{AuditLog: model.AuditLog{ID: uuid.New(), ActorID: member, Action: model.AuditActionOrgRoleUpdate, TargetType: "org_role"}}}}
	svc := NewAuditLogService(repo)
	for _, c := range []struct {
		name       string
		q          dto.AuditLogFilterDTO
		wantRepoID string
	}{
		{"user ngoài", dto.AuditLogFilterDTO{TargetType: "user", TargetID: outsider.String()}, ""},
		{"bỏ trống loại, id tài khoản ngoài", dto.AuditLogFilterDTO{TargetID: outsider.String()}, ""},
		{"user thành viên", dto.AuditLogFilterDTO{TargetType: "user", TargetID: member.String()}, member.String()},
		{"bỏ trống loại, id vai trò", dto.AuditLogFilterDTO{TargetID: roleID.String()}, roleID.String()},
		{"loại khác", dto.AuditLogFilterDTO{TargetType: "org_role", TargetID: outsider.String()}, outsider.String()},
	} {
		repo.filter = repository.AuditLogFilter{}
		out, err := svc.ListForOrganization(t.Context(), uuid.New(), c.q)
		if err != nil {
			t.Fatal(err)
		}
		if c.wantRepoID == "" {
			if out.Total != 0 || repo.filter.TargetID != "" {
				t.Errorf("%s: phải rỗng không truy vấn, total=%d filter=%q", c.name, out.Total, repo.filter.TargetID)
			}
		} else if repo.filter.TargetID != c.wantRepoID {
			t.Errorf("%s: phải truy vấn với target_id, có %q", c.name, repo.filter.TargetID)
		}
	}
}
