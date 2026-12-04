package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/config"
)

func TestDesignInputWithoutSkillNeedsNoOutputOrCount(t *testing.T) {
	cases := []struct {
		name          string
		output        string
		count         int
		wantRejection bool
	}{
		{"empty output without count", "", 0, false},
		{"auto output without count", "auto", 0, false},
		{"empty output with count in range", "", 30, false},
		{"empty output with negative count", "", -1, true},
		{"empty output with count above the cap", "", 31, true},
		{"unknown output is still rejected", "video", 5, true},
		{"skill output still needs a count", "slides", 0, true},
		{"skill output keeps its slide cap", "slides", 21, true},
		{"skill output with a count", "quiz", 10, false},
	}
	for _, c := range cases {
		input := designTestInput()
		input.Output, input.Count = c.output, c.count
		if got := errors.Is(validateDesignInput(input), ErrDesignInput); got != c.wantRejection {
			t.Errorf("%s: rejected=%v", c.name, got)
		}
	}
}

func TestDesignWithoutSkillNeedsTheHarness(t *testing.T) {
	s := NewOpenDesignService(&config.Config{ViettelAIAPIKey: "k", ViettelAIBaseURL: "http://127.0.0.1:1/v1", ViettelAIModel: "m"})
	input := designTestInput()
	input.Output, input.Count = "", 0
	if _, err := s.Generate(context.Background(), "u", input); !errors.Is(err, ErrDesignAutoNeedsAgent) {
		t.Fatalf("one-shot = %v", err)
	}
	if _, err := s.RunAgent(context.Background(), "u", input, nil, nil); !errors.Is(err, ErrDesignAutoNeedsAgent) {
		t.Fatalf("agent fallback = %v", err)
	}
}

func TestHarnessStudioWithoutSkillSendsAutoRequestAndAcceptsAnyKind(t *testing.T) {
	correct := 1
	quiz := TeachingArtifact{Kind: "quiz", Title: "Vòng lặp", Questions: []TeachingQuestion{{Question: "Q?", Options: []string{"a", "b", "c", "d"}, CorrectAnswer: &correct, Explanation: "e"}}}
	reply := func(message string, artifact interface{}) func(http.ResponseWriter) {
		result, _ := json.Marshal(map[string]interface{}{"ok": true, "result": map[string]interface{}{"message": message, "artifact": artifact}})
		return func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: ai.result\ndata: %s\n\n", result)
		}
	}
	s := &OpenDesignService{}

	f := startHarness(t, "studio", map[string]func(http.ResponseWriter){"studio": reply("Đã tạo.", quiz)})
	res, ok := s.runHarnessStudio(context.Background(), uuid.NewString(), DesignRequest{RequestID: "rq", Prompt: "tạo trắc nghiệm"}, nil, newDesignTracker("rq", nil))
	if !ok || res.Artifact == nil || res.Artifact.Kind != "quiz" {
		t.Fatalf("an artifact of the kind the harness inferred must be accepted: %+v %v", res, ok)
	}
	sent, _ := f.payloads["studio"]["payload"].(map[string]interface{})
	for _, list := range []string{"skills", "history", "documents"} {
		if items, ok := sent[list].([]interface{}); !ok || len(items) != 0 && list != "documents" {
			t.Fatalf("%s must be sent as an empty list, not null: %#v", list, sent[list])
		}
	}
	request, _ := sent["request"].(map[string]interface{})
	if request["output"] != "auto" || request["prompt"] != "tạo trắc nghiệm" {
		t.Fatalf("free mode request = %+v", request)
	}
	if _, hasCount := request["count"]; hasCount {
		t.Fatalf("no count was given, none must be sent: %+v", request)
	}

	startHarness(t, "studio", map[string]func(http.ResponseWriter){"studio": reply("Props là dữ liệu truyền từ cha xuống con.", nil)})
	chat, ok := s.runHarnessStudio(context.Background(), uuid.NewString(), DesignRequest{RequestID: "rq2", Prompt: "Props là gì?"}, nil, newDesignTracker("rq2", nil))
	if !ok || chat.Artifact != nil || chat.Message == "" {
		t.Fatalf("a plain question must come back as a chat answer: %+v %v", chat, ok)
	}

	f = startHarness(t, "studio", map[string]func(http.ResponseWriter){"studio": reply("ok", nil)})
	s.runHarnessStudio(context.Background(), uuid.NewString(), DesignRequest{RequestID: "rq3", Output: "auto", Count: 12, Prompt: "12 slide"}, nil, newDesignTracker("rq3", nil))
	request, _ = f.payloads["studio"]["payload"].(map[string]interface{})["request"].(map[string]interface{})
	if request["count"] != float64(12) {
		t.Fatalf("a count given in free mode is passed on: %+v", request)
	}

	// With a skill the output is fixed and a draft of another kind is still refused.
	startHarness(t, "studio", map[string]func(http.ResponseWriter){"studio": reply("Đã tạo.", quiz)})
	if _, ok := s.runHarnessStudio(context.Background(), uuid.NewString(), DesignRequest{RequestID: "rq4", Output: "slides", Count: 1, Prompt: "x"}, nil, newDesignTracker("rq4", nil)); ok {
		t.Fatal("artifact of the wrong kind must not be accepted when a skill fixed the output")
	}
}
