package handler

// GET /assignments/:id trả thêm can_write = người gọi qua AuthorizeEdit (quyền sửa bài); lỗi quyền hay lỗi hạ tầng -> false,
// vẫn 200. Vai học viên/phụ huynh không kiểm quyền sửa (trừ khi tự bật include_hidden, như trước).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
)

type canWriteEditAuth struct {
	err   error
	calls int
}

func (f *canWriteEditAuth) AuthorizeEdit(context.Context, uuid.UUID, uuid.UUID, bool) error {
	f.calls++
	return f.err
}

// canWriteAssignmentSvc: như s2AssignmentSvc nhưng GetByID trả bài đủ trường để kiểm các khoá cũ vẫn còn.
type canWriteAssignmentSvc struct{ s2AssignmentSvc }

func (s *canWriteAssignmentSvc) GetByID(_ context.Context, id uuid.UUID, includeHidden bool) (*model.Assignment, error) {
	s.gotIncludeHidden = append(s.gotIncludeHidden, includeHidden)
	end := time.Now().Add(time.Hour)
	return &model.Assignment{BaseModel: model.BaseModel{ID: id, CreatedAt: time.Now()}, Title: "Bài", StarterCode: "x",
		Language: []string{"python"}, IsPublished: true, EndTime: &end}, nil
}

func canWriteGet(t *testing.T, role string, auth *canWriteEditAuth, query string) (map[string]any, *canWriteAssignmentSvc) {
	t.Helper()
	svc := &canWriteAssignmentSvc{}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("user_id", uuid.New())
		if role != "" {
			c.Locals("active_role", role)
		}
		return c.Next()
	})
	h := NewAssignmentHandler(svc, nil, nil)
	h.SetEditAuthorizer(auth)
	app.Get("/assignments/:id", h.GetByID)
	id := uuid.NewString()
	res, err := app.Test(httptest.NewRequest("GET", "/assignments/"+id+query, nil), -1)
	if err != nil || res.StatusCode != fiber.StatusOK {
		t.Fatalf("status=%v err=%v", res, err)
	}
	var body struct {
		Data map[string]any `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Data["id"] != id {
		t.Fatalf("id=%v, muốn %s", body.Data["id"], id)
	}
	for _, k := range []string{"title", "starter_code", "language", "is_published", "created_at", "end_time"} {
		if _, ok := body.Data[k]; !ok {
			t.Fatalf("thiếu khoá %q trong data: %v", k, body.Data)
		}
	}
	return body.Data, svc
}

func TestAssignmentHandler_GetByID_CanWrite(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"sửa được", nil, true},
		{"không có quyền sửa", apperr.ForbiddenCode("ERR_FORBIDDEN", "x"), false},
		{"khoá phí sàn", apperr.ForbiddenCode("PLATFORM_FEE_EXPIRED", "x"), false},
		{"lỗi hạ tầng", errors.New("db down"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auth := &canWriteEditAuth{err: tc.err}
			data, _ := canWriteGet(t, "TEACHER", auth, "")
			if data["can_write"] != tc.want || auth.calls != 1 {
				t.Fatalf("can_write=%v calls=%d, muốn %v và 1 lần kiểm quyền", data["can_write"], auth.calls, tc.want)
			}
		})
	}
}

func TestAssignmentHandler_GetByID_CanWriteLearnerSkipsAuth(t *testing.T) {
	for _, role := range []string{"STUDENT", "ORG_STUDENT", "PARENT"} {
		auth := &canWriteEditAuth{}
		data, _ := canWriteGet(t, role, auth, "")
		if data["can_write"] != false || auth.calls != 0 {
			t.Fatalf("%s: can_write=%v calls=%d, muốn false và không kiểm quyền", role, data["can_write"], auth.calls)
		}
	}
	// Học viên tự bật include_hidden: vẫn kiểm quyền sửa như trước (S2), nhưng can_write luôn false.
	auth := &canWriteEditAuth{}
	data, svc := canWriteGet(t, "STUDENT", auth, "?include_hidden=true")
	if data["can_write"] != false || auth.calls != 1 || len(svc.gotIncludeHidden) != 1 || !svc.gotIncludeHidden[0] {
		t.Fatalf("include_hidden vai học viên: can_write=%v calls=%d hidden=%v", data["can_write"], auth.calls, svc.gotIncludeHidden)
	}
}
