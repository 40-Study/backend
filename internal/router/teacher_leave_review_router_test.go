package router

// Route duyệt đơn xin nghỉ của giảng viên (/leave-requests): route THẬT + AuthMiddleware THẬT (miniredis) + handler THẬT, chỉ
// service được fake. Kiểm đăng nhập, id sai, body sai/quá dài bị chặn ở handler, tham số tới đúng service, lỗi nghiệp vụ giữ
// nguyên status + code.

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

type leaveReviewCall struct {
	op        string
	actor     uuid.UUID
	isAdmin   bool
	requestID uuid.UUID
	classID   *uuid.UUID
	query     dto.TeacherLeaveReviewQuery
	status    string
	page      int
	pageSize  int
	req       dto.ReviewTeacherLeaveRequestDTO
	note      string
}

type leaveReviewFakeService struct {
	calls []leaveReviewCall
	err   error
	orgID *uuid.UUID // tổ chức của lớp trong đơn trả về (nil = lớp cá nhân)
}

var _ service.TeacherLeaveReviewServiceInterface = (*leaveReviewFakeService)(nil)

func (f *leaveReviewFakeService) List(_ context.Context, actorID uuid.UUID, isAdmin bool, q dto.TeacherLeaveReviewQuery) (*dto.TeacherLeaveRequestListDTO, error) {
	page, pageSize := q.Page, q.PageSize
	f.calls = append(f.calls, leaveReviewCall{op: "list", actor: actorID, isAdmin: isAdmin, classID: q.ClassID, query: q, status: q.Status, page: page, pageSize: pageSize})
	if f.err != nil {
		return nil, f.err
	}
	return &dto.TeacherLeaveRequestListDTO{Items: []dto.TeacherLeaveRequestDTO{}, Page: page, PageSize: pageSize}, nil
}

func (f *leaveReviewFakeService) Get(_ context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID) (*dto.TeacherLeaveRequestDTO, error) {
	f.calls = append(f.calls, leaveReviewCall{op: "get", actor: actorID, isAdmin: isAdmin, requestID: requestID})
	if f.err != nil {
		return nil, f.err
	}
	return &dto.TeacherLeaveRequestDTO{ID: requestID, Status: "pending"}, nil
}

func (f *leaveReviewFakeService) Approve(_ context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, req dto.ReviewTeacherLeaveRequestDTO) (*dto.TeacherLeaveRequestDTO, error) {
	f.calls = append(f.calls, leaveReviewCall{op: "approve", actor: actorID, isAdmin: isAdmin, requestID: requestID, req: req})
	if f.err != nil {
		return nil, f.err
	}
	return &dto.TeacherLeaveRequestDTO{ID: requestID, Status: "approved", OrganizationID: f.orgID, SubstituteTeacherID: f.substitute(req)}, nil
}

func (f *leaveReviewFakeService) Reject(_ context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, note string) (*dto.TeacherLeaveRequestDTO, error) {
	f.calls = append(f.calls, leaveReviewCall{op: "reject", actor: actorID, isAdmin: isAdmin, requestID: requestID, note: note})
	if f.err != nil {
		return nil, f.err
	}
	return &dto.TeacherLeaveRequestDTO{ID: requestID, Status: "rejected", OrganizationID: f.orgID}, nil
}

func (f *leaveReviewFakeService) SubstituteCandidates(_ context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, keyword string) ([]dto.LeaveSubstituteCandidateDTO, error) {
	f.calls = append(f.calls, leaveReviewCall{op: "candidates", actor: actorID, isAdmin: isAdmin, requestID: requestID, note: keyword})
	if f.err != nil {
		return nil, f.err
	}
	return []dto.LeaveSubstituteCandidateDTO{{ID: uuid.New(), UserName: "gv", Busy: true}}, nil
}

func (f *leaveReviewFakeService) substitute(req dto.ReviewTeacherLeaveRequestDTO) *uuid.UUID {
	if req.SubstituteTeacherID == nil {
		return nil
	}
	id, err := uuid.Parse(*req.SubstituteTeacherID)
	if err != nil {
		return nil
	}
	return &id
}

type leaveReviewRouteEnv struct {
	t      *testing.T
	app    *fiber.App
	svc    *leaveReviewFakeService
	audit  *auditSpyRouter
	userID uuid.UUID
	token  string
}

func newLeaveReviewRouteEnv(t *testing.T) *leaveReviewRouteEnv {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "leave-review-route-test-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}
	userID := uuid.New()
	if err := rdb.Set(context.Background(), constants.KeyUserVersion(userID.String()), int64(1), 0).Err(); err != nil {
		t.Fatalf("seed user_version: %v", err)
	}
	tok, _, err := utils.GenerateTokens(cfg, userID, uuid.New(), "TEACHER", nil, 1)
	if err != nil {
		t.Fatalf("GenerateTokens: %v", err)
	}
	svc := &leaveReviewFakeService{}
	app := fiber.New()
	// permChecker nil: isAdminActor fail-closed (false), nên mọi lời gọi tới service đều mang isAdmin=false.
	spy := &auditSpyRouter{}
	SetupTeacherLeaveReviewRoutes(app.Group("/api"), cfg, handler.NewTeacherLeaveReviewHandler(svc, nil), rdb, spy)
	return &leaveReviewRouteEnv{t: t, app: app, svc: svc, audit: spy, userID: userID, token: tok}
}

func (e *leaveReviewRouteEnv) do(method, path, bearer, body string) (int, map[string]any) {
	e.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := e.app.Test(req, -1)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestLeaveReviewRoutes_ChuaDangNhapBi401VaKhongToiService(t *testing.T) {
	e := newLeaveReviewRouteEnv(t)
	id := uuid.NewString()
	for _, r := range []struct{ method, path string }{
		{"GET", "/api/leave-requests"},
		{"GET", "/api/leave-requests/" + id},
		{"GET", "/api/leave-requests/" + id + "/substitute-candidates"},
		{"POST", "/api/leave-requests/" + id + "/approve"},
		{"POST", "/api/leave-requests/" + id + "/reject"},
	} {
		if code, _ := e.do(r.method, r.path, "", ""); code != fiber.StatusUnauthorized {
			t.Errorf("%s %s chưa đăng nhập = %d, muốn 401", r.method, r.path, code)
		}
	}
	if len(e.svc.calls) != 0 {
		t.Fatalf("service bị gọi %d lần khi chưa đăng nhập", len(e.svc.calls))
	}
}

func TestLeaveReviewRoutes_IdSaiDinhDangBi400(t *testing.T) {
	e := newLeaveReviewRouteEnv(t)
	for _, r := range []struct{ method, path string }{
		{"GET", "/api/leave-requests?class_id=khong-phai-uuid"},
		{"GET", "/api/leave-requests?organization_id=khong-phai-uuid"},
		{"GET", "/api/leave-requests?organization_id=" + uuid.Nil.String()},
		{"GET", "/api/leave-requests?teacher_id=khong-phai-uuid"},
		{"GET", "/api/leave-requests/khong-phai-uuid"},
		{"GET", "/api/leave-requests/khong-phai-uuid/substitute-candidates"},
		{"POST", "/api/leave-requests/khong-phai-uuid/approve"},
		{"POST", "/api/leave-requests/khong-phai-uuid/reject"},
	} {
		code, body := e.do(r.method, r.path, e.token, "")
		if code != fiber.StatusBadRequest || body["code"] != "ERR_INVALID_ID" {
			t.Errorf("%s %s = %d %v, muốn 400 ERR_INVALID_ID", r.method, r.path, code, body["code"])
		}
	}
	if len(e.svc.calls) != 0 {
		t.Fatalf("service bị gọi %d lần với id sai", len(e.svc.calls))
	}
}

func TestLeaveReviewRoutes_DanhSachTruyenDungBoLoc(t *testing.T) {
	e := newLeaveReviewRouteEnv(t)
	classID := uuid.New()
	code, _ := e.do("GET", "/api/leave-requests?class_id="+classID.String()+"&status=pending&page=2&page_size=5", e.token, "")
	if code != fiber.StatusOK || len(e.svc.calls) != 1 {
		t.Fatalf("GET danh sách = %d, calls=%d", code, len(e.svc.calls))
	}
	c := e.svc.calls[0]
	if c.op != "list" || c.actor != e.userID || c.isAdmin || c.classID == nil || *c.classID != classID || c.status != "pending" || c.page != 2 || c.pageSize != 5 {
		t.Fatalf("tham số tới service = %+v", c)
	}
	// Không gửi class_id: nil (mọi lớp người gọi duyệt được), trang mặc định 1/20.
	e.do("GET", "/api/leave-requests", e.token, "")
	if c := e.svc.calls[1]; c.classID != nil || c.page != 1 || c.pageSize != 20 || c.status != "" {
		t.Fatalf("mặc định = %+v", c)
	}
}

func TestLeaveReviewRoutes_DuyetTruyenNguoiDayThayVaGhiChu(t *testing.T) {
	e := newLeaveReviewRouteEnv(t)
	reqID, subID := uuid.New(), uuid.New()
	code, body := e.do("POST", "/api/leave-requests/"+reqID.String()+"/approve", e.token,
		`{"substitute_teacher_id":"`+subID.String()+`","note":"Đã sắp xếp"}`)
	if code != fiber.StatusOK {
		t.Fatalf("duyệt = %d %v", code, body)
	}
	c := e.svc.calls[0]
	if c.op != "approve" || c.requestID != reqID || c.actor != e.userID || c.req.SubstituteTeacherID == nil ||
		*c.req.SubstituteTeacherID != subID.String() || c.req.Note != "Đã sắp xếp" {
		t.Fatalf("tham số duyệt = %+v", c)
	}
	if data, _ := body["data"].(map[string]any); data["status"] != "approved" {
		t.Fatalf("data = %v", body["data"])
	}
	// Body rỗng vẫn duyệt được (giữ người dạy thay đã đề xuất).
	if code, _ := e.do("POST", "/api/leave-requests/"+reqID.String()+"/approve", e.token, ""); code != fiber.StatusOK {
		t.Fatalf("duyệt không body = %d", code)
	}
	if c := e.svc.calls[1]; c.req.SubstituteTeacherID != nil || c.req.Note != "" {
		t.Fatalf("duyệt không body tới service = %+v", c)
	}
}

func TestLeaveReviewRoutes_BodySaiHoacQuaDaiBiChanOHandler(t *testing.T) {
	e := newLeaveReviewRouteEnv(t)
	path := "/api/leave-requests/" + uuid.NewString()
	cases := []struct {
		name, path, body, code string
	}{
		{"người dạy thay không phải uuid", path + "/approve", `{"substitute_teacher_id":"abc"}`, "ERR_VALIDATION"},
		{"ghi chú quá 1000 ký tự", path + "/reject", `{"note":"` + strings.Repeat("a", 1001) + `"}`, "ERR_VALIDATION"},
		{"json hỏng", path + "/reject", `{"note":`, "ERR_INVALID_REQUEST"},
	}
	for _, c := range cases {
		code, body := e.do("POST", c.path, e.token, c.body)
		if code != fiber.StatusBadRequest || body["code"] != c.code {
			t.Errorf("%s: %d %v, muốn 400 %s", c.name, code, body["code"], c.code)
		}
	}
	if len(e.svc.calls) != 0 {
		t.Fatalf("service bị gọi %d lần với body sai", len(e.svc.calls))
	}
}

func TestLeaveReviewRoutes_TuChoiTruyenLyDo(t *testing.T) {
	e := newLeaveReviewRouteEnv(t)
	reqID := uuid.New()
	if code, _ := e.do("POST", "/api/leave-requests/"+reqID.String()+"/reject", e.token, `{"note":"Không đủ người dạy thay"}`); code != fiber.StatusOK {
		t.Fatalf("từ chối = %d", code)
	}
	if c := e.svc.calls[0]; c.op != "reject" || c.requestID != reqID || c.note != "Không đủ người dạy thay" {
		t.Fatalf("tham số từ chối = %+v", c)
	}
}

func TestLeaveReviewRoutes_LoiNghiepVuGiuNguyenStatusVaMa(t *testing.T) {
	cases := []*apperr.KnownError{
		apperr.ForbiddenCode(service.ErrTeacherLeaveSelfReviewCode, "x"),
		apperr.ForbiddenCode(service.ErrTeacherLeaveForbiddenCode, "x"),
		apperr.ConflictCode(service.ErrTeacherLeaveNotPendingCode, "x"),
		apperr.ConflictCode(service.ErrTeacherLeaveSubstituteBusyCode, "x"),
		apperr.BadRequestCode(service.ErrTeacherLeaveSubstituteCode, "x"),
		apperr.NotFound("x"),
	}
	for _, known := range cases {
		e := newLeaveReviewRouteEnv(t)
		e.svc.err = known
		code, body := e.do("POST", "/api/leave-requests/"+uuid.NewString()+"/approve", e.token, "")
		if code != known.Status || body["code"] != known.Code {
			t.Errorf("lỗi %s: %d %v, muốn %d %s", known.Code, code, body["code"], known.Status, known.Code)
		}
	}
}

func TestLeaveReviewRoutes_DanhSachLocTheoToChucGiangVienNgay(t *testing.T) {
	e := newLeaveReviewRouteEnv(t)
	orgID, teacherID := uuid.New(), uuid.New()
	code, _ := e.do("GET", "/api/leave-requests?organization_id="+orgID.String()+"&teacher_id="+teacherID.String()+
		"&from=2026-12-01&to=2026-12-31&status=approved", e.token, "")
	if code != fiber.StatusOK || len(e.svc.calls) != 1 {
		t.Fatalf("GET danh sách = %d, calls=%d", code, len(e.svc.calls))
	}
	q := e.svc.calls[0].query
	if q.OrganizationID == nil || *q.OrganizationID != orgID || q.TeacherID == nil || *q.TeacherID != teacherID ||
		q.From != "2026-12-01" || q.To != "2026-12-31" || q.Status != "approved" || q.ClassID != nil {
		t.Fatalf("bộ lọc tới service = %+v", q)
	}
}

// Nhật ký: quyết định trên lớp tổ chức ghi đúng 1 dòng gắn tổ chức của lớp; lớp cá nhân (người gọi không phải admin) không ghi;
// lỗi nghiệp vụ không ghi.
func TestLeaveReviewRoutes_NhatKyGanToChucCuaLop(t *testing.T) {
	e := newLeaveReviewRouteEnv(t)
	orgID, reqID, subID := uuid.New(), uuid.New(), uuid.New()
	e.svc.orgID = &orgID
	if code, _ := e.do("POST", "/api/leave-requests/"+reqID.String()+"/approve", e.token, `{"substitute_teacher_id":"`+subID.String()+`"}`); code != fiber.StatusOK {
		t.Fatalf("duyệt = %d", code)
	}
	got := e.audit.take()
	if len(got) != 1 {
		t.Fatalf("duyệt lớp tổ chức: %d dòng nhật ký, muốn 1", len(got))
	}
	en := got[0]
	if en.Action != "leave.approve" || en.TargetType != "teacher_leave_request" || en.TargetID != reqID.String() ||
		en.OrganizationID == nil || *en.OrganizationID != orgID || en.ActorID != e.userID || en.Metadata["substitute_teacher_id"] != subID.String() {
		t.Fatalf("dòng nhật ký = %+v", en)
	}
	if code, _ := e.do("POST", "/api/leave-requests/"+reqID.String()+"/reject", e.token, `{"note":"Không"}`); code != fiber.StatusOK {
		t.Fatalf("từ chối = %d", code)
	}
	if got := e.audit.take(); len(got) != 1 || got[0].Action != "leave.reject" || got[0].OrganizationID == nil || *got[0].OrganizationID != orgID {
		t.Fatalf("từ chối lớp tổ chức: %+v", got)
	}

	e.svc.orgID = nil
	e.do("POST", "/api/leave-requests/"+reqID.String()+"/approve", e.token, "")
	if got := e.audit.take(); len(got) != 0 {
		t.Fatalf("lớp cá nhân, người gọi không phải admin: %d dòng nhật ký, muốn 0", len(got))
	}

	e.svc.orgID, e.svc.err = &orgID, apperr.ConflictCode(service.ErrTeacherLeaveSubstituteBusyCode, "x")
	e.do("POST", "/api/leave-requests/"+reqID.String()+"/approve", e.token, "")
	if got := e.audit.take(); len(got) != 0 {
		t.Fatalf("lỗi nghiệp vụ: %d dòng nhật ký, muốn 0", len(got))
	}
}

func TestLeaveReviewRoutes_UngVienDayThayTruyenTuKhoa(t *testing.T) {
	e := newLeaveReviewRouteEnv(t)
	reqID := uuid.New()
	code, body := e.do("GET", "/api/leave-requests/"+reqID.String()+"/substitute-candidates?keyword=lan", e.token, "")
	if code != fiber.StatusOK {
		t.Fatalf("ứng viên = %d %v", code, body)
	}
	if c := e.svc.calls[0]; c.op != "candidates" || c.requestID != reqID || c.note != "lan" || c.actor != e.userID {
		t.Fatalf("tham số tới service = %+v", c)
	}
	data, _ := body["data"].(map[string]any)
	items, _ := data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["busy"] != true {
		t.Fatalf("data = %v", body["data"])
	}
}

// class_id = UUID rỗng giữ hành vi cũ: tới service (service trả 404), không bị handler chặn 400.
func TestLeaveReviewRoutes_ClassIDRongToiService(t *testing.T) {
	e := newLeaveReviewRouteEnv(t)
	if code, _ := e.do("GET", "/api/leave-requests?class_id="+uuid.Nil.String(), e.token, ""); code != fiber.StatusOK || len(e.svc.calls) != 1 {
		t.Fatalf("class_id rỗng = %d, calls=%d", code, len(e.svc.calls))
	}
}

// Ô chọn người dạy thay: tối đa 60 lần/phút mỗi user.
func TestLeaveReviewRoutes_UngVienCoHanMuc(t *testing.T) {
	e := newLeaveReviewRouteEnv(t)
	path := "/api/leave-requests/" + uuid.NewString() + "/substitute-candidates"
	for i := 0; i < 60; i++ {
		if code, _ := e.do("GET", path, e.token, ""); code != fiber.StatusOK {
			t.Fatalf("lần %d = %d", i+1, code)
		}
	}
	if code, _ := e.do("GET", path, e.token, ""); code != fiber.StatusTooManyRequests {
		t.Fatalf("lần 61 = %d, muốn 429", code)
	}
}
