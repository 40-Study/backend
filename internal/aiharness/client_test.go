package aiharness

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func verifyReq(t *testing.T, r *http.Request, secret string) []byte {
	t.Helper()
	body, _ := io.ReadAll(r.Body)
	unix := r.Header.Get("X-Harness-Timestamp")
	var sec int64
	fmt.Sscan(unix, &sec)
	_, want := Sign(secret, body, time.Unix(sec, 0))
	if !hmac.Equal([]byte(want), []byte(r.Header.Get("X-Harness-Signature"))) {
		t.Fatalf("bad signature")
	}
	return body
}

func TestSignMatchesPythonVector(t *testing.T) {
	// python: sign("test-secret-0123456789", b'{"a":1}', 1700000000)
	ts, sig := Sign("test-secret-0123456789", []byte(`{"a":1}`), time.Unix(1700000000, 0))
	if ts != "1700000000" || sig != pythonVector {
		t.Fatalf("got %s %s", ts, sig)
	}
}

func TestFlowEnabled(t *testing.T) {
	c := Config{Enabled: true, URL: "http://x", Secret: "s", Flows: map[string]bool{"code-hint": true}}
	if !c.FlowEnabled("code-hint") || c.FlowEnabled("studio") {
		t.Fatal("flow flags")
	}
	c.Flows = map[string]bool{"*": true}
	if !c.FlowEnabled("studio") {
		t.Fatal("wildcard")
	}
	c.Enabled = false
	if c.FlowEnabled("studio") {
		t.Fatal("master switch")
	}
	if (Config{Enabled: true, URL: "http://x", Flows: map[string]bool{"*": true}}).FlowEnabled("x") {
		t.Fatal("secret required")
	}
}

func TestFlowJSONAndFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := verifyReq(t, r, "s")
		var in flowBody
		_ = json.Unmarshal(body, &in)
		if r.URL.Path == "/v1/flows/bad" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"hint": "role=" + in.RequestContext.ActiveRole})
	}))
	defer srv.Close()
	c := New(Config{URL: srv.URL, Secret: "s", Timeout: 5 * time.Second})
	var out struct{ Hint string }
	if err := c.Flow(context.Background(), "code-hint", RequestContext{UserID: "u", ActiveRole: "STUDENT"}, map[string]int{}, &out); err != nil || out.Hint != "role=STUDENT" {
		t.Fatalf("flow: %v %+v", err, out)
	}
	if err := c.Flow(context.Background(), "bad", RequestContext{}, nil, &out); !errors.Is(err, ErrFlowFailed) {
		t.Fatalf("want ErrFlowFailed, got %v", err)
	}
}

func TestFlowStreamEventsAndResult(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		verifyReq(t, r, "s")
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: ai.tool_start\ndata: {\"type\":\"ai.tool_start\",\"run_id\":\"r\",\"sequence\":1,\"data\":{\"tool\":\"x\"}}\n\n")
		fmt.Fprint(w, "event: ai.result\ndata: {\"ok\":true,\"result\":{\"message\":\"done\"}}\n\n")
	}))
	defer srv.Close()
	c := New(Config{URL: srv.URL, Secret: "s", Timeout: 5 * time.Second})
	var events []Event
	var out struct{ Message string }
	err := c.FlowStream(context.Background(), "studio", "t", "r", RequestContext{}, nil, func(e Event) { events = append(events, e) }, &out)
	if err != nil || out.Message != "done" || len(events) != 1 || events[0].Data["tool"] != "x" {
		t.Fatalf("stream: %v %+v %+v", err, out, events)
	}
}

func TestStreamFailureResult(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "event: ai.result\ndata: {\"ok\":false,\"error\":\"flow_failed\"}\n\n")
	}))
	defer srv.Close()
	c := New(Config{URL: srv.URL, Secret: "s", Timeout: 5 * time.Second})
	var out map[string]any
	if err := c.FlowStream(context.Background(), "studio", "", "", RequestContext{}, nil, nil, &out); !errors.Is(err, ErrFlowFailed) {
		t.Fatalf("got %v", err)
	}
}
