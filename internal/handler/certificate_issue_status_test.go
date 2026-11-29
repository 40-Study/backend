package handler

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

// Discord #1: POST /certificates trước đây trả 400 + err.Error() cho MỌI lỗi service (kể cả lỗi DB).
// Revert certificate_handler.go về nhánh 400 cũ -> mọi case dưới đây ĐỎ.
func TestIssueCertificate_MapsServiceErrorsToStatus(t *testing.T) {
	existingCertID := uuid.New()
	cases := []struct {
		name     string
		err      error
		status   int
		code     string
		mustHide string
	}{
		{"ghi danh khong khop", service.ErrCertificateEnrollmentNotFound, fiber.StatusNotFound, "ERR_NOT_FOUND", ""},
		{"chua hoan thanh", service.ErrCertificateCourseNotCompleted, fiber.StatusBadRequest, "NOT_ELIGIBLE", ""},
		{"da cap", &service.CertificateAlreadyIssuedError{CertificateID: existingCertID}, fiber.StatusConflict, "ALREADY_ISSUED", ""},
		{"loi DB", errors.New("pq: relation certificates secret-host"), fiber.StatusInternalServerError, "ERR_INTERNAL", "secret-host"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stubCertificateService{issueFn: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (*dto.CertificateResponseDTO, error) {
				return nil, tc.err
			}}
			app := fiber.New()
			h := NewCertificateHandler(svc, nil)
			app.Post("/certificates", func(c *fiber.Ctx) error {
				c.Locals("user_id", uuid.New())
				return h.IssueCertificate(c)
			})
			body := `{"course_id":"` + uuid.NewString() + `","enrollment_id":"` + uuid.NewString() + `"}`
			req := httptest.NewRequest("POST", "/certificates", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tc.status {
				t.Fatalf("status = %d, muon %d (body %s)", resp.StatusCode, tc.status, raw)
			}
			if !strings.Contains(string(raw), `"code":"`+tc.code+`"`) {
				t.Errorf("body thieu code %s: %s", tc.code, raw)
			}
			if tc.mustHide != "" && strings.Contains(string(raw), tc.mustHide) {
				t.Errorf("response lo chi tiet loi noi bo: %s", raw)
			}
			// Contract mobile: 409 ALREADY_ISSUED kèm data.certificate_id của chứng chỉ đã có.
			if tc.code == "ALREADY_ISSUED" && !strings.Contains(string(raw), `"certificate_id":"`+existingCertID.String()+`"`) {
				t.Errorf("409 thieu data.certificate_id: %s", raw)
			}
		})
	}
}
