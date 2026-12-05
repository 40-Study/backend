package router

// ORG-2.x (Postgres + route thật): học viên của tổ chức đi qua AuthMiddleware -> RequireOrgAnyPermission THẬT -> handler ->
// service -> Postgres (schema tạm). Chủ / quản trị / giáo vụ của tổ chức A đọc được; kế toán, giảng viên, học viên, người ngoài,
// chủ tổ chức B và chính chủ A khi đang chọn tổ chức khác đều 403; không token 401.

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
)

type orgStudentRouteEnv struct {
	*gd0RouteEnv
	orgB    model.Organization
	toks    map[string]string
	student model.User
	classA  model.Class
	classB  model.Class
	audit   *auditSpyRouter
	insight *service.StudentInsightService
}

func newOrgStudentRouteEnv(t *testing.T) *orgStudentRouteEnv {
	t.Helper()
	g := newGD0RouteEnv(t)
	e := &orgStudentRouteEnv{gd0RouteEnv: g, toks: map[string]string{}, audit: &auditSpyRouter{}}
	e.orgB = model.Organization{Name: "Student route B " + uuid.NewString()[:6]}
	e.must(e.db.Create(&e.orgB).Error)
	if _, err := repository.BackfillOrgRolePermissions(t.Context(), e.db); err != nil {
		t.Fatal(err)
	}
	for key, role := range map[string]string{"owner": repository.OrgOwnerRoleName, "admin": repository.OrgAdminRoleName,
		"academic": repository.OrgAcademicRoleName, "accountant": repository.OrgAccountantRoleName,
		"org-teacher": repository.OrgTeacherRoleName, "org-student": repository.OrgStudentRoleName} {
		u := e.user(key)
		e.grant(u, e.orgA, e.role(e.orgA, role))
		e.toks[key] = e.token(u, role, &e.orgA.ID)
	}
	ownerB := e.user("owner-b")
	e.grant(ownerB, e.orgB, e.role(e.orgB, repository.OrgOwnerRoleName))
	e.toks["owner-b"] = e.token(ownerB, repository.OrgOwnerRoleName, &e.orgB.ID)
	// Chủ tổ chức A nhưng token đang chọn tổ chức B (không "đứng vai" đúng tổ chức A).
	ownerA := e.user("owner-a-other-active")
	e.grant(ownerA, e.orgA, e.role(e.orgA, repository.OrgOwnerRoleName))
	e.toks["owner-a-wrong-active"] = e.token(ownerA, repository.OrgOwnerRoleName, &e.orgB.ID)
	e.toks["outsider"] = e.token(e.user("outsider"), "STUDENT", nil)

	e.classA = model.Class{Name: "Lớp A", Status: "active", OrganizationID: &e.orgA.ID}
	e.classB = model.Class{Name: "Lớp B", Status: "active", OrganizationID: &e.orgB.ID}
	e.must(e.db.Create(&e.classA).Error)
	e.must(e.db.Create(&e.classB).Error)
	e.student = e.user("stu")
	e.must(e.db.Create(&model.StudentClass{StudentID: e.student.ID, ClassID: e.classA.ID, Status: "active"}).Error)

	uorRepo := repository.NewUserOrganizationRoleRepository(e.db)
	pc := middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(e.db), repository.NewSystemRoleRepository(e.db), uorRepo, repository.NewRoleRepository(e.db))
	insight := service.NewStudentInsightService(e.db, repository.NewClassRepository(e.db), repository.NewCourseRepository(e.db), pc, nil)
	e.insight = insight
	SetupOrgStudentRoutes(e.app.Group("/api"), e.cfg, handler.NewOrgStudentHandler(service.NewOrgStudentService(insight)), handler.NewStudentInsightHandler(insight), e.rdb, pc)
	SetupOrgStudentAlertRoutes(e.app.Group("/api"), e.cfg, handler.NewStudentInsightHandler(insight), e.rdb, pc, e.audit)
	return e
}

func TestOrgStudentRoutes_Directory(t *testing.T) {
	e := newOrgStudentRouteEnv(t)
	path := "/api/organizations/" + e.orgA.ID.String() + "/students"

	for _, who := range []string{"owner", "admin", "academic"} {
		status, raw := e.do(e.toks[who], "GET", path, "")
		if status != fiber.StatusOK || !strings.Contains(raw, e.student.ID.String()) {
			t.Errorf("%s đọc danh bạ: %d %s, muốn 200 có học viên", who, status, raw)
		}
		if status, raw := e.do(e.toks[who], "GET", path+"/classes", ""); status != fiber.StatusOK || !strings.Contains(raw, "Lớp A") || strings.Contains(raw, "Lớp B") {
			t.Errorf("%s đọc lớp: %d %s, muốn 200 chỉ lớp A", who, status, raw)
		}
		if status, raw := e.do(e.toks[who], "GET", path+"?class_id="+e.classB.ID.String(), ""); status != fiber.StatusNotFound {
			t.Errorf("%s lọc theo lớp tổ chức B: %d %s, muốn 404", who, status, raw)
		}
		if status, _ := e.do(e.toks[who], "GET", path+"?sort=email", ""); status != fiber.StatusBadRequest {
			t.Errorf("%s sort sai: %d, muốn 400", who, status)
		}
	}
	for _, who := range []string{"accountant", "org-teacher", "org-student", "outsider", "owner-b", "owner-a-wrong-active"} {
		if status, raw := e.do(e.toks[who], "GET", path, ""); status != fiber.StatusForbidden {
			t.Errorf("%s đọc danh bạ A: %d %s, muốn 403", who, status, raw)
		}
	}
	// Chủ A không đọc được tổ chức B.
	if status, _ := e.do(e.toks["owner"], "GET", "/api/organizations/"+e.orgB.ID.String()+"/students", ""); status != fiber.StatusForbidden {
		t.Errorf("chủ A đọc tổ chức B: %d, muốn 403", status)
	}
	// Không token.
	resp, err := e.app.Test(httptest.NewRequest("GET", path, nil), -1)
	if err != nil || resp.StatusCode != fiber.StatusUnauthorized {
		t.Errorf("không token: %v %v, muốn 401", resp, err)
	}
	if status, _ := e.do(e.toks["owner"], "GET", "/api/organizations/not-a-uuid/students", ""); status != fiber.StatusBadRequest {
		t.Errorf("id tổ chức sai: %d, muốn 400", status)
	}
}

func TestOrgStudentRoutes_Profile(t *testing.T) {
	e := newOrgStudentRouteEnv(t)
	base := "/api/organizations/" + e.orgA.ID.String()
	profile := base + "/students/" + e.student.ID.String()

	for _, who := range []string{"owner", "admin", "academic"} {
		if status, raw := e.do(e.toks[who], "GET", profile, ""); status != fiber.StatusOK || !strings.Contains(raw, "\"fees_visible\"") || strings.Contains(raw, "\"streak\"") {
			t.Errorf("%s đọc hồ sơ: %d %s, muốn 200 có fees_visible và không có streak", who, status, raw)
		}
		for _, tab := range []string{"assignments", "attendance", "grades", "progress", "ai-evaluations"} {
			if status, raw := e.do(e.toks[who], "GET", base+"/student-insights/"+e.student.ID.String()+"/"+tab, ""); status != fiber.StatusOK {
				t.Errorf("%s đọc tab %s: %d %s, muốn 200", who, tab, status, raw)
			}
		}
		// Lớp của tổ chức B qua tab: 404, không dò được.
		if status, _ := e.do(e.toks[who], "GET", base+"/student-insights/"+e.student.ID.String()+"/grades?class_id="+e.classB.ID.String(), ""); status != fiber.StatusNotFound {
			t.Errorf("%s tab với lớp tổ chức B: %d, muốn 404", who, status)
		}
	}
	// Kế toán (ORG_FINANCE_VIEW, không có quyền đọc học viên): hồ sơ chỉ học phí + nhận diện; tab chi tiết vẫn 403.
	if status, raw := e.do(e.toks["accountant"], "GET", profile, ""); status != fiber.StatusOK || !strings.Contains(raw, `"fees_only":true`) ||
		!strings.Contains(raw, `"fees_visible":true`) || !strings.Contains(raw, `"classes":[]`) {
		t.Errorf("kế toán đọc hồ sơ: %d %s, muốn 200 chỉ học phí", status, raw)
	}
	for _, who := range []string{"accountant", "org-teacher", "org-student", "outsider", "owner-b", "owner-a-wrong-active"} {
		if who != "accountant" {
			if status, _ := e.do(e.toks[who], "GET", profile, ""); status != fiber.StatusForbidden {
				t.Errorf("%s đọc hồ sơ: %d, muốn 403", who, status)
			}
		}
		if status, _ := e.do(e.toks[who], "GET", base+"/student-insights/"+e.student.ID.String()+"/grades", ""); status != fiber.StatusForbidden {
			t.Errorf("%s đọc tab điểm: %d, muốn 403", who, status)
		}
	}
	// Học viên ngoài tổ chức A: 404; id sai: 400.
	other := e.user("not-in-a")
	if status, _ := e.do(e.toks["owner"], "GET", base+"/students/"+other.ID.String(), ""); status != fiber.StatusNotFound {
		t.Errorf("học viên ngoài tổ chức: %d, muốn 404", status)
	}
	if status, _ := e.do(e.toks["owner"], "GET", base+"/students/xyz", ""); status != fiber.StatusBadRequest {
		t.Errorf("id học viên sai: %d, muốn 400", status)
	}
	// /students/classes vẫn là route danh sách lớp, không bị :studentId nuốt.
	if status, raw := e.do(e.toks["owner"], "GET", base+"/students/classes", ""); status != fiber.StatusOK || !strings.Contains(raw, "Lớp A") {
		t.Errorf("/students/classes: %d %s", status, raw)
	}
}

// viewerToken: người chỉ có ORG_STUDENTS_VIEW (đọc được, không ghi được cảnh báo / ngưỡng).
func (e *orgStudentRouteEnv) viewerToken() string {
	e.t.Helper()
	r := model.Role{Name: "CHI_XEM_HOC_VIEN", OrganizationID: &e.orgA.ID, Status: model.RoleStatusActive}
	e.must(e.db.Create(&r).Error)
	var p model.Permission
	e.must(e.db.Where("name = ?", "ORG_STUDENTS_VIEW").First(&p).Error)
	e.must(e.db.Create(&model.RolePermission{RoleID: r.ID, PermissionID: p.ID}).Error)
	u := e.user("viewer")
	e.grant(u, e.orgA, r)
	return e.token(u, "CHI_XEM_HOC_VIEN", &e.orgA.ID)
}

func TestOrgStudentRoutes_AlertsAndThresholds(t *testing.T) {
	e := newOrgStudentRouteEnv(t)
	viewer := e.viewerToken()
	e.toks["viewer"] = viewer
	alert := model.StudentAlert{ClassID: e.classA.ID, StudentID: e.student.ID, Signal: model.StudentAlertSignalInactive, OccurrenceKey: "k1",
		Status: model.StudentAlertOpen, Reason: "test", DetectedAt: time.Now(), EvaluatedAt: time.Now()}
	e.must(e.db.Create(&alert).Error)
	otherAlert := model.StudentAlert{ClassID: e.classB.ID, StudentID: e.student.ID, Signal: model.StudentAlertSignalInactive, OccurrenceKey: "k2",
		Status: model.StudentAlertOpen, Reason: "test", DetectedAt: time.Now(), EvaluatedAt: time.Now()}
	e.must(e.db.Create(&otherAlert).Error)
	base := "/api/organizations/" + e.orgA.ID.String()

	// Đọc cảnh báo + ngưỡng: ba vai quản lý và người chỉ có ORG_STUDENTS_VIEW; còn lại 403.
	for _, who := range []string{"owner", "admin", "academic", "viewer"} {
		if status, raw := e.do(e.toks[who], "GET", base+"/student-alerts", ""); status != fiber.StatusOK || !strings.Contains(raw, alert.ID.String()) || strings.Contains(raw, otherAlert.ID.String()) {
			t.Errorf("%s đọc cảnh báo: %d %s, muốn 200 chỉ cảnh báo lớp A", who, status, raw)
		}
		if status, raw := e.do(e.toks[who], "GET", base+"/alert-thresholds", ""); status != fiber.StatusOK || !strings.Contains(raw, `"scope":"org"`) {
			t.Errorf("%s đọc ngưỡng org: %d %s", who, status, raw)
		}
	}
	for _, who := range []string{"accountant", "org-teacher", "org-student", "outsider", "owner-b", "owner-a-wrong-active"} {
		for _, path := range []string{"/student-alerts", "/alert-thresholds"} {
			if status, _ := e.do(e.toks[who], "GET", base+path, ""); status != fiber.StatusForbidden {
				t.Errorf("%s đọc %s: %d, muốn 403", who, path, status)
			}
		}
	}
	// Ghi (ngưỡng, tính lại, bỏ qua): chỉ ORG_STUDENT_ALERTS_MANAGE.
	for _, who := range []string{"viewer", "accountant", "org-teacher", "outsider", "owner-b"} {
		if status, _ := e.do(e.toks[who], "PUT", base+"/alert-thresholds", `{"absent_consecutive":3}`); status != fiber.StatusForbidden {
			t.Errorf("%s ghi ngưỡng org: %d, muốn 403", who, status)
		}
		if status, _ := e.do(e.toks[who], "POST", base+"/student-alerts/recompute", ""); status != fiber.StatusForbidden {
			t.Errorf("%s tính lại: %d, muốn 403", who, status)
		}
		if status, _ := e.do(e.toks[who], "POST", base+"/student-alerts/"+alert.ID.String()+"/dismiss", `{}`); status != fiber.StatusForbidden {
			t.Errorf("%s bỏ qua cảnh báo: %d, muốn 403", who, status)
		}
	}
	e.audit.take()
	if status, raw := e.do(e.toks["owner"], "PUT", base+"/alert-thresholds", `{"absent_consecutive":3}`); status != fiber.StatusOK || !strings.Contains(raw, `"absent_consecutive":3`) {
		t.Errorf("chủ ghi ngưỡng org: %d %s", status, raw)
	}
	if got := e.audit.take(); len(got) != 1 || got[0].Action != model.AuditActionStudentAlertThresholdUpdate ||
		got[0].OrganizationID == nil || *got[0].OrganizationID != e.orgA.ID || got[0].TargetType != "organization" {
		t.Errorf("nhật ký sửa ngưỡng org: %+v, muốn 1 dòng student_alert_threshold.update gắn tổ chức A", got)
	}
	if status, _ := e.do(e.toks["owner"], "PUT", base+"/alert-thresholds", `{"absent_consecutive":99}`); status != fiber.StatusBadRequest {
		t.Errorf("ngưỡng ngoài miền: %d, muốn 400", status)
	}
	e.audit.take()
	// Không gắn hàng đợi Asynq: chạy đồng bộ, 200 kèm bộ đếm (queued=false).
	if status, raw := e.do(e.toks["academic"], "POST", base+"/student-alerts/recompute", ""); status != fiber.StatusOK || !strings.Contains(raw, `"classes":1`) || !strings.Contains(raw, `"queued":false`) {
		t.Errorf("giáo vụ tính lại toàn tổ chức: %d %s", status, raw)
	}
	if got := e.audit.take(); len(got) != 1 || got[0].Action != model.AuditActionStudentAlertRecompute || got[0].OrganizationID == nil || *got[0].OrganizationID != e.orgA.ID {
		t.Errorf("nhật ký tính lại: %+v", got)
	}
	if status, raw := e.do(e.toks["owner"], "POST", base+"/student-alerts/"+otherAlert.ID.String()+"/dismiss", `{}`); status != fiber.StatusNotFound {
		t.Errorf("bỏ qua cảnh báo tổ chức B: %d %s, muốn 404", status, raw)
	}
	if status, raw := e.do(e.toks["academic"], "POST", base+"/student-alerts/"+alert.ID.String()+"/dismiss", `{"note":"đã gọi phụ huynh"}`); status != fiber.StatusOK {
		t.Errorf("giáo vụ bỏ qua cảnh báo: %d %s", status, raw)
	}
	// Ngưỡng cấp lớp: lớp tổ chức B qua route tổ chức A là 404.
	if status, _ := e.do(e.toks["owner"], "GET", base+"/alert-thresholds/classes/"+e.classB.ID.String(), ""); status != fiber.StatusNotFound {
		t.Errorf("ngưỡng lớp tổ chức B: %d, muốn 404", status)
	}
	if status, raw := e.do(e.toks["owner"], "GET", base+"/alert-thresholds/classes/"+e.classA.ID.String(), ""); status != fiber.StatusOK || !strings.Contains(raw, `"absent_consecutive":3`) {
		t.Errorf("ngưỡng lớp A kế thừa org=3: %d %s", status, raw)
	}
}

// Tính lại toàn tổ chức khi có hàng đợi: 202 (queued / deduped ghi vào nhật ký), xếp lỗi 503 ERR_QUEUE_UNAVAILABLE (không ghi
// nhật ký, không chạy đồng bộ). Nhật ký ngưỡng cấp học viên mang class_id.
func TestOrgStudentRoutes_RecomputeQueueAndAuditMeta(t *testing.T) {
	e := newOrgStudentRouteEnv(t)
	base := "/api/organizations/" + e.orgA.ID.String()
	var enqueueErr error
	e.insight.SetOrgAlertRecomputeEnqueuer(func(context.Context, uuid.UUID) error { return enqueueErr })
	e.audit.take()

	// Service không gắn SweepLocker: không có hạn mức 1 lần/phút giữa các lượt.
	for _, tc := range []struct {
		err     error
		deduped bool
	}{{nil, false}, {service.ErrOrgAlertRecomputeQueued, true}} {
		enqueueErr = tc.err
		status, raw := e.do(e.toks["owner"], "POST", base+"/student-alerts/recompute", "")
		if status != fiber.StatusAccepted || !strings.Contains(raw, `"queued":true`) {
			t.Fatalf("có hàng đợi: %d %s, muốn 202 queued", status, raw)
		}
		got := e.audit.take()
		if len(got) != 1 || got[0].Metadata["queued"] != true || got[0].Metadata["deduped"] != tc.deduped {
			t.Errorf("nhật ký tính lại phải có queued/deduped=%v: %+v", tc.deduped, got)
		}
	}
	enqueueErr = errors.New("redis down")
	if status, raw := e.do(e.toks["owner"], "POST", base+"/student-alerts/recompute", ""); status != fiber.StatusServiceUnavailable || !strings.Contains(raw, "ERR_QUEUE_UNAVAILABLE") {
		t.Errorf("xếp lỗi: %d %s, muốn 503 ERR_QUEUE_UNAVAILABLE", status, raw)
	}
	if got := e.audit.take(); len(got) != 0 {
		t.Errorf("503 không ghi nhật ký: %+v", got)
	}

	if status, raw := e.do(e.toks["owner"], "PUT", base+"/alert-thresholds/classes/"+e.classA.ID.String()+"/students/"+e.student.ID.String(), `{"absent_consecutive":3}`); status != fiber.StatusOK {
		t.Fatalf("sửa ngưỡng học viên: %d %s", status, raw)
	}
	if got := e.audit.take(); len(got) != 1 || got[0].TargetID != e.student.ID.String() || got[0].Metadata["class_id"] != e.classA.ID.String() {
		t.Errorf("nhật ký ngưỡng học viên phải có class_id: %+v", got)
	}
}
