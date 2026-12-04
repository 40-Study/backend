package handler

// GD0 B0d (không cần DB): kiểm dữ liệu vào của chuyển quyền sở hữu tổ chức, mã lỗi service ra HTTP, nhật ký gắn tổ chức.

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/service"
)

type fakeTransferSvc struct {
	calls    int
	err      error
	keepAs   string
	otp      string
	password string
	initOTP  string
	declined bool
}

func (f *fakeTransferSvc) out(orgID uuid.UUID) *dto.OrgOwnershipTransferDTO {
	return &dto.OrgOwnershipTransferDTO{OrganizationID: orgID.String(), From: dto.OrgOwnershipTransferUserDTO{ID: "from"},
		To: dto.OrgOwnershipTransferUserDTO{ID: "to", UserName: "nguoi-nhan"}, KeepAs: f.keepAs}
}

func (f *fakeTransferSvc) Request(_ context.Context, orgID, _, _ uuid.UUID, keepAs, password, initiatorOTP string) (*dto.OrgOwnershipTransferDTO, error) {
	f.calls++
	f.keepAs = keepAs
	f.password = password
	f.initOTP = initiatorOTP
	if f.err != nil {
		return nil, f.err
	}
	return f.out(orgID), nil
}
func (f *fakeTransferSvc) Get(_ context.Context, orgID, _ uuid.UUID) (*dto.OrgOwnershipTransferDTO, error) {
	f.calls++
	return f.out(orgID), f.err
}
func (f *fakeTransferSvc) Cancel(_ context.Context, orgID, _ uuid.UUID) (*dto.OrgOwnershipTransferDTO, bool, error) {
	f.calls++
	if f.err != nil {
		return nil, false, f.err
	}
	return f.out(orgID), f.declined, nil
}
func (f *fakeTransferSvc) Accept(_ context.Context, orgID, _ uuid.UUID, otp string) (*dto.OrgOwnershipTransferDTO, error) {
	f.calls++
	f.otp = otp
	if f.err != nil {
		return nil, f.err
	}
	return f.out(orgID), nil
}

type transferAuditSpy struct {
	mu      sync.Mutex
	entries []model.AuditEntry
}

func (s *transferAuditSpy) Record(_ context.Context, e model.AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, e)
	return nil
}

func newTransferApp(svc *fakeTransferSvc, spy *transferAuditSpy) *fiber.App {
	app := fiber.New()
	h := NewOrgOwnershipTransferHandler(svc)
	auth := func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() }
	app.Post("/o/:id/t", auth, middleware.Audit(spy, model.AuditActionOrganizationOwnershipTransferRequest, "organization", "id"), h.Request)
	app.Delete("/o/:id/t", auth, middleware.Audit(spy, model.AuditActionOrganizationOwnershipTransferCancel, "organization", "id"), h.Cancel)
	app.Post("/o/:id/t/accept", auth, middleware.Audit(spy, model.AuditActionOrganizationOwnershipTransferAccept, "organization", "id"), h.Accept)
	app.Post("/anon/:id/t", h.Request)
	return app
}

func callTransfer(t *testing.T, app *fiber.App, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return resp.StatusCode, m
}

func TestOrgOwnershipTransferHandler_KiemDuLieuVao(t *testing.T) {
	org := uuid.New().String()
	target := uuid.New().String()
	cases := []struct {
		name, method, path, body string
		want                     int
		code                     string
	}{
		{"org id sai", "POST", "/o/abc/t", `{"target_user_id":"` + target + `","keep_as":"none"}`, 400, "INVALID_ORGANIZATION_ID"},
		{"thiếu target", "POST", "/o/" + org + "/t", `{"keep_as":"none"}`, 400, "ERR_VALIDATION"},
		{"target không phải uuid", "POST", "/o/" + org + "/t", `{"target_user_id":"x","keep_as":"none"}`, 400, "ERR_VALIDATION"},
		{"keep_as sai", "POST", "/o/" + org + "/t", `{"target_user_id":"` + target + `","keep_as":"ADMIN"}`, 400, "ERR_VALIDATION"},
		{"thiếu keep_as", "POST", "/o/" + org + "/t", `{"target_user_id":"` + target + `"}`, 400, "ERR_VALIDATION"},
		{"body hỏng", "POST", "/o/" + org + "/t", `{`, 400, "ERR_VALIDATION"},
		{"initiator_otp chữ", "POST", "/o/" + org + "/t", `{"target_user_id":"` + target + `","keep_as":"none","initiator_otp":"12a456"}`, 400, "ERR_VALIDATION"},
		{"initiator_otp ngắn", "POST", "/o/" + org + "/t", `{"target_user_id":"` + target + `","keep_as":"none","initiator_otp":"12345"}`, 400, "ERR_VALIDATION"},
		{"otp chữ", "POST", "/o/" + org + "/t/accept", `{"otp":"12345a"}`, 400, "ERR_VALIDATION"},
		{"otp ngắn", "POST", "/o/" + org + "/t/accept", `{"otp":"12345"}`, 400, "ERR_VALIDATION"},
		{"thiếu otp", "POST", "/o/" + org + "/t/accept", `{}`, 400, "ERR_VALIDATION"},
		{"chưa đăng nhập", "POST", "/anon/" + org + "/t", `{"target_user_id":"` + target + `","keep_as":"none"}`, 401, ""},
	}
	for _, c := range cases {
		svc, spy := &fakeTransferSvc{}, &transferAuditSpy{}
		status, body := callTransfer(t, newTransferApp(svc, spy), c.method, c.path, c.body)
		if status != c.want || (c.code != "" && body["code"] != c.code) {
			t.Errorf("%s: %d %v, muốn %d %s", c.name, status, body, c.want, c.code)
		}
		if svc.calls != 0 || len(spy.entries) != 0 {
			t.Errorf("%s: không được gọi service/ghi nhật ký", c.name)
		}
	}
}

func TestOrgOwnershipTransferHandler_ThanhCongGhiNhatKyCoToChuc(t *testing.T) {
	org := uuid.New()
	for _, c := range []struct {
		method, path, body, action string
		status                     int
	}{
		{"POST", "/o/" + org.String() + "/t", `{"target_user_id":"` + uuid.NewString() + `","keep_as":"ORG_ADMIN"}`, model.AuditActionOrganizationOwnershipTransferRequest, 201},
		{"DELETE", "/o/" + org.String() + "/t", ``, model.AuditActionOrganizationOwnershipTransferCancel, 200},
		{"POST", "/o/" + org.String() + "/t/accept", `{"otp":" 123456 "}`, model.AuditActionOrganizationOwnershipTransferAccept, 200},
	} {
		svc, spy := &fakeTransferSvc{keepAs: "ORG_ADMIN"}, &transferAuditSpy{}
		status, body := callTransfer(t, newTransferApp(svc, spy), c.method, c.path, c.body)
		if status != c.status {
			t.Fatalf("%s %s: %d %v", c.method, c.path, status, body)
		}
		if len(spy.entries) != 1 {
			t.Fatalf("%s: %d dòng nhật ký", c.action, len(spy.entries))
		}
		e := spy.entries[0]
		if e.Action != c.action || e.OrganizationID == nil || *e.OrganizationID != org || e.Metadata["target_user_id"] != "to" {
			t.Errorf("%s: nhật ký %+v", c.action, e)
		}
		for k, v := range e.Metadata {
			if s, _ := v.(string); strings.Contains(s, "123456") || k == "otp" {
				t.Errorf("nhật ký chứa OTP: %v", e.Metadata)
			}
		}
	}
	svc := &fakeTransferSvc{}
	callTransfer(t, newTransferApp(svc, &transferAuditSpy{}), "POST", "/o/"+org.String()+"/t/accept", `{"otp":" 123456 "}`)
	if svc.otp != "123456" {
		t.Errorf("otp phải được cắt khoảng trắng: %q", svc.otp)
	}
}

func TestOrgOwnershipTransferHandler_LoiServiceRaMa(t *testing.T) {
	org := uuid.New().String()
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{service.ErrOwnershipTransferPasswordRequired, 400, "ERR_PASSWORD_REQUIRED"},
		{service.ErrOwnershipTransferInvalidPassword, 400, "ERR_INVALID_PASSWORD"},
		{service.ErrOwnershipTransferRoleMissing, 409, "ORG_DEFAULT_ROLE_MISSING"},
		{service.ErrOwnershipTransferOwnerOnly, 403, "ORG_OWNER_ONLY"},
		{service.ErrOwnershipTransferFeeLocked, 403, "PLATFORM_FEE_EXPIRED"},
		{service.ErrOwnershipTransferTargetNotMember, 400, "TRANSFER_TARGET_NOT_MEMBER"},
		{service.ErrOwnershipTransferNotFound, 404, "TRANSFER_NOT_FOUND"},
		{service.ErrDeleteOTPTooManyTries, 429, "ERR_OTP_TOO_MANY_ATTEMPTS"},
		{service.ErrLastOrgOwner, 409, "LAST_ORG_OWNER"},
	} {
		spy := &transferAuditSpy{}
		status, body := callTransfer(t, newTransferApp(&fakeTransferSvc{err: c.err}, spy), "POST", "/o/"+org+"/t/accept", `{"otp":"123456"}`)
		if status != c.status || body["code"] != c.code {
			t.Errorf("%v: %d %v, muốn %d %s", c.err, status, body, c.status, c.code)
		}
		if wantAudit := c.err == service.ErrDeleteOTPTooManyTries; (len(spy.entries) == 1) != wantAudit {
			t.Errorf("%v: %d dòng nhật ký (chỉ lần hết lượt nhập mã mới ghi)", c.err, len(spy.entries))
		}
	}
	status, body := callTransfer(t, newTransferApp(&fakeTransferSvc{err: context.DeadlineExceeded}, &transferAuditSpy{}), "POST", "/o/"+org+"/t/accept", `{"otp":"123456"}`)
	if status != 500 || strings.Contains(body["message"].(string), "deadline") {
		t.Errorf("lỗi lạ phải là 500 không lộ chi tiết: %d %v", status, body)
	}
}

// Review M2: mật khẩu chuyển tới service nguyên văn (không cắt), không vào nhật ký.
func TestOrgOwnershipTransferHandler_MatKhauKhongVaoNhatKy(t *testing.T) {
	svc, spy := &fakeTransferSvc{}, &transferAuditSpy{}
	status, body := callTransfer(t, newTransferApp(svc, spy), "POST", "/o/"+uuid.NewString()+"/t",
		`{"target_user_id":"`+uuid.NewString()+`","keep_as":"none","password":" Bi mat@123 "}`)
	if status != 201 || svc.password != " Bi mat@123 " {
		t.Fatalf("%d %v password=%q", status, body, svc.password)
	}
	raw, _ := json.Marshal(spy.entries)
	if strings.Contains(string(raw), "Bi mat") {
		t.Errorf("nhật ký chứa mật khẩu: %s", raw)
	}
}

// Review L8: người nhận từ chối -> nhật ký organization.ownership_transfer_decline, body declined=true.
func TestOrgOwnershipTransferHandler_TuChoiGhiNhatKyRieng(t *testing.T) {
	org := uuid.New()
	svc, spy := &fakeTransferSvc{declined: true}, &transferAuditSpy{}
	status, body := callTransfer(t, newTransferApp(svc, spy), "DELETE", "/o/"+org.String()+"/t", "")
	if status != 200 || body["declined"] != true {
		t.Fatalf("%d %v", status, body)
	}
	if len(spy.entries) != 1 || spy.entries[0].Action != model.AuditActionOrganizationOwnershipTransferDecline ||
		spy.entries[0].OrganizationID == nil || *spy.entries[0].OrganizationID != org {
		t.Fatalf("nhật ký từ chối: %+v", spy.entries)
	}
}

// Review L6: nhập mã sai / hết lượt ghi nhật ký tổ chức (status 400/429, result), không có mã; lỗi khác không ghi.
func TestOrgOwnershipTransferHandler_NhanThatBaiCoNhatKy(t *testing.T) {
	org := uuid.New()
	for _, c := range []struct {
		err    error
		status int
		result string
	}{
		{service.ErrDeleteOTPInvalid, 400, "invalid_otp"},
		{service.ErrDeleteOTPTooManyTries, 429, "too_many_attempts"},
		{service.ErrOwnershipTransferNotFound, 404, ""},
	} {
		spy := &transferAuditSpy{}
		status, _ := callTransfer(t, newTransferApp(&fakeTransferSvc{err: c.err}, spy), "POST", "/o/"+org.String()+"/t/accept", `{"otp":"654321"}`)
		if status != c.status {
			t.Fatalf("%v: status %d", c.err, status)
		}
		if c.result == "" {
			if len(spy.entries) != 0 {
				t.Errorf("%v: không được ghi nhật ký", c.err)
			}
			continue
		}
		if len(spy.entries) != 1 {
			t.Fatalf("%v: %d dòng nhật ký", c.err, len(spy.entries))
		}
		e := spy.entries[0]
		raw, _ := json.Marshal(e.Metadata)
		if e.Action != model.AuditActionOrganizationOwnershipTransferAccept || e.StatusCode != c.status || e.OrganizationID == nil ||
			*e.OrganizationID != org || e.Metadata["result"] != c.result || strings.Contains(string(raw), "654321") {
			t.Errorf("%v: nhật ký %+v", c.err, e)
		}
	}
}

// Review verify: người chuyển chưa có mật khẩu, lần đầu -> 202 {code: INITIATOR_OTP_SENT, message}, nhật ký request có
// result = initiator_otp_sent (không mã); lần sau initiator_otp chuyển nguyên văn tới service, không vào nhật ký.
func TestOrgOwnershipTransferHandler_OTPNguoiChuyen(t *testing.T) {
	org := uuid.New()
	svc, spy := &fakeTransferSvc{err: service.ErrOwnershipTransferInitiatorOTPSent}, &transferAuditSpy{}
	app := newTransferApp(svc, spy)
	status, body := callTransfer(t, app, "POST", "/o/"+org.String()+"/t", `{"target_user_id":"`+uuid.NewString()+`","keep_as":"none"}`)
	if status != 202 || body["code"] != "INITIATOR_OTP_SENT" || body["message"] == "" || body["data"] != nil {
		t.Fatalf("lần đầu: %d %v", status, body)
	}
	if len(spy.entries) != 1 || spy.entries[0].StatusCode != 202 || spy.entries[0].OrganizationID == nil || *spy.entries[0].OrganizationID != org ||
		spy.entries[0].Metadata["result"] != "initiator_otp_sent" {
		t.Fatalf("nhật ký lượt lấy mã: %+v", spy.entries)
	}
	svc.err = nil
	status, body = callTransfer(t, app, "POST", "/o/"+org.String()+"/t", `{"target_user_id":"`+uuid.NewString()+`","keep_as":"none","initiator_otp":"482913"}`)
	if status != 201 || svc.initOTP != "482913" {
		t.Fatalf("lần hai: %d %v initiator_otp=%q", status, body, svc.initOTP)
	}
	raw, _ := json.Marshal(spy.entries)
	if strings.Contains(string(raw), "482913") {
		t.Errorf("nhật ký chứa mã: %s", raw)
	}
}
