package router

// Postgres + route thật): hợp đồng nhân sự qua HTTP.
//   - cổng theo tổ chức (RequireOrgAnyPermission) cho route phía tổ chức, route /me chỉ cần đăng nhập và chỉ trả dữ liệu của chính mình;
//   - /contracts/summary không bị route /:id bắt nhầm;
//   - upload multipart + link tải ký, nhật ký tổ chức.
//
// Đặt /:id trước /summary hoặc /me thì ca summary / me ĐỎ; bỏ cổng ở route ghi thì ca giáo vụ / kế toán ĐỎ.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"net/textproto"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// routeMemStore: kho object giả (service.attachmentObjectStore).
type routeMemStore struct {
	mu sync.Mutex
	m  map[string][]byte
}

func newRouteMemStore() *routeMemStore { return &routeMemStore{m: map[string][]byte{}} }

func (s *routeMemStore) PutObject(_ context.Context, bucket, key string, r io.Reader, _ int64, _ string) error {
	b, err := io.ReadAll(r)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[bucket+"/"+key] = b
	return err
}

func (s *routeMemStore) DeleteObject(_ context.Context, bucket, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, bucket+"/"+key)
	return nil
}

func (s *routeMemStore) GetPresignedDownloadURL(_ context.Context, bucket, key string, _ time.Duration) (string, error) {
	return "https://minio.test/" + bucket + "/" + key + "?sig=1", nil
}

func (e *orgStaffRouteEnv) upload(tok, path, name string, content []byte) (int, string) {
	e.t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, name))
	part, err := w.CreatePart(h)
	e.must(err)
	_, _ = part.Write(content)
	e.must(w.Close())
	req := httptest.NewRequest("POST", path, &buf)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := e.app.Test(req, -1)
	e.must(err)
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func TestOrgContractRoute_PhanQuyenTepVaNhatKy(t *testing.T) {
	e := newOrgStaffRouteEnv(t)
	a, b := e.orgA, e.orgB
	_, ownerTok := e.orgActor(a, repository.OrgOwnerRoleName)
	_, academicTok := e.orgActor(a, repository.OrgAcademicRoleName)
	_, accountantTok := e.orgActor(a, repository.OrgAccountantRoleName)
	_, ownerBTok := e.orgActor(b, repository.OrgOwnerRoleName)
	holder, holderTok := e.orgActor(a, repository.OrgTeacherRoleName)
	other, _ := e.orgActor(a, repository.OrgTeacherRoleName)
	holderProfile := model.OrgStaffProfile{OrganizationID: a.ID, UserID: holder.ID, Status: model.OrgStaffActive}
	otherProfile := model.OrgStaffProfile{OrganizationID: a.ID, UserID: other.ID, Status: model.OrgStaffActive}
	e.must(e.db.Create(&holderProfile).Error)
	e.must(e.db.Create(&otherProfile).Error)
	base := fmt.Sprintf("/api/organizations/%s/contracts", a.ID)
	end := time.Now().AddDate(0, 0, 10).Format("2006-01-02")
	body := func(profile uuid.UUID) string {
		return fmt.Sprintf(`{"staff_profile_id":%q,"contract_type":"visiting","start_date":"2026-01-01","end_date":%q,"pay_scheme":"per_session","amount":"250000"}`, profile, end)
	}

	if st, _ := e.do("", "GET", base, ""); st != fiber.StatusUnauthorized {
		t.Fatalf("không token: %d", st)
	}
	for name, tok := range map[string]string{"academic": academicTok, "teacher": holderTok, "owner-b": ownerBTok} {
		if st, _ := e.do(tok, "GET", base, ""); st != fiber.StatusForbidden {
			t.Errorf("%s GET /contracts: %d, muốn 403", name, st)
		}
		if st, _ := e.do(tok, "GET", base+"/summary", ""); st != fiber.StatusForbidden {
			t.Errorf("%s GET /contracts/summary: %d, muốn 403 (không bị /:id bắt)", name, st)
		}
	}
	for name, tok := range map[string]string{"academic": academicTok, "accountant": accountantTok, "teacher": holderTok, "owner-b": ownerBTok} {
		if st, _ := e.do(tok, "POST", base, body(holderProfile.ID)); st != fiber.StatusForbidden {
			t.Errorf("%s POST: %d, muốn 403", name, st)
		}
	}
	if n := len(e.auditRows(model.AuditActionContractCreate)); n != 0 {
		t.Fatalf("request bị từ chối không ghi nhật ký: %d", n)
	}

	st, raw := e.do(ownerTok, "POST", base, body(holderProfile.ID))
	if st != fiber.StatusCreated {
		t.Fatalf("owner POST: %d %s", st, raw)
	}
	mine := dataID(t, raw)
	st, raw = e.do(ownerTok, "POST", base, body(otherProfile.ID))
	if st != fiber.StatusCreated {
		t.Fatalf("owner POST 2: %d %s", st, raw)
	}
	theirs := dataID(t, raw)

	// Kế toán chỉ xem; summary đếm 2 hợp đồng sắp hết hạn.
	if st, raw := e.do(accountantTok, "GET", base+"/summary", ""); st != fiber.StatusOK {
		t.Fatalf("accountant summary: %d %s", st, raw)
	} else {
		var s struct {
			Data struct {
				ExpiringSoon int `json:"expiring_soon"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(raw), &s)
		if s.Data.ExpiringSoon != 2 {
			t.Errorf("summary expiring_soon = %d, muốn 2", s.Data.ExpiringSoon)
		}
	}
	if st, _ := e.do(accountantTok, "GET", base+"?expiry=expiring_soon", ""); st != fiber.StatusOK {
		t.Errorf("accountant list: %d", st)
	}
	if st, _ := e.do(ownerTok, "GET", base+"?expiry=bogus", ""); st != fiber.StatusBadRequest {
		t.Errorf("expiry lạ: %d, muốn 400", st)
	}

	// Nhân sự: /me và hợp đồng của chính mình (không cần quyền tổ chức), không đọc được của người khác.
	st, raw = e.do(holderTok, "GET", base+"/me", "")
	if st != fiber.StatusOK {
		t.Fatalf("teacher /me: %d %s", st, raw)
	}
	var list struct {
		Data struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal([]byte(raw), &list)
	if len(list.Data.Items) != 1 || list.Data.Items[0].ID != mine {
		t.Fatalf("/me phải chỉ có hợp đồng của mình: %s", raw)
	}
	if st, _ := e.do(holderTok, "GET", base+"/"+mine, ""); st != fiber.StatusOK {
		t.Errorf("xem hợp đồng của mình: %d", st)
	}
	if st, _ := e.do(holderTok, "GET", base+"/"+theirs, ""); st != fiber.StatusForbidden {
		t.Errorf("xem hợp đồng người khác: %d, muốn 403", st)
	}
	if st, _ := e.do(holderTok, "PUT", base+"/"+mine, body(holderProfile.ID)); st != fiber.StatusForbidden {
		t.Errorf("nhân sự tự sửa: %d, muốn 403", st)
	}
	if st, _ := e.do(ownerBTok, "GET", base+"/"+mine, ""); st != fiber.StatusForbidden {
		t.Errorf("chủ B xem hợp đồng A: %d, muốn 403", st)
	}
	if st, _ := e.do(ownerTok, "GET", base+"/not-a-uuid", ""); st != fiber.StatusBadRequest {
		t.Errorf("id sai định dạng: %d, muốn 400", st)
	}

	// Tệp: upload, link ký cho chủ hồ sơ, thiếu tệp / sai loại.
	pdf := []byte("%PDF-1.4\n1 0 obj\n<< >>\nendobj\n%%EOF\n")
	if st, _ := e.upload(academicTok, base+"/"+mine+"/file", "hd.pdf", pdf); st != fiber.StatusForbidden {
		t.Errorf("giáo vụ upload: %d, muốn 403", st)
	}
	if st, raw := e.upload(ownerTok, base+"/"+mine+"/file", "hd.pdf", []byte("<html>x</html>")); st != fiber.StatusBadRequest {
		t.Errorf("tệp giả pdf: %d %s, muốn 400", st, raw)
	}
	if st, raw := e.upload(ownerTok, base+"/"+mine+"/file", "hd.pdf", pdf); st != fiber.StatusOK {
		t.Fatalf("upload: %d %s", st, raw)
	}
	if st, _ := e.do(holderTok, "GET", base+"/"+mine+"/file-url", ""); st != fiber.StatusOK {
		t.Errorf("chủ hồ sơ lấy link tải: %d", st)
	}
	if st, _ := e.do(holderTok, "GET", base+"/"+theirs+"/file-url", ""); st != fiber.StatusForbidden {
		t.Errorf("lấy link tải hợp đồng người khác: %d, muốn 403", st)
	}

	if st, _ := e.do(ownerTok, "POST", base+"/"+theirs+"/terminate", ""); st != fiber.StatusOK {
		t.Errorf("terminate: %d", st)
	}
	if st, _ := e.do(ownerTok, "PUT", base+"/"+theirs, body(otherProfile.ID)); st != fiber.StatusConflict {
		t.Errorf("sửa hợp đồng đã chấm dứt: %d, muốn 409", st)
	}
	if st, _ := e.do(ownerTok, "DELETE", base+"/"+theirs, ""); st != fiber.StatusOK {
		t.Errorf("delete: %d", st)
	}
	for action, want := range map[string]int{model.AuditActionContractCreate: 2, model.AuditActionContractUpdate: 1, model.AuditActionContractTerminate: 1, model.AuditActionContractDelete: 1} {
		rows := e.auditRows(action)
		if len(rows) != want {
			t.Fatalf("nhật ký %s: %d dòng, muốn %d", action, len(rows), want)
		}
		if rows[0].OrganizationID == nil || *rows[0].OrganizationID != a.ID || rows[0].TargetID == nil {
			t.Errorf("nhật ký %s sai tổ chức / đối tượng: %+v", action, rows[0])
		}
	}
}
