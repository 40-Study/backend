package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

// ============================================================================
// Stub service — implement CertificateServiceInterface, khong can DB/redis.
// ============================================================================

type stubCertificateService struct {
	getByIDFn func(ctx context.Context, id, viewerID uuid.UUID, isAdmin bool) (*dto.CertificateResponseDTO, error)
	listFn    func(ctx context.Context, userID uuid.UUID, page, pageSize int) (*dto.CertificateListDTO, error)
	verifyFn  func(ctx context.Context, number string) (*dto.VerifyCertificateResponseDTO, error)
	issueFn   func(ctx context.Context, userID, courseID, enrollmentID uuid.UUID) (*dto.CertificateResponseDTO, error)

	// Ghi lai tham so de assert phan trang
	gotPage     int
	gotPageSize int
}

func (s *stubCertificateService) IssueCertificate(ctx context.Context, userID, courseID, enrollmentID uuid.UUID) (*dto.CertificateResponseDTO, error) {
	if s.issueFn != nil {
		return s.issueFn(ctx, userID, courseID, enrollmentID)
	}
	return nil, errors.New("not used in these tests")
}

func (s *stubCertificateService) GetMyCertificates(ctx context.Context, userID uuid.UUID, page, pageSize int) (*dto.CertificateListDTO, error) {
	s.gotPage, s.gotPageSize = page, pageSize
	if s.listFn != nil {
		return s.listFn(ctx, userID, page, pageSize)
	}
	return &dto.CertificateListDTO{Data: []dto.CertificateResponseDTO{}}, nil
}

func (s *stubCertificateService) GetCertificateByID(ctx context.Context, id, viewerID uuid.UUID, isAdmin bool) (*dto.CertificateResponseDTO, error) {
	if s.getByIDFn != nil {
		return s.getByIDFn(ctx, id, viewerID, isAdmin)
	}
	return nil, service.ErrCertificateNotFound
}

func (s *stubCertificateService) VerifyCertificate(ctx context.Context, number string) (*dto.VerifyCertificateResponseDTO, error) {
	if s.verifyFn != nil {
		return s.verifyFn(ctx, number)
	}
	return nil, errors.New("certificate not found")
}

// ============================================================================
// Helpers
// ============================================================================

func sampleCert() *dto.CertificateResponseDTO {
	return &dto.CertificateResponseDTO{
		ID:                uuid.New(),
		UserID:            uuid.New(),
		UserName:          "Nguyen Van A",
		CourseID:          uuid.New(),
		CourseName:        "Lap trinh Go",
		EnrollmentID:      uuid.New(),
		CertificateNumber: "CERT-2026-0001",
		IssuedAt:          time.Now(),
		CreatedAt:         time.Now(),
	}
}

// decodeBody doc body thanh map de kiem tra dung ten field JSON that su tra ve.
func decodeBody(t *testing.T, r io.Reader) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.NewDecoder(r).Decode(&out); err != nil {
		t.Fatalf("khong parse duoc JSON response: %v", err)
	}
	return out
}

// ============================================================================
// VerifyCertificate — endpoint CONG KHAI, frontend phu thuoc truc tiep shape nay
// ============================================================================

func TestVerifyCertificate_ValidNumber(t *testing.T) {
	svc := &stubCertificateService{
		verifyFn: func(ctx context.Context, number string) (*dto.VerifyCertificateResponseDTO, error) {
			return &dto.VerifyCertificateResponseDTO{
				Valid:             true,
				CertificateNumber: number,
				UserName:          "Nguyen Van A",
				CourseName:        "Lap trinh Go",
				IssuedAt:          time.Now(),
			}, nil
		},
	}

	app := fiber.New()
	h := NewCertificateHandler(svc, nil)
	app.Get("/certificates/verify/:number", h.VerifyCertificate)

	resp, err := app.Test(httptest.NewRequest("GET", "/certificates/verify/CERT-2026-0001", nil))
	if err != nil {
		t.Fatalf("app.Test loi: %v", err)
	}
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d, muon 200", resp.StatusCode)
	}

	body := decodeBody(t, resp.Body)
	data, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("response thieu object 'data': %v", body)
	}

	// Cac field nay la contract voi web/src/services/certificate.service.ts.
	// Doi ten o day = vo frontend im lang (TS khong bat duoc).
	if data["valid"] != true {
		t.Errorf("valid = %v, muon true", data["valid"])
	}
	if data["user_name"] != "Nguyen Van A" {
		t.Errorf("user_name = %v", data["user_name"])
	}
	if data["course_name"] != "Lap trinh Go" {
		t.Errorf("course_name = %v", data["course_name"])
	}
	if _, exists := data["holder_name"]; exists {
		t.Error("khong duoc co 'holder_name' — frontend doc 'user_name'")
	}
	if _, exists := data["course_title"]; exists {
		t.Error("khong duoc co 'course_title' — frontend doc 'course_name'")
	}
}

func TestVerifyCertificate_NotFound(t *testing.T) {
	svc := &stubCertificateService{
		verifyFn: func(ctx context.Context, number string) (*dto.VerifyCertificateResponseDTO, error) {
			return nil, errors.New("certificate not found")
		},
	}

	app := fiber.New()
	h := NewCertificateHandler(svc, nil)
	app.Get("/certificates/verify/:number", h.VerifyCertificate)

	resp, _ := app.Test(httptest.NewRequest("GET", "/certificates/verify/SAI", nil))
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("status = %d, muon 404", resp.StatusCode)
	}

	// Endpoint cong khai: ma sai KHONG duoc lo thong tin nguoi hoc nao
	body := decodeBody(t, resp.Body)
	if _, exists := body["data"]; exists {
		t.Error("response loi khong duoc kem 'data'")
	}
}

// ============================================================================
// GetMyCertificates — shape phan trang ma frontend doc
// ============================================================================

func TestGetMyCertificates_ReturnsDataArrayNotCertificates(t *testing.T) {
	svc := &stubCertificateService{
		listFn: func(ctx context.Context, userID uuid.UUID, page, pageSize int) (*dto.CertificateListDTO, error) {
			return &dto.CertificateListDTO{
				Data:     []dto.CertificateResponseDTO{*sampleCert()},
				Total:    1,
				Page:     page,
				PageSize: pageSize,
			}, nil
		},
	}

	app := fiber.New()
	h := NewCertificateHandler(svc, nil)
	app.Get("/certificates", func(c *fiber.Ctx) error {
		c.Locals("user_id", uuid.New())
		return h.GetMyCertificates(c)
	})

	resp, _ := app.Test(httptest.NewRequest("GET", "/certificates?page=2&page_size=5", nil))
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d, muon 200", resp.StatusCode)
	}

	body := decodeBody(t, resp.Body)
	data, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("thieu 'data': %v", body)
	}

	// Mang nam o 'data', KHONG phai 'certificates' — day chinh la cho
	// frontend tung viet sai va doc ra undefined.
	if _, exists := data["data"]; !exists {
		t.Error("thieu mang 'data' trong CertificateListDTO")
	}
	if _, exists := data["certificates"]; exists {
		t.Error("khong duoc co 'certificates' — frontend doc 'data'")
	}

	if svc.gotPage != 2 || svc.gotPageSize != 5 {
		t.Errorf("phan trang khong duoc truyen xuong: page=%d page_size=%d", svc.gotPage, svc.gotPageSize)
	}
}

func TestGetMyCertificates_Unauthorized(t *testing.T) {
	app := fiber.New()
	h := NewCertificateHandler(&stubCertificateService{}, nil)
	// Khong set user_id trong Locals -> mo phong request thieu auth
	app.Get("/certificates", h.GetMyCertificates)

	resp, _ := app.Test(httptest.NewRequest("GET", "/certificates", nil))
	if resp.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("status = %d, muon 401", resp.StatusCode)
	}
}

// ============================================================================
// GetCertificateByID
// ============================================================================

func TestGetCertificateByID_InvalidUUID(t *testing.T) {
	app := fiber.New()
	h := NewCertificateHandler(&stubCertificateService{}, nil)
	app.Get("/certificates/:id", h.GetCertificateByID)

	resp, _ := app.Test(httptest.NewRequest("GET", "/certificates/khong-phai-uuid", nil))
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("status = %d, muon 400", resp.StatusCode)
	}
}

func TestGetCertificateByID_FlatFields(t *testing.T) {
	cert := sampleCert()
	svc := &stubCertificateService{
		getByIDFn: func(ctx context.Context, id, viewerID uuid.UUID, isAdmin bool) (*dto.CertificateResponseDTO, error) {
			return cert, nil
		},
	}

	app := fiber.New()
	h := NewCertificateHandler(svc, nil)
	app.Get("/certificates/:id", func(c *fiber.Ctx) error {
		c.Locals("user_id", cert.UserID)
		return h.GetCertificateByID(c)
	})

	resp, _ := app.Test(httptest.NewRequest("GET", "/certificates/"+uuid.New().String(), nil))
	body := decodeBody(t, resp.Body)
	data := body["data"].(map[string]any)

	// Field phang, khong long object — khop web/src/services/certificate.service.ts
	if data["course_name"] != "Lap trinh Go" {
		t.Errorf("course_name = %v", data["course_name"])
	}
	if _, exists := data["course"]; exists {
		t.Error("khong duoc long object 'course' — frontend doc 'course_name'")
	}
	if _, exists := data["pdf_url"]; exists {
		t.Error("khong duoc co 'pdf_url' — ten that la 'certificate_url'")
	}
}

// Handler phai truyen DUNG nguoi goi xuong service (service quyet dinh quyen) va doi
// ErrCertificateNotFound thanh 404 khong kem data — khong lo chung chi user khac.
func TestGetCertificateByID_RejectsDifferentUser(t *testing.T) {
	cert := sampleCert()
	caller := uuid.New()
	var gotViewer uuid.UUID
	gotAdmin := true
	svc := &stubCertificateService{
		getByIDFn: func(ctx context.Context, id, viewerID uuid.UUID, isAdmin bool) (*dto.CertificateResponseDTO, error) {
			gotViewer, gotAdmin = viewerID, isAdmin
			if viewerID != cert.UserID && !isAdmin {
				return nil, service.ErrCertificateNotFound
			}
			return cert, nil
		},
	}

	app := fiber.New()
	h := NewCertificateHandler(svc, nil)
	app.Get("/certificates/:id", func(c *fiber.Ctx) error {
		c.Locals("user_id", caller)
		return h.GetCertificateByID(c)
	})

	resp, _ := app.Test(httptest.NewRequest("GET", "/certificates/"+cert.ID.String(), nil))
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("status = %d, muon 404 de khong lo chung chi user khac", resp.StatusCode)
	}
	if gotViewer != caller {
		t.Errorf("viewerID truyen xuong service = %s, muon user_id nguoi goi %s", gotViewer, caller)
	}
	if gotAdmin {
		t.Error("permChecker nil thi isAdmin phai false (fail-closed)")
	}

	body := decodeBody(t, resp.Body)
	if _, exists := body["data"]; exists {
		t.Error("response IDOR khong duoc kem data chung chi")
	}
}

// Loi khong xac dinh (DB...) tra 500 chung, khong lo err.Error() ra client.
func TestGetCertificateByID_UnknownErrorIs500WithoutDetail(t *testing.T) {
	svc := &stubCertificateService{
		getByIDFn: func(ctx context.Context, id, viewerID uuid.UUID, isAdmin bool) (*dto.CertificateResponseDTO, error) {
			return nil, errors.New("pq: connection refused secret-host")
		},
	}

	app := fiber.New()
	h := NewCertificateHandler(svc, nil)
	app.Get("/certificates/:id", func(c *fiber.Ctx) error {
		c.Locals("user_id", uuid.New())
		return h.GetCertificateByID(c)
	})

	resp, _ := app.Test(httptest.NewRequest("GET", "/certificates/"+uuid.New().String(), nil))
	if resp.StatusCode != fiber.StatusInternalServerError {
		t.Fatalf("status = %d, muon 500", resp.StatusCode)
	}
	raw, _ := io.ReadAll(resp.Body)
	if strings.Contains(string(raw), "secret-host") {
		t.Errorf("response lo chi tiet loi noi bo: %s", raw)
	}
}

// Q9-PG-09: mã chứng chỉ dán vào URL kèm khoảng trắng (%20) đầu/cuối phải tra như mã sạch; mã chỉ toàn khoảng trắng bị từ chối.
// Bỏ url.PathUnescape + TrimSpace trong VerifyCertificate -> stub nhận "CERT-2026-0001%20", test ĐỎ.
func TestVerifyCertificate_TrimsEncodedWhitespace(t *testing.T) {
	var got string
	h := NewCertificateHandler(&stubCertificateService{
		verifyFn: func(ctx context.Context, number string) (*dto.VerifyCertificateResponseDTO, error) {
			got = number
			return &dto.VerifyCertificateResponseDTO{Valid: true, CertificateNumber: number}, nil
		},
	}, nil)
	app := fiber.New()
	app.Get("/certificates/verify/:number", h.VerifyCertificate)

	for _, path := range []string{
		"/certificates/verify/CERT-2026-0001%20",
		"/certificates/verify/%20CERT-2026-0001",
		"/certificates/verify/%20CERT-2026-0001%20%0A",
		"/certificates/verify/CERT-2026-0001",
	} {
		got = ""
		resp, err := app.Test(httptest.NewRequest("GET", path, nil))
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if resp.StatusCode != fiber.StatusOK || got != "CERT-2026-0001" {
			t.Errorf("%s: status=%d, service nhận %q, muốn 200 và \"CERT-2026-0001\"", path, resp.StatusCode, got)
		}
	}

	resp, err := app.Test(httptest.NewRequest("GET", "/certificates/verify/%20%20", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Errorf("mã chỉ toàn khoảng trắng: status=%d, muốn 400", resp.StatusCode)
	}
}

// Q10-PG-05: zero-width space/BOM/word joiner và NBSP (dán từ app chat, URL-encode thành %E2%80%8B...) phải bị bỏ trước
// khi tới service; mã chỉ toàn ký tự vô hình bị từ chối 400. Bỏ utils.NormalizeCertificateNumber khỏi handler -> ĐỎ.
func TestVerifyCertificate_StripsInvisibleCharacters(t *testing.T) {
	var got string
	h := NewCertificateHandler(&stubCertificateService{
		verifyFn: func(ctx context.Context, number string) (*dto.VerifyCertificateResponseDTO, error) {
			got = number
			return &dto.VerifyCertificateResponseDTO{Valid: true, CertificateNumber: number}, nil
		},
	}, nil)
	app := fiber.New()
	app.Get("/certificates/verify/:number", h.VerifyCertificate)

	for name, path := range map[string]string{
		"zero-width space cuối": "/certificates/verify/CERT-2026-0001%E2%80%8B",
		"BOM đầu":               "/certificates/verify/%EF%BB%BFCERT-2026-0001",
		"NBSP hai đầu":          "/certificates/verify/%C2%A0CERT-2026-0001%C2%A0",
		"NBSP giữa mã":          "/certificates/verify/CERT-%C2%A02026-0001",
		"word joiner giữa mã":   "/certificates/verify/CERT-%E2%81%A02026-0001",
	} {
		got = ""
		resp, err := app.Test(httptest.NewRequest("GET", path, nil))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if resp.StatusCode != fiber.StatusOK || got != "CERT-2026-0001" {
			t.Errorf("%s: status=%d, service nhận %q, muốn 200 và \"CERT-2026-0001\"", name, resp.StatusCode, got)
		}
	}

	resp, err := app.Test(httptest.NewRequest("GET", "/certificates/verify/%E2%80%8B%C2%A0", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != fiber.StatusBadRequest {
		t.Errorf("mã chỉ toàn ký tự vô hình: status=%d, muốn 400", resp.StatusCode)
	}
}
