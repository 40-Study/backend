package router

// Danh sách đơn xin nghỉ của giảng viên theo tổ chức (route thật, Postgres thật): chủ / quản trị / giáo vụ của tổ chức xem và duyệt
// được; kế toán, giảng viên tổ chức, người ngoài và chủ tổ chức khác bị chặn. Danh sách chỉ có đơn của lớp thuộc đúng tổ chức trên
// URL (không lẫn lớp cá nhân hay tổ chức khác) và không có đơn của chính người xem.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
)

func leaveListIDs(t *testing.T, raw string) map[string]bool {
	t.Helper()
	var b struct {
		Data dto.TeacherLeaveRequestListDTO `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		t.Fatalf("danh sách đơn không đọc được: %v %s", err, raw)
	}
	out := map[string]bool{}
	for _, it := range b.Data.Items {
		out[it.ID.String()] = true
	}
	if int(b.Data.Total) != len(out) {
		t.Errorf("total=%d nhưng có %d dòng: %s", b.Data.Total, len(out), raw)
	}
	return out
}

func TestOrgLeaveList_PhanQuyenVaPhamViTheoToChuc(t *testing.T) {
	g := newGD0RouteEnv(t)
	a := g.orgA
	b := model.Organization{Name: "Leave B " + uuid.NewString()[:6]}
	g.must(g.db.Create(&b).Error)
	if _, err := repository.BackfillOrgRolePermissions(t.Context(), g.db); err != nil {
		t.Fatal(err)
	}
	tok := func(name string, org model.Organization, role string) (model.User, string) {
		u := g.user(name)
		g.grant(u, org, g.role(org, role))
		return u, g.token(u, role, &org.ID)
	}
	owner, ownerTok := tok("owner", a, repository.OrgOwnerRoleName)
	_, adminTok := tok("orgadmin", a, repository.OrgAdminRoleName)
	_, academicTok := tok("academic", a, repository.OrgAcademicRoleName)
	_, accountantTok := tok("accountant", a, repository.OrgAccountantRoleName)
	_, teacherTok := tok("teacherorg", a, repository.OrgTeacherRoleName)
	_, ownerBTok := tok("ownerb", b, repository.OrgOwnerRoleName)
	outsiderTok := g.token(g.user("outsider"), "STUDENT", nil)
	var sys model.SystemRole
	g.must(g.db.Where("name = ?", "SYSTEM_ADMIN").First(&sys).Error)
	sysUser := g.user("sysadmin")
	g.must(g.db.Create(&model.UserSystemRole{UserID: sysUser.ID, SystemRoleID: sys.ID, Status: model.UserSystemRoleStatusActive}).Error)
	sysTok := g.token(sysUser, "SYSTEM_ADMIN", nil)

	pc := middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(g.db), repository.NewSystemRoleRepository(g.db),
		repository.NewUserOrganizationRoleRepository(g.db), repository.NewRoleRepository(g.db))
	classRepo, courseRepo := repository.NewClassRepository(g.db), repository.NewCourseRepository(g.db)
	review := service.NewTeacherLeaveReviewService(repository.NewTeacherLeaveRequestRepository(g.db), classRepo, courseRepo, repository.NewTeacherRepository(g.db), pc, nil)
	h := handler.NewTeacherLeaveReviewHandler(review, pc)
	SetupOrgLeaveReviewRoutes(g.app.Group("/api"), g.cfg, h, pc, g.rdb)
	SetupTeacherLeaveReviewRoutes(g.app.Group("/api"), g.cfg, h, g.rdb)

	// Mỗi lớp một buổi tương lai và một đơn của giảng viên chính lớp đó.
	day := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	n := 0
	mk := func(name string, org *model.Organization, teacher model.User, createdBy *uuid.UUID, status string) (model.Class, string) {
		n++
		c := model.Class{Name: name, Status: "active", CreatedBy: createdBy}
		if org != nil {
			c.OrganizationID = &org.ID
		}
		g.must(g.db.Create(&c).Error)
		g.must(g.db.Create(&model.TeacherClass{TeacherID: teacher.ID, ClassID: c.ID, Role: "primary"}).Error)
		s := model.ClassSession{ClassID: c.ID, SessionNumber: n, Date: day.AddDate(0, 0, n), StartTime: "09:00", EndTime: "10:00", Status: model.SessionScheduled}
		g.must(g.db.Create(&s).Error)
		r := model.TeacherLeaveRequest{TeacherID: teacher.ID, SessionID: s.ID, Reason: "Việc gia đình", Status: status}
		g.must(g.db.Create(&r).Error)
		return c, r.ID.String()
	}
	t1, t2, t3, t4 := g.user("t1"), g.user("t2"), g.user("t3"), g.user("t4")
	classA1, reqA1 := mk("Lớp A1", &a, t1, nil, "pending")
	_, reqA2 := mk("Lớp A2", &a, t4, nil, "approved")
	_, reqB := mk("Lớp B", &b, t2, nil, "pending")
	// Lớp cá nhân do chủ tổ chức tạo: /leave-requests thấy, danh sách theo tổ chức thì không.
	_, reqPersonal := mk("Lớp cá nhân", nil, t3, &owner.ID, "pending")
	// Đơn của chính chủ tổ chức (dạy một lớp của A) không hiện cho chính họ.
	_, reqOwn := mk("Lớp A3 của chủ", &a, owner, nil, "pending")

	pathA := "/api/organizations/" + a.ID.String() + "/leave-requests"
	for name, tok := range map[string]string{"ORG_OWNER": ownerTok, "ORG_ADMIN": adminTok, "ORG_ACADEMIC": academicTok, "admin hệ thống": sysTok} {
		status, raw := g.do(tok, "GET", pathA, "")
		if status != fiber.StatusOK {
			t.Errorf("%s xem đơn: %d %s, muốn 200", name, status, raw)
			continue
		}
		got := leaveListIDs(t, raw)
		for _, want := range []string{reqA1, reqA2} {
			if !got[want] {
				t.Errorf("%s: thiếu đơn %s của lớp trong tổ chức", name, want)
			}
		}
		if got[reqB] || got[reqPersonal] {
			t.Errorf("%s: lẫn đơn của tổ chức khác hoặc lớp cá nhân: %v", name, got)
		}
		// Đơn của chủ tổ chức: chính họ không thấy (không ai tự duyệt đơn của mình), người khác trong tổ chức thấy.
		if (name == "ORG_OWNER") == got[reqOwn] {
			t.Errorf("%s: đơn của chủ tổ chức hiện=%v, sai", name, got[reqOwn])
		}
	}
	for name, tok := range map[string]string{"ORG_ACCOUNTANT": accountantTok, "ORG_TEACHER": teacherTok, "người ngoài": outsiderTok, "chủ tổ chức B": ownerBTok} {
		if status, raw := g.do(tok, "GET", pathA, ""); status != fiber.StatusForbidden {
			t.Errorf("%s xem đơn tổ chức A: %d %s, muốn 403", name, status, raw)
		}
	}
	// Chủ tổ chức B chỉ thấy đơn của B.
	status, raw := g.do(ownerBTok, "GET", "/api/organizations/"+b.ID.String()+"/leave-requests", "")
	if got := leaveListIDs(t, raw); status != fiber.StatusOK || len(got) != 1 || !got[reqB] {
		t.Errorf("chủ B: %d %s, muốn đúng đơn của B", status, raw)
	}

	// Lọc theo trạng thái và lớp; trạng thái lạ 400; lớp của tổ chức khác không ra gì.
	_, raw = g.do(ownerTok, "GET", pathA+"?status=pending", "")
	if got := leaveListIDs(t, raw); !got[reqA1] || got[reqA2] {
		t.Errorf("lọc pending: %s", raw)
	}
	_, raw = g.do(ownerTok, "GET", pathA+"?class_id="+classA1.ID.String(), "")
	if got := leaveListIDs(t, raw); len(got) != 1 || !got[reqA1] {
		t.Errorf("lọc theo lớp: %s", raw)
	}
	var classB model.Class
	g.must(g.db.Where("organization_id = ?", b.ID).First(&classB).Error)
	_, raw = g.do(ownerTok, "GET", pathA+"?class_id="+classB.ID.String(), "")
	if got := leaveListIDs(t, raw); len(got) != 0 {
		t.Errorf("lớp của tổ chức khác lọt vào danh sách: %s", raw)
	}
	if status, raw := g.do(ownerTok, "GET", pathA+"?status=bậy", ""); status != fiber.StatusBadRequest || !strings.Contains(raw, "ERR_INVALID_STATUS") {
		t.Errorf("trạng thái lạ: %d %s, muốn 400 ERR_INVALID_STATUS", status, raw)
	}

	// Duyệt qua route có sẵn bằng quyền tổ chức: giáo vụ duyệt đơn chờ, danh sách approved thấy nó; kế toán bị chặn.
	if status, raw := g.do(accountantTok, "POST", "/api/leave-requests/"+reqA1+"/approve", "{}"); status == fiber.StatusOK {
		t.Errorf("kế toán duyệt đơn: %d %s, muốn bị chặn", status, raw)
	}
	if status, raw := g.do(academicTok, "POST", "/api/leave-requests/"+reqA1+"/approve", "{}"); status != fiber.StatusOK {
		t.Fatalf("giáo vụ duyệt đơn: %d %s", status, raw)
	}
	_, raw = g.do(academicTok, "GET", pathA+"?status=approved", "")
	if got := leaveListIDs(t, raw); !got[reqA1] || !got[reqA2] {
		t.Errorf("sau khi duyệt, danh sách approved: %s", raw)
	}
}
