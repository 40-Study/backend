package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

type stubRadarService struct {
	err      error
	calls    int
	gotActor uuid.UUID
	gotSince *time.Time
}

func (s *stubRadarService) Radar(_ context.Context, actor, sessionID uuid.UUID, since *time.Time) (*dto.QuestionRadarDTO, error) {
	s.calls++
	s.gotActor, s.gotSince = actor, since
	if s.err != nil {
		return nil, s.err
	}
	return &dto.QuestionRadarDTO{SessionID: sessionID.String(), Mode: dto.QuestionRadarModeFallback, Clusters: []dto.QuestionRadarClusterDTO{}}, nil
}

func radarGet(t *testing.T, svc *stubRadarService, caller uuid.UUID, path string) (int, []byte) {
	t.Helper()
	app := mountWithCaller(http.MethodGet, "/livestream/:id/question-radar", caller, NewQuestionRadarHandler(svc).GetQuestionRadar)
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body
}

func TestQuestionRadarHandler_CallerSinceAndEnvelope(t *testing.T) {
	svc, caller, session := &stubRadarService{}, uuid.New(), uuid.New()
	code, body := radarGet(t, svc, caller, "/livestream/"+session.String()+"/question-radar?since=2026-12-08T09:30:00%2B07:00")
	if code != 200 || svc.gotActor != caller || svc.gotSince == nil || svc.gotSince.UTC().Format(time.RFC3339) != "2026-12-08T02:30:00Z" {
		t.Fatalf("code=%d actor=%s since=%v", code, svc.gotActor, svc.gotSince)
	}
	var out struct {
		Data dto.QuestionRadarDTO `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Data.SessionID != session.String() || out.Data.Mode != dto.QuestionRadarModeFallback {
		t.Fatalf("body = %s", body)
	}
}

// '+' không mã hoá trong query bị giải mã thành khoảng trắng: độ lệch vẫn phải đọc đúng.
func TestQuestionRadarHandler_SinceOffsetWithUnencodedPlus(t *testing.T) {
	for _, q := range []string{"2026-12-08T09:30:00+07:00", "2026-12-08T09:30:00%2B07:00", "2026-12-08T02:30:00Z"} {
		svc := &stubRadarService{}
		code, _ := radarGet(t, svc, uuid.New(), "/livestream/"+uuid.NewString()+"/question-radar?since="+q)
		if code != 200 || svc.gotSince == nil || svc.gotSince.UTC().Format(time.RFC3339) != "2026-12-08T02:30:00Z" {
			t.Errorf("since=%s: code=%d got=%v", q, code, svc.gotSince)
		}
	}
}

func TestQuestionRadarHandler_ErrorMapping(t *testing.T) {
	session := uuid.New().String()
	cases := map[string]struct {
		path string
		err  error
		want int
	}{
		"id sai":                {"/livestream/xyz/question-radar", nil, 400},
		"since sai":             {"/livestream/" + session + "/question-radar?since=hôm-qua", nil, 400},
		"không phải giảng viên": {"/livestream/" + session + "/question-radar", service.ErrNotClassTeacher, 403},
		"buổi không có":         {"/livestream/" + session + "/question-radar", service.ErrSessionNotFound, 404},
		"quá hạn mức":           {"/livestream/" + session + "/question-radar", apperr.TooManyRequestsCode(service.QuestionRadarRateLimitedCode, "chậm lại"), 429},
	}
	for name, tc := range cases {
		svc := &stubRadarService{err: tc.err}
		if code, _ := radarGet(t, svc, uuid.New(), tc.path); code != tc.want {
			t.Errorf("%s: code %d, muốn %d", name, code, tc.want)
		}
		if tc.err == nil && svc.calls != 0 {
			t.Errorf("%s: không được gọi service khi đầu vào sai", name)
		}
	}
}
