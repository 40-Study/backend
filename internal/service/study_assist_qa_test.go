package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
)

func TestStudyAssist_SaveContextMergesDeduplicatesAndRetrievesGroundedSegments(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	svc := NewStudyAssistService(&config.Config{}, rdb)

	sessionID := uuid.NewString()
	key, err := StudyScopeKey(StudyScope{SessionID: sessionID}, uuid.New())
	if err != nil {
		t.Fatalf("scope key: %v", err)
	}

	info, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{
		StudyScope: StudyScope{SessionID: sessionID},
		Segments: []StudySegment{
			{Start: 0, End: 30, Text: "Hôm nay thầy giảng về đệ quy và điều kiện dừng base case."},
			{Start: 30, End: 60, Text: "Nếu quên điều kiện dừng thì chương trình sẽ bị RecursionError."},
		},
		Materials: "Slide chương 4: Đệ quy trong Python",
		Append:    true,
	})
	if err != nil || info.SegmentCount != 2 || !info.HasMaterials || info.LastEnd != 60 {
		t.Fatalf("first save: %+v err=%v", info, err)
	}

	// Gửi trùng đoạn 2 + thêm đoạn 3: phải chống trùng lặp.
	info2, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{
		StudyScope: StudyScope{SessionID: sessionID},
		Segments: []StudySegment{
			{Start: 30, End: 60, Text: "Nếu quên điều kiện dừng thì chương trình sẽ bị RecursionError."},
			{Start: 60, End: 95, Text: "Ví dụ tính giai thừa n! = n * factorial(n - 1)."},
		},
		Append: true,
	})
	if err != nil || info2.SegmentCount != 3 || info2.LastEnd != 95 {
		t.Fatalf("second save: %+v err=%v", info2, err)
	}

	lec, err := svc.LoadContext(context.Background(), key)
	if err != nil || lec == nil || len(lec.Segments) != 3 || !strings.Contains(lec.Materials, "Slide chương 4") {
		t.Fatalf("loaded context: %+v err=%v", lec, err)
	}
}

func TestStudyAssist_OpenAskStream_EmptyContextReturnsHonestGroundedNotice(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	svc := NewStudyAssistService(&config.Config{}, rdb)

	sessionID := uuid.NewString()
	key, _ := StudyScopeKey(StudyScope{SessionID: sessionID}, uuid.New())
	stream, chatID, cancel, err := svc.OpenAskStream(key, uuid.New(), "STUDENT", StudyAskRequest{
		StudyScope: StudyScope{SessionID: sessionID},
		Question:   "Thầy vừa nói gì ở phút 2?",
	})
	if err != nil || chatID == "" {
		t.Fatalf("OpenAskStream: %v chatID=%q", err, chatID)
	}
	defer cancel()

	var events []*dto.AIChatStreamEvent
	for {
		ev, err := stream.RecvEvent()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("RecvEvent: %v", err)
		}
		events = append(events, ev)
	}
	if len(events) != 2 || events[0].Thinking == nil || !events[1].IsFinal || !strings.Contains(events[1].Chunk, "chưa bật chép lời") {
		t.Fatalf("unexpected empty-context events: %+v", events)
	}
}

func TestStudyAssist_OpenAskStream_StreamsGroundedAnswerViaHarness(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	svc := NewStudyAssistService(&config.Config{}, rdb)

	sessionID := uuid.NewString()
	key, _ := StudyScopeKey(StudyScope{SessionID: sessionID}, uuid.New())
	_, err := svc.SaveContext(context.Background(), key, StudyContextUpdate{
		StudyScope: StudyScope{SessionID: sessionID},
		Segments: []StudySegment{
			{Start: 60, End: 90, Text: "Khi dùng range(len(arr)), chỉ số chạy từ 0 tới len(arr) - 1."},
			{Start: 90, End: 120, Text: "Nếu viết len(arr) + 1 sẽ gặp IndexError ngay ở vòng cuối."},
		},
		Materials: "Slide bài 3: Vòng lặp for",
		Append:    true,
	})
	if err != nil {
		t.Fatalf("SaveContext: %v", err)
	}

	result, _ := json.Marshal(map[string]interface{}{
		"ok":     true,
		"result": map[string]interface{}{"status": "completed", "answer": "Ở mốc [01:30], thầy giải thích viết len(arr) + 1 sẽ gây IndexError."},
	})
	sse := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: ai.thinking\ndata: {\"type\":\"ai.thinking\",\"sequence\":1,\"data\":{\"phase\":\"planning\",\"title\":\"Lập kế hoạch xử lý\"}}\n\n")
		fmt.Fprintf(w, "event: ai.result\ndata: %s\n\n", result)
	}
	f := startHarness(t, "chat", map[string]func(http.ResponseWriter){"runs": sse})

	stream, _, cancel, err := svc.OpenAskStream(key, uuid.New(), "STUDENT", StudyAskRequest{
		StudyScope: StudyScope{SessionID: sessionID},
		Question:   "Vì sao thầy bảo bị IndexError?",
	})
	if err != nil {
		t.Fatalf("OpenAskStream: %v", err)
	}
	defer cancel()

	var events []*dto.AIChatStreamEvent
	for {
		ev, err := stream.RecvEvent()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("RecvEvent: %v", err)
		}
		events = append(events, ev)
	}
	if len(events) != 3 {
		t.Fatalf("want 3 events (live-ctx + planning + final), got %d: %+v", len(events), events)
	}
	if events[0].Thinking == nil || !strings.Contains(events[0].Thinking.Title, "bài giảng live") {
		t.Fatalf("ev[0] = %+v", events[0])
	}
	if !events[2].IsFinal || !strings.Contains(events[2].Chunk, "[01:30]") {
		t.Fatalf("ev[2] = %+v", events[2])
	}
	raw, _ := json.Marshal(f.payloads["runs"])
	if !strings.Contains(string(raw), "[01:30 - 02:00]") || !strings.Contains(string(raw), "Slide bài 3") {
		t.Fatalf("harness payload missing teacher transcript/materials: %s", raw)
	}
}
