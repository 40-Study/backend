package router

// GD1 B1d (Postgres + route thật): /organizations/:organization_id/branches, /rooms, /schedule.
//   - ma trận quyền: ORG_OWNER/ORG_ADMIN/ORG_ACADEMIC đọc + ghi; ORG_ACCOUNTANT, ORG_TEACHER không đọc không ghi (403);
//     vai tuỳ chỉnh chỉ ORG_CLASSES_VIEW đọc được, ghi 403; token đang chọn tổ chức khác: 403;
//   - chủ tổ chức B gọi URL của A: 403; id chi nhánh/phòng của A trên URL của B: 404;
//   - tổ chức hết hạn phí sàn: ghi 403 PLATFORM_FEE_EXPIRED, đọc vẫn được;
//   - ghi nhật ký kèm organization_id.

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
)

func TestOrgBranchRoutes_PermissionMatrixLeakAndFeeLock(t *testing.T) {
	e := newGD0RouteEnv(t)
	a := e.orgA
	b := model.Organization{Name: "B1d route B " + uuid.NewString()[:6]}
	e.must(e.db.Create(&b).Error)
	if _, err := repository.BackfillOrgRolePermissions(context.Background(), e.db); err != nil {
		t.Fatal(err)
	}

	// Vai tuỳ chỉnh chỉ có ORG_CLASSES_VIEW.
	viewer := model.Role{Name: "XEM_LOP", OrganizationID: &a.ID, Status: "active"}
	e.must(e.db.Create(&viewer).Error)
	var viewPerm model.Permission
	e.must(e.db.Where("name = ?", "ORG_CLASSES_VIEW").First(&viewPerm).Error)
	e.must(e.db.Create(&model.RolePermission{RoleID: viewer.ID, PermissionID: viewPerm.ID}).Error)

	users := map[string]model.User{}
	toks := map[string]string{}
	for _, r := range []string{repository.OrgOwnerRoleName, repository.OrgAdminRoleName, repository.OrgAcademicRoleName,
		repository.OrgAccountantRoleName, repository.OrgTeacherRoleName} {
		u := e.user(r)
		e.grant(u, a, e.role(a, r))
		users[r], toks[r] = u, e.token(u, r, &a.ID)
	}
	vu := e.user("viewer")
	e.grant(vu, a, viewer)
	toks["XEM_LOP"] = e.token(vu, "XEM_LOP", &a.ID)
	ownerB := e.user("ownerB")
	e.grant(ownerB, b, e.role(b, repository.OrgOwnerRoleName))
	ownerBTok := e.token(ownerB, repository.OrgOwnerRoleName, &b.ID)
	// Chủ A nhưng token đang chọn tổ chức B (cũng là thành viên B): không mượn quyền A được.
	e.grant(users[repository.OrgOwnerRoleName], b, e.role(b, repository.OrgTeacherRoleName))
	ownerAInB := e.token(users[repository.OrgOwnerRoleName], repository.OrgTeacherRoleName, &b.ID)

	// App riêng: lớp khoá phí sàn (checker giả, B đang khoá) + route chi nhánh thật.
	locked := map[string]bool{}
	repo := repository.NewOrgBranchRepository(e.db)
	pc := middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(e.db), repository.NewSystemRoleRepository(e.db),
		repository.NewUserOrganizationRoleRepository(e.db), repository.NewRoleRepository(e.db))
	rec := &auditSpyRouter{}
	e.app = fiber.New()
	e.app.Use(middleware.PlatformFeeLock(e.cfg, inventoryLockChecker{locked: locked}))
	SetupOrgBranchRoutes(e.app.Group("/api"), e.cfg, handler.NewOrgBranchHandler(service.NewOrgBranchService(repo), service.NewOrgScheduleService(repo)),
		e.rdb, pc, rec)

	base := "/api/organizations/" + a.ID.String()
	dataID := func(raw string) string {
		var body struct {
			Data struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(raw), &body)
		return body.Data.ID
	}

	// Ghi: OWNER/ADMIN/ACADEMIC được; ACCOUNTANT/TEACHER/XEM_LOP 403.
	var branchID string
	for i, r := range []string{repository.OrgOwnerRoleName, repository.OrgAdminRoleName, repository.OrgAcademicRoleName} {
		status, raw := e.do(toks[r], "POST", base+"/branches", fmt.Sprintf(`{"name":"Cơ sở %d","address":"Hà Nội"}`, i))
		if status != fiber.StatusCreated {
			t.Fatalf("%s tạo chi nhánh: %d %s", r, status, raw)
		}
		branchID = dataID(raw)
	}
	entries := rec.take()
	if len(entries) != 3 || entries[0].Action != model.AuditActionOrgBranchCreate || entries[0].OrganizationID == nil || *entries[0].OrganizationID != a.ID {
		t.Fatalf("nhật ký tạo chi nhánh: %+v", entries)
	}
	for _, r := range []string{repository.OrgAccountantRoleName, repository.OrgTeacherRoleName, "XEM_LOP"} {
		if status, raw := e.do(toks[r], "POST", base+"/branches", `{"name":"Không được"}`); status != fiber.StatusForbidden {
			t.Errorf("%s tạo chi nhánh: %d %s, muốn 403", r, status, raw)
		}
	}
	// Trùng tên: 409 mã ổn định.
	if status, raw := e.do(toks[repository.OrgAdminRoleName], "POST", base+"/branches", `{"name":"cơ sở 0"}`); status != fiber.StatusConflict || gd0Code(raw) != service.ErrOrgBranchNameTakenCode {
		t.Errorf("trùng tên chi nhánh: %d %s", status, raw)
	}
	status, raw := e.do(toks[repository.OrgAcademicRoleName], "POST", base+"/rooms", fmt.Sprintf(`{"branch_id":%q,"name":"P101","capacity":30}`, branchID))
	if status != fiber.StatusCreated {
		t.Fatalf("giáo vụ tạo phòng: %d %s", status, raw)
	}
	roomID := dataID(raw)

	// Đọc: OWNER/ADMIN/ACADEMIC/XEM_LOP được; ACCOUNTANT/TEACHER 403.
	for _, r := range []string{repository.OrgOwnerRoleName, repository.OrgAdminRoleName, repository.OrgAcademicRoleName, "XEM_LOP"} {
		for _, p := range []string{"/branches", "/branches/" + branchID, "/rooms", "/rooms/" + roomID, "/schedule?from=2026-12-01&to=2026-12-07"} {
			if status, raw := e.do(toks[r], "GET", base+p, ""); status != fiber.StatusOK {
				t.Errorf("%s GET %s: %d %s", r, p, status, raw)
			}
		}
	}
	for _, r := range []string{repository.OrgAccountantRoleName, repository.OrgTeacherRoleName} {
		for _, p := range []string{"/branches", "/rooms", "/schedule?from=2026-12-01&to=2026-12-07"} {
			if status, raw := e.do(toks[r], "GET", base+p, ""); status != fiber.StatusForbidden {
				t.Errorf("%s GET %s: %d %s, muốn 403", r, p, status, raw)
			}
		}
	}
	// Tổ chức khác: chủ B trên URL của A 403; chủ A đang chọn B cũng 403.
	for name, tok := range map[string]string{"chủ B": ownerBTok, "chủ A đang chọn B": ownerAInB} {
		if status, raw := e.do(tok, "GET", base+"/branches", ""); status != fiber.StatusForbidden {
			t.Errorf("%s đọc chi nhánh A: %d %s, muốn 403", name, status, raw)
		}
		if status, raw := e.do(tok, "DELETE", base+"/rooms/"+roomID, ""); status != fiber.StatusForbidden {
			t.Errorf("%s xoá phòng A: %d %s, muốn 403", name, status, raw)
		}
	}
	// Id của A trên URL của B (chủ B có quyền ở B): 404, danh sách B sạch.
	baseB := "/api/organizations/" + b.ID.String()
	for _, p := range []string{"/branches/" + branchID, "/rooms/" + roomID} {
		if status, raw := e.do(ownerBTok, "GET", baseB+p, ""); status != fiber.StatusNotFound {
			t.Errorf("B GET %s của A: %d %s, muốn 404", p, status, raw)
		}
		if status, raw := e.do(ownerBTok, "DELETE", baseB+p, ""); status != fiber.StatusNotFound {
			t.Errorf("B DELETE %s của A: %d %s, muốn 404", p, status, raw)
		}
	}
	if status, raw := e.do(ownerBTok, "POST", baseB+"/rooms", fmt.Sprintf(`{"branch_id":%q,"name":"Lấn"}`, branchID)); status != fiber.StatusBadRequest || gd0Code(raw) != service.ErrOrgBranchInvalidCode {
		t.Errorf("B tạo phòng vào chi nhánh A: %d %s, muốn 400 ERR_BRANCH_INVALID", status, raw)
	}
	if status, raw := e.do(ownerBTok, "GET", baseB+"/rooms", ""); status != fiber.StatusOK || dataLen(raw) != 0 {
		t.Errorf("danh sách phòng B: %d %s, muốn rỗng", status, raw)
	}

	// Chi nhánh còn phòng: 409 ERR_BRANCH_HAS_ROOMS.
	if status, raw := e.do(toks[repository.OrgAdminRoleName], "DELETE", base+"/branches/"+branchID, ""); status != fiber.StatusConflict || gd0Code(raw) != service.ErrOrgBranchHasRoomsCode {
		t.Errorf("xoá chi nhánh còn phòng: %d %s", status, raw)
	}
	// Lịch tổng: khoảng ngày sai 400.
	if status, raw := e.do(toks[repository.OrgAdminRoleName], "GET", base+"/schedule?from=2026-12-07&to=2026-12-01", ""); status != fiber.StatusBadRequest || gd0Code(raw) != service.ErrOrgScheduleRangeCode {
		t.Errorf("lịch tổng from > to: %d %s", status, raw)
	}

	// Khoá phí sàn tổ chức A: ghi 403 PLATFORM_FEE_EXPIRED, đọc vẫn được.
	locked["ORG:"+a.ID.String()] = true
	rec.take()
	for _, w := range [][3]string{
		{"POST", base + "/branches", `{"name":"Khi khoá"}`},
		{"PUT", base + "/rooms/" + roomID, `{"name":"Đổi"}`},
		{"DELETE", base + "/rooms/" + roomID, ""},
	} {
		if status, raw := e.do(toks[repository.OrgOwnerRoleName], w[0], w[1], w[2]); status != fiber.StatusForbidden || gd0Code(raw) != middleware.PlatformFeeLockedCode {
			t.Errorf("khoá phí %s %s: %d %s, muốn 403 %s", w[0], w[1], status, raw, middleware.PlatformFeeLockedCode)
		}
	}
	if n := len(rec.take()); n != 0 {
		t.Errorf("ghi bị khoá vẫn ghi %d dòng nhật ký", n)
	}
	if status, raw := e.do(toks[repository.OrgAcademicRoleName], "GET", base+"/rooms", ""); status != fiber.StatusOK || dataLen(raw) != 1 {
		t.Errorf("đọc khi khoá phí: %d %s", status, raw)
	}
	locked["ORG:"+a.ID.String()] = false

	// Hết khoá: xoá phòng rồi chi nhánh, nhật ký có tổ chức và id đích.
	// Đọc nhật ký ngay sau từng request: spy giữ chuỗi param zero-copy của Fiber, request sau ghi đè bộ đệm.
	if status, raw := e.do(toks[repository.OrgOwnerRoleName], "DELETE", base+"/rooms/"+roomID, ""); status != fiber.StatusOK {
		t.Fatalf("xoá phòng: %d %s", status, raw)
	}
	if entries = rec.take(); len(entries) != 1 || entries[0].Action != model.AuditActionOrgRoomDelete || entries[0].TargetID != roomID {
		t.Fatalf("nhật ký xoá phòng: %+v", entries)
	}
	if status, raw := e.do(toks[repository.OrgOwnerRoleName], "DELETE", base+"/branches/"+branchID, ""); status != fiber.StatusOK {
		t.Fatalf("xoá chi nhánh: %d %s", status, raw)
	}
	if entries = rec.take(); len(entries) != 1 || entries[0].Action != model.AuditActionOrgBranchDelete || entries[0].TargetID != branchID ||
		entries[0].OrganizationID == nil || *entries[0].OrganizationID != a.ID {
		t.Fatalf("nhật ký xoá chi nhánh: %+v", entries)
	}
}

func dataLen(raw string) int {
	var body struct {
		Data []json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal([]byte(raw), &body)
	return len(body.Data)
}
