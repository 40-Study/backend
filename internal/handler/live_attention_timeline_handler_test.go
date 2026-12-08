package handler

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/service"
)

type stubTimelineReader struct {
	out *service.LiveAttentionTimeline
	err error
}

func (s stubTimelineReader) Get(context.Context, uuid.UUID, uuid.UUID) (*service.LiveAttentionTimeline, error) {
	return s.out, s.err
}

func getTimeline(t *testing.T, reader liveAttentionTimelineReader, id string) (int, string) {
	t.Helper()
	app := mountWithCaller("GET", "/livestream/:id/attention-timeline", uuid.New(), NewLiveAttentionTimelineHandler(reader).Get)
	resp, err := app.Test(httptest.NewRequest("GET", "/livestream/"+id+"/attention-timeline", strings.NewReader("")))
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestLiveAttentionTimelineHandler_Responses(t *testing.T) {
	sid := uuid.NewString()
	ok := &service.LiveAttentionTimeline{BinSeconds: 30, Bins: []service.LiveAttentionTimelineBin{{BinStartSec: 0, Learners: 2, Focused: 1, Drifting: 1}}}

	status, body := getTimeline(t, stubTimelineReader{out: ok}, sid)
	if status != 200 || body != `{"data":{"bin_seconds":30,"bins":[{"bin_start_sec":0,"learners":2,"focused":1,"drifting":1,"distracted":0}]}}` {
		t.Fatalf("200 body = %d %s", status, body)
	}
	if status, _ = getTimeline(t, stubTimelineReader{out: ok}, "khong-phai-uuid"); status != 400 {
		t.Fatalf("id sai = %d, muốn 400", status)
	}
	if status, body = getTimeline(t, stubTimelineReader{err: service.ErrNotClassTeacher}, sid); status != 403 {
		t.Fatalf("không có quyền quản trị = %d %s, muốn 403", status, body)
	}
	status, body = getTimeline(t, stubTimelineReader{err: errors.New("pq: connection refused host=db-internal")}, sid)
	if status != 500 || strings.Contains(body, "db-internal") {
		t.Fatalf("lỗi nội bộ = %d %s, muốn 500 không lộ chi tiết", status, body)
	}
}
