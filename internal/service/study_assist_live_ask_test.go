package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/aiharness"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/grpc/ai"
)

// scriptedRichStream: luồng AI giả, phát từng sự kiện rồi trả err (nil -> io.EOF).
type scriptedRichStream struct {
	events []*dto.AIChatStreamEvent
	err    error
	idx    int
}

func (s *scriptedRichStream) RecvEvent() (*dto.AIChatStreamEvent, error) {
	if s.idx < len(s.events) {
		ev := s.events[s.idx]
		s.idx++
		return ev, nil
	}
	if s.err != nil {
		return nil, s.err
	}
	return nil, io.EOF
}

func (s *scriptedRichStream) Recv() (*ai.ChatStreamResponse, error) { return nil, io.EOF }

func liveAskTestPreamble() []*dto.AIChatStreamEvent {
	return []*dto.AIChatStreamEvent{{Thinking: &dto.AIChatThinkingEvent{ID: "live-ctx-load", Kind: "thinking"}}}
}

// AI lỗi ngay lần đọc đầu: lỗi được trả ra trước, không phát preamble (handler sẽ trả 503 thay vì 200 SSE).
func TestLiveAskStream_BackendFailureBeforePreambleIsReported(t *testing.T) {
	boom := errors.New("backend down")
	s := &liveAskStream{preamble: liveAskTestPreamble(), inner: &scriptedRichStream{err: boom}}
	if _, err := s.RecvEvent(); !errors.Is(err, boom) {
		t.Fatalf("want backend error on first read, got %v", err)
	}
}

// Thứ tự phát khi AI hoạt động: preamble, rồi sự kiện AI đúng thứ tự.
func TestLiveAskStream_PreambleThenBackendEventsInOrder(t *testing.T) {
	final := &dto.AIChatStreamEvent{Chunk: "đáp án", IsFinal: true}
	thinking := &dto.AIChatStreamEvent{Thinking: &dto.AIChatThinkingEvent{ID: "t1", Kind: "thinking"}}
	pre := liveAskTestPreamble()
	s := &liveAskStream{preamble: pre, inner: &scriptedRichStream{events: []*dto.AIChatStreamEvent{thinking, final}}}
	want := []*dto.AIChatStreamEvent{pre[0], thinking, final}
	for i, w := range want {
		got, err := s.RecvEvent()
		if err != nil || got != w {
			t.Fatalf("event %d: got %+v err=%v", i, got, err)
		}
	}
}

// AI trả luồng rỗng (EOF ngay): vẫn phát preamble rồi EOF để handler đóng luồng.
func TestLiveAskStream_EmptyBackendEmitsPreambleThenEOF(t *testing.T) {
	s := &liveAskStream{preamble: liveAskTestPreamble(), inner: &scriptedRichStream{}}
	if ev, err := s.RecvEvent(); err != nil || ev.Thinking == nil {
		t.Fatalf("want preamble first, got %+v err=%v", ev, err)
	}
	if _, err := s.RecvEvent(); !errors.Is(err, io.EOF) {
		t.Fatalf("want EOF after empty backend, got %v", err)
	}
}

// Live Q&A không được âm thầm dùng cờ study-pool (agent root_edu) khi cờ chat tắt.
func TestStudyAssist_LiveAskDoesNotFallBackToStudyPoolFlow(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		http.Error(w, "unexpected", http.StatusInternalServerError)
	}))
	defer srv.Close()
	restore := aiharness.SetDefault(aiharness.Config{
		Enabled: true, URL: srv.URL, Secret: "qa-test-secret",
		Flows: map[string]bool{"study-pool": true}, Timeout: 5 * time.Second,
	})
	defer restore()

	svc, _ := newLimitsTestService(t)
	sessionID := uuid.NewString()
	key, err := StudyScopeKey(StudyScope{SessionID: sessionID}, uuid.New())
	if err != nil {
		t.Fatalf("scope key: %v", err)
	}
	if _, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{
		StudyScope: StudyScope{SessionID: sessionID},
		Segments:   []StudySegment{{Start: 0, End: 10, Text: "Bài giảng về đệ quy"}},
		Append:     true,
	}); err != nil {
		t.Fatalf("seed context: %v", err)
	}
	_, _, cancel, err := svc.OpenAskStream(key, uuid.New(), "STUDENT", StudyAskRequest{
		StudyScope: StudyScope{SessionID: sessionID},
		Question:   "đệ quy là gì?",
	})
	if cancel != nil {
		cancel()
	}
	if !errors.Is(err, ErrAIUnavailable) {
		t.Fatalf("want ErrAIUnavailable (no chat harness, no Viettel), got %v", err)
	}
	if calls != 0 {
		t.Fatalf("harness reached %d times with only study-pool enabled", calls)
	}
}
