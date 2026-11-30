package handler

// Handler danh bạ giáo viên với reader giả (không cần DB): tham số sai trả 400 trước khi chạm service, kind sai trả 400
// mã INVALID_CONTACT_KIND, và limit lớn bị kẹp ở TeacherContactsMaxLimit.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
)

type fakeContactReader struct {
	rows  int
	calls int
}

func (f *fakeContactReader) ListContacts(_ context.Context, _ uuid.UUID, _ repository.TeacherContactFilter) (*repository.TeacherContacts, error) {
	f.calls++
	res := &repository.TeacherContacts{}
	for i := 0; i < f.rows; i++ {
		res.Rows = append(res.Rows, repository.TeacherContactRow{UserID: uuid.New(), Kind: repository.TeacherContactStudent,
			Name: fmt.Sprintf("Học viên %04d", i), UserName: fmt.Sprintf("hv%d", i)})
	}
	return res, nil
}

func contactsApp(reader *fakeContactReader, teacher uuid.UUID) *fiber.App {
	app := fiber.New()
	h := NewTeacherContactHandler(service.NewTeacherContactService(reader, nil))
	app.Get("/contacts", func(c *fiber.Ctx) error { c.Locals("user_id", teacher); return h.GetMyContacts(c) })
	return app
}

func getContacts(t *testing.T, app *fiber.App, query string) (int, string) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest("GET", "/contacts"+query, nil))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestGetMyContacts_ThamSoSai_400(t *testing.T) {
	reader := &fakeContactReader{rows: 3}
	app := contactsApp(reader, uuid.New())
	cases := []struct{ query, wantCode string }{
		{"?class_id=khong-phai-uuid", "INVALID_CLASS_ID"},
		{"?course_id=123", "INVALID_COURSE_ID"},
		{"?kind=admin", service.TeacherContactsInvalidKindCode},
	}
	for _, tc := range cases {
		status, body := getContacts(t, app, tc.query)
		if status != 400 || !strings.Contains(body, tc.wantCode) {
			t.Errorf("%s: status %d body %s, muốn 400 + %s", tc.query, status, body, tc.wantCode)
		}
	}
	if status, _ := getContacts(t, app, "?kind=student&class_id="+uuid.NewString()); status != 200 {
		t.Errorf("tham số hợp lệ: status %d, muốn 200", status)
	}
}

func TestGetMyContacts_Limit_KepVaCoMacDinh(t *testing.T) {
	reader := &fakeContactReader{rows: service.TeacherContactsMaxLimit + 50}
	app := contactsApp(reader, uuid.New())
	for query, wantLen := range map[string]int{
		"?limit=100000": service.TeacherContactsMaxLimit, // vượt tối đa: kẹp
		"?limit=-5":     service.TeacherContactsDefaultLimit,
		"":              service.TeacherContactsDefaultLimit,
		"?limit=7":      7,
	} {
		status, body := getContacts(t, app, query)
		var out struct {
			Data struct {
				Contacts []json.RawMessage `json:"contacts"`
				Total    int               `json:"total"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(body), &out); err != nil || status != 200 {
			t.Fatalf("%q: status %d, lỗi %v, body %s", query, status, err, body)
		}
		if len(out.Data.Contacts) != wantLen || out.Data.Total != service.TeacherContactsMaxLimit+50 {
			t.Errorf("%q: %d dòng, total %d; muốn %d dòng, total %d", query, len(out.Data.Contacts), out.Data.Total, wantLen, service.TeacherContactsMaxLimit+50)
		}
	}
}

func TestGetMyContacts_ChuaDangNhap_401(t *testing.T) {
	app := fiber.New()
	app.Get("/contacts", NewTeacherContactHandler(service.NewTeacherContactService(&fakeContactReader{}, nil)).GetMyContacts)
	if status, _ := getContacts(t, app, ""); status != 401 {
		t.Errorf("không có user_id: status %d, muốn 401", status)
	}
}
