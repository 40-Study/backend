package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/aiharness"
)

// liveAskBodies chạy một lượt hỏi live và trả thân request mà harness nhận được.
func liveAskBody(t *testing.T, role string, teacher, withTools bool, seed bool) map[string]interface{} {
	t.Helper()
	var mu sync.Mutex
	var got map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		_ = json.Unmarshal(raw, &got)
		mu.Unlock()
		http.Error(w, "stop", http.StatusInternalServerError)
	}))
	defer srv.Close()
	restore := aiharness.SetDefault(aiharness.Config{Enabled: true, URL: srv.URL, Secret: "qa-test-secret",
		Flows: map[string]bool{"chat": true}, Timeout: 5 * time.Second})
	defer restore()

	svc, _ := newLimitsTestService(t)
	if withTools {
		svc.SetPlatformTools(NewAIPlatformToolService(AIPlatformToolDeps{}))
	}
	sessionID := uuid.NewString()
	key, _ := StudyScopeKey(StudyScope{SessionID: sessionID}, uuid.New())
	if seed {
		if _, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{StudyScope: StudyScope{SessionID: sessionID},
			Segments: []StudySegment{{Start: 0, End: 10, Text: "Bài giảng về đệ quy"}}, Append: true}); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	stream, _, cancel, err := svc.OpenAskStream(key, uuid.New(), role, StudyAskRequest{StudyScope: StudyScope{SessionID: sessionID},
		Question: "giao bài code về đệ quy", Teacher: teacher})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer cancel()
	for i := 0; i < 20; i++ {
		if _, err := stream.RecvEvent(); err != nil {
			break
		}
	}
	mu.Lock()
	defer mu.Unlock()
	return got
}

func TestLiveAsk_TeacherOfSessionGetsActorAndToolPrompt(t *testing.T) {
	body := liveAskBody(t, "TEACHER", true, true, false) // chưa bật chép lời: giảng viên vẫn dùng được agent
	if body == nil {
		t.Fatal("harness not called for teacher without transcript")
	}
	bundle, _ := body["bundle"].(map[string]interface{})
	if tok, _ := bundle["platform_actor"].(string); tok == "" || body["run_id"] == nil {
		t.Fatalf("teacher run needs actor token + run id: %+v", body)
	}
	if msg, _ := body["message"].(string); !strings.Contains(msg, "draft_live_assignment") || !strings.Contains(msg, "session_id=") {
		t.Fatalf("teacher prompt: %q", msg)
	}
}

func TestLiveAsk_StudentsAndUnverifiedTeachersGetNoTools(t *testing.T) {
	for name, c := range map[string]struct {
		role               string
		teacher, withTools bool
	}{
		"student":                {"STUDENT", false, true},
		"teacher role, not host": {"TEACHER", false, true},
		"tools not wired":        {"TEACHER", true, false},
	} {
		body := liveAskBody(t, c.role, c.teacher, c.withTools, true)
		bundle, _ := body["bundle"].(map[string]interface{})
		if _, ok := bundle["platform_actor"]; ok {
			t.Errorf("%s: must not get an actor token", name)
		}
		if msg, _ := body["message"].(string); strings.Contains(msg, "draft_live_assignment") {
			t.Errorf("%s: must keep the grounded student prompt", name)
		}
	}
}
